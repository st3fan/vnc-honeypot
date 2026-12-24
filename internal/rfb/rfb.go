package rfb

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"context"
	"crypto/des"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"io"
	"math/bits"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/st3fan/vnc-honeypot/internal/logger"
	"github.com/st3fan/vnc-honeypot/internal/plant"
	"github.com/st3fan/vnc-honeypot/internal/ui"
)

const (
	secTypeNone = 1
	secTypeVNC  = 2

	encodingRaw  int32 = 0
	encodingZlib int32 = 6

	msgSetPixelFormat           = 0
	msgSetEncodings             = 2
	msgFramebufferUpdateRequest = 3
	msgKeyEvent                 = 4
	msgPointerEvent             = 5
	msgClientCutText            = 6

	tileSize       = 64
	maxCutTextSize = 64 * 1024
)

// PixelFormat describes the RFB pixel encoding format.
type PixelFormat struct {
	BitsPerPixel uint8
	Depth        uint8
	BigEndian    uint8
	TrueColor    uint8
	RedMax       uint16
	GreenMax     uint16
	BlueMax      uint16
	RedShift     uint8
	GreenShift   uint8
	BlueShift    uint8
}

// DefaultPixelFormat returns 32-bit little-endian BGRX (standard RFB default).
func DefaultPixelFormat() PixelFormat {
	return PixelFormat{
		BitsPerPixel: 32,
		Depth:        24,
		BigEndian:    0,
		TrueColor:    1,
		RedMax:       255,
		GreenMax:     255,
		BlueMax:      255,
		RedShift:     16,
		GreenShift:   8,
		BlueShift:    0,
	}
}

func (pf PixelFormat) validate() error {
	if pf.TrueColor == 0 {
		return fmt.Errorf("color map pixel format not supported (true_color=0)")
	}
	switch pf.BitsPerPixel {
	case 8, 16, 32:
		return nil
	default:
		return fmt.Errorf("unsupported bits_per_pixel: %d", pf.BitsPerPixel)
	}
}

// Config configures the RFB honeypot server.
type Config struct {
	Addr              string
	DesktopName       string
	AuthMode          string // "none" or "vnc"
	Password          string
	AcceptAnyPassword bool
	TickInterval      time.Duration
	Plant             *plant.Plant
	Logger            *logger.Logger
}

// Server is a pure-Go RFB (VNC) honeypot server.
type Server struct {
	cfg Config

	mu        sync.Mutex
	sessions  map[*session]struct{}
	sessionID atomic.Uint64
	wg        sync.WaitGroup
}

// NewServer creates a new RFB Server.
func NewServer(cfg Config) (*Server, error) {
	if cfg.Plant == nil {
		return nil, errors.New("plant is required")
	}
	if cfg.Logger == nil {
		return nil, errors.New("logger is required")
	}
	if cfg.DesktopName == "" {
		cfg.DesktopName = "Hydro Control Panel - Whitby Generating Station"
	}
	if cfg.AuthMode == "" {
		cfg.AuthMode = "none"
	}
	if cfg.AuthMode != "none" && cfg.AuthMode != "vnc" {
		return nil, fmt.Errorf("unsupported auth mode %q (want \"none\" or \"vnc\")", cfg.AuthMode)
	}
	if cfg.TickInterval <= 0 {
		cfg.TickInterval = time.Second
	}
	return &Server{
		cfg:      cfg,
		sessions: make(map[*session]struct{}),
	}, nil
}

// Serve accepts connections on ln until ctx is canceled or ln is closed.
func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	s.cfg.Logger.Log("", "", "server_start", map[string]any{
		"addr":                ln.Addr().String(),
		"auth_mode":           s.cfg.AuthMode,
		"accept_any_password": s.cfg.AcceptAnyPassword,
		"desktop_name":        s.cfg.DesktopName,
		"resolution":          fmt.Sprintf("%dx%d", ui.Width, ui.Height),
		"tick_interval":       s.cfg.TickInterval.String(),
	})

	tickDone := make(chan struct{})
	go func() {
		defer close(tickDone)
		ticker := time.NewTicker(s.cfg.TickInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.cfg.Plant.Tick()
				s.Broadcast()
			}
		}
	}()

	go func() {
		<-ctx.Done()
		_ = ln.Close()
		s.closeAllSessions()
	}()

	var acceptErr error
	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				break
			}
			acceptErr = err
			break
		}
		s.wg.Add(1)
		go func(c net.Conn) {
			defer s.wg.Done()
			s.handleConn(ctx, c)
		}(conn)
	}

	s.closeAllSessions()
	s.wg.Wait()
	<-tickDone

	s.cfg.Logger.Log("", "", "server_stop", map[string]any{
		"addr": ln.Addr().String(),
	})
	return acceptErr
}

// Broadcast notifies all active sessions to check for framebuffer changes.
func (s *Server) Broadcast() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for sess := range s.sessions {
		sess.notify()
	}
}

func (s *Server) addSession(sess *session) {
	s.mu.Lock()
	s.sessions[sess] = struct{}{}
	count := len(s.sessions)
	s.mu.Unlock()
	s.cfg.Plant.SetActiveClients(count)
}

func (s *Server) removeSession(sess *session) {
	s.mu.Lock()
	delete(s.sessions, sess)
	count := len(s.sessions)
	s.mu.Unlock()
	s.cfg.Plant.SetActiveClients(count)
}

func (s *Server) closeAllSessions() {
	s.mu.Lock()
	list := make([]*session, 0, len(s.sessions))
	for sess := range s.sessions {
		list = append(list, sess)
	}
	s.mu.Unlock()
	for _, sess := range list {
		_ = sess.conn.Close()
	}
}

type session struct {
	id         string
	remoteAddr string
	conn       net.Conn
	br         *bufio.Reader
	notifyCh   chan struct{}
	startTime  time.Time

	mu            sync.Mutex
	pf            PixelFormat
	useZlib       bool
	pendingUpdate bool
	forceFull     bool
	reqRect       image.Rectangle
	hoverX        int
	hoverY        int
	prevHoverID   string
	prevButtons   uint8

	// Writer-goroutine-only state.
	prevFrame *image.RGBA
	zBuf      bytes.Buffer
	zWriter   *zlib.Writer
}

func newSession(id string, conn net.Conn) *session {
	sess := &session{
		id:         id,
		remoteAddr: conn.RemoteAddr().String(),
		conn:       conn,
		br:         bufio.NewReaderSize(conn, 8192),
		notifyCh:   make(chan struct{}, 1),
		startTime:  time.Now().UTC(),
		pf:         DefaultPixelFormat(),
		hoverX:     -1,
		hoverY:     -1,
	}
	sess.zWriter, _ = zlib.NewWriterLevel(&sess.zBuf, zlib.DefaultCompression)
	return sess
}

func (sess *session) notify() {
	select {
	case sess.notifyCh <- struct{}{}:
	default:
	}
}

func (s *Server) handleConn(parentCtx context.Context, conn net.Conn) {
	sid := fmt.Sprintf("s%04d", s.sessionID.Add(1))
	sess := newSession(sid, conn)
	defer conn.Close()

	s.cfg.Logger.Log(sess.id, sess.remoteAddr, "connect", nil)
	disconnectReason := "client_closed"
	defer func() {
		s.removeSession(sess)
		s.cfg.Logger.Log(sess.id, sess.remoteAddr, "disconnect", map[string]any{
			"reason":      disconnectReason,
			"duration_ms": time.Since(sess.startTime).Milliseconds(),
		})
	}()

	// 1. ProtocolVersion handshake.
	major, minor, clientVer, err := s.handshakeVersion(sess)
	if err != nil {
		disconnectReason = "handshake_error"
		s.cfg.Logger.Log(sess.id, sess.remoteAddr, "protocol_error", map[string]any{
			"stage": "handshake",
			"error": err.Error(),
		})
		return
	}
	s.cfg.Logger.Log(sess.id, sess.remoteAddr, "handshake", map[string]any{
		"server_version": "RFB 003.008",
		"client_version": clientVer,
		"effective":      fmt.Sprintf("%d.%d", major, minor),
	})

	// 2. Security negotiation.
	if err := s.handshakeSecurity(sess, major, minor); err != nil {
		disconnectReason = "auth_failed"
		return
	}

	// 3. ClientInit.
	sharedByte, err := sess.br.ReadByte()
	if err != nil {
		disconnectReason = "client_init_error"
		s.cfg.Logger.Log(sess.id, sess.remoteAddr, "protocol_error", map[string]any{
			"stage": "client_init",
			"error": err.Error(),
		})
		return
	}
	s.cfg.Logger.Log(sess.id, sess.remoteAddr, "client_init", map[string]any{
		"shared": sharedByte != 0,
	})

	// 4. ServerInit.
	if err := s.sendServerInit(sess); err != nil {
		disconnectReason = "server_init_error"
		return
	}

	s.addSession(sess)

	// Start dedicated writer goroutine so slow clients cannot block the plant ticker.
	sessCtx, cancel := context.WithCancel(parentCtx)
	defer cancel()
	var writerWG sync.WaitGroup
	writerWG.Add(1)
	go func() {
		defer writerWG.Done()
		s.writerLoop(sessCtx, sess)
	}()

	// Broadcast so other connected operators see the updated online count.
	s.Broadcast()

	// 5. Client-to-server message loop.
	disconnectReason = s.readLoop(sess)
	cancel()
	writerWG.Wait()
}

func (s *Server) handshakeVersion(sess *session) (major, minor int, raw string, err error) {
	if _, err := io.WriteString(sess.conn, "RFB 003.008\n"); err != nil {
		return 0, 0, "", err
	}
	buf := make([]byte, 12)
	if _, err := io.ReadFull(sess.br, buf); err != nil {
		return 0, 0, "", err
	}
	raw = strings.TrimSuffix(string(buf), "\n")
	if !strings.HasPrefix(raw, "RFB ") || len(buf) != 12 || buf[7] != '.' || buf[11] != '\n' {
		return 0, 0, raw, fmt.Errorf("invalid RFB version %q", raw)
	}
	maj, err1 := strconv.Atoi(string(buf[4:7]))
	min, err2 := strconv.Atoi(string(buf[8:11]))
	if err1 != nil || err2 != nil || maj != 3 {
		return 0, 0, raw, fmt.Errorf("unsupported RFB version %q", raw)
	}
	// Treat Apple Screen Sharing (3.889) and higher 3.x minors as RFB 3.8.
	switch {
	case min >= 8:
		return 3, 8, raw, nil
	case min == 7:
		return 3, 7, raw, nil
	default:
		return 3, 3, raw, nil
	}
}

func (s *Server) handshakeSecurity(sess *session, major, minor int) error {
	offered := uint8(secTypeNone)
	if s.cfg.AuthMode == "vnc" {
		offered = secTypeVNC
	}

	if major == 3 && minor == 3 {
		if err := binary.Write(sess.conn, binary.BigEndian, uint32(offered)); err != nil {
			return err
		}
		if offered == secTypeNone {
			s.cfg.Logger.Log(sess.id, sess.remoteAddr, "auth", map[string]any{
				"mode":    "none",
				"version": "3.3",
				"result":  "ok",
			})
			return nil
		}
		return s.handleVNCAuth(sess, minor)
	}

	// RFB 3.7 / 3.8: send list of supported security types.
	if _, err := sess.conn.Write([]byte{1, offered}); err != nil {
		return err
	}
	chosen, err := sess.br.ReadByte()
	if err != nil {
		s.cfg.Logger.Log(sess.id, sess.remoteAddr, "auth", map[string]any{
			"mode":   s.cfg.AuthMode,
			"result": "read_error",
			"error":  err.Error(),
		})
		return err
	}
	if chosen != offered {
		s.cfg.Logger.Log(sess.id, sess.remoteAddr, "auth", map[string]any{
			"mode":            s.cfg.AuthMode,
			"offered_type":    offered,
			"client_selected": chosen,
			"result":          "unsupported_type",
		})
		if minor >= 8 {
			_ = s.sendSecurityFailure(sess.conn, "Unsupported security type")
		}
		return fmt.Errorf("client selected unsupported security type %d", chosen)
	}

	if offered == secTypeNone {
		if minor >= 8 {
			if err := binary.Write(sess.conn, binary.BigEndian, uint32(0)); err != nil {
				return err
			}
		}
		s.cfg.Logger.Log(sess.id, sess.remoteAddr, "auth", map[string]any{
			"mode":    "none",
			"version": fmt.Sprintf("%d.%d", major, minor),
			"result":  "ok",
		})
		return nil
	}

	return s.handleVNCAuth(sess, minor)
}

func (s *Server) handleVNCAuth(sess *session, minor int) error {
	challenge := make([]byte, 16)
	if _, err := rand.Read(challenge); err != nil {
		return err
	}
	if _, err := sess.conn.Write(challenge); err != nil {
		return err
	}
	resp := make([]byte, 16)
	if _, err := io.ReadFull(sess.br, resp); err != nil {
		s.cfg.Logger.Log(sess.id, sess.remoteAddr, "auth", map[string]any{
			"mode":      "vnc",
			"challenge": hex.EncodeToString(challenge),
			"result":    "read_error",
			"error":     err.Error(),
		})
		return err
	}

	expected, err := EncryptVNCChallenge(challenge, s.cfg.Password)
	matched := err == nil && bytes.Equal(resp, expected)
	granted := matched || s.cfg.AcceptAnyPassword

	result := "denied"
	if granted {
		result = "ok"
	}
	s.cfg.Logger.Log(sess.id, sess.remoteAddr, "auth", map[string]any{
		"mode":            "vnc",
		"challenge":       hex.EncodeToString(challenge),
		"response":        hex.EncodeToString(resp),
		"password_match":  matched,
		"accepted_anyway": !matched && granted,
		"result":          result,
	})

	if granted {
		return binary.Write(sess.conn, binary.BigEndian, uint32(0))
	}
	if minor >= 8 {
		_ = s.sendSecurityFailure(sess.conn, "Authentication failed")
	} else {
		_ = binary.Write(sess.conn, binary.BigEndian, uint32(1))
	}
	return errors.New("authentication failed")
}

func (s *Server) sendSecurityFailure(w io.Writer, reason string) error {
	var buf bytes.Buffer
	_ = binary.Write(&buf, binary.BigEndian, uint32(1))
	_ = binary.Write(&buf, binary.BigEndian, uint32(len(reason)))
	buf.WriteString(reason)
	_, err := w.Write(buf.Bytes())
	return err
}

// EncryptVNCChallenge encrypts a 16-byte RFB challenge using DES-ECB with the
// standard VNC bit-reversed 8-byte key derived from password.
func EncryptVNCChallenge(challenge []byte, password string) ([]byte, error) {
	if len(challenge) != 16 {
		return nil, fmt.Errorf("challenge must be 16 bytes, got %d", len(challenge))
	}
	var key [8]byte
	for i := 0; i < 8 && i < len(password); i++ {
		key[i] = bits.Reverse8(password[i])
	}
	block, err := des.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	out := make([]byte, 16)
	block.Encrypt(out[0:8], challenge[0:8])
	block.Encrypt(out[8:16], challenge[8:16])
	return out, nil
}

func (s *Server) sendServerInit(sess *session) error {
	pf := DefaultPixelFormat()
	name := s.cfg.DesktopName
	var buf bytes.Buffer
	_ = binary.Write(&buf, binary.BigEndian, uint16(ui.Width))
	_ = binary.Write(&buf, binary.BigEndian, uint16(ui.Height))
	writePixelFormat(&buf, pf)
	_ = binary.Write(&buf, binary.BigEndian, uint32(len(name)))
	buf.WriteString(name)
	_, err := sess.conn.Write(buf.Bytes())
	return err
}

func writePixelFormat(w *bytes.Buffer, pf PixelFormat) {
	w.WriteByte(pf.BitsPerPixel)
	w.WriteByte(pf.Depth)
	w.WriteByte(pf.BigEndian)
	w.WriteByte(pf.TrueColor)
	_ = binary.Write(w, binary.BigEndian, pf.RedMax)
	_ = binary.Write(w, binary.BigEndian, pf.GreenMax)
	_ = binary.Write(w, binary.BigEndian, pf.BlueMax)
	w.WriteByte(pf.RedShift)
	w.WriteByte(pf.GreenShift)
	w.WriteByte(pf.BlueShift)
	w.Write([]byte{0, 0, 0})
}

func (s *Server) readLoop(sess *session) string {
	for {
		msgType, err := sess.br.ReadByte()
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, net.ErrClosed) {
				return "eof"
			}
			return "read_error"
		}

		switch msgType {
		case msgSetPixelFormat:
			if err := s.handleSetPixelFormat(sess); err != nil {
				s.cfg.Logger.Log(sess.id, sess.remoteAddr, "protocol_error", map[string]any{
					"message": "set_pixel_format",
					"error":   err.Error(),
				})
				return "protocol_error"
			}

		case msgSetEncodings:
			if err := s.handleSetEncodings(sess); err != nil {
				s.cfg.Logger.Log(sess.id, sess.remoteAddr, "protocol_error", map[string]any{
					"message": "set_encodings",
					"error":   err.Error(),
				})
				return "protocol_error"
			}

		case msgFramebufferUpdateRequest:
			if err := s.handleFramebufferUpdateRequest(sess); err != nil {
				s.cfg.Logger.Log(sess.id, sess.remoteAddr, "protocol_error", map[string]any{
					"message": "framebuffer_update_request",
					"error":   err.Error(),
				})
				return "protocol_error"
			}

		case msgKeyEvent:
			if err := s.handleKeyEvent(sess); err != nil {
				s.cfg.Logger.Log(sess.id, sess.remoteAddr, "protocol_error", map[string]any{
					"message": "key_event",
					"error":   err.Error(),
				})
				return "protocol_error"
			}

		case msgPointerEvent:
			if err := s.handlePointerEvent(sess); err != nil {
				s.cfg.Logger.Log(sess.id, sess.remoteAddr, "protocol_error", map[string]any{
					"message": "pointer_event",
					"error":   err.Error(),
				})
				return "protocol_error"
			}

		case msgClientCutText:
			if err := s.handleClientCutText(sess); err != nil {
				s.cfg.Logger.Log(sess.id, sess.remoteAddr, "protocol_error", map[string]any{
					"message": "client_cut_text",
					"error":   err.Error(),
				})
				return "protocol_error"
			}

		default:
			s.cfg.Logger.Log(sess.id, sess.remoteAddr, "unknown_message", map[string]any{
				"msg_type": msgType,
			})
			return "unknown_message"
		}
	}
}

func (s *Server) handleSetPixelFormat(sess *session) error {
	var buf [19]byte
	if _, err := io.ReadFull(sess.br, buf[:]); err != nil {
		return err
	}
	pf := PixelFormat{
		BitsPerPixel: buf[3],
		Depth:        buf[4],
		BigEndian:    buf[5],
		TrueColor:    buf[6],
		RedMax:       binary.BigEndian.Uint16(buf[7:9]),
		GreenMax:     binary.BigEndian.Uint16(buf[9:11]),
		BlueMax:      binary.BigEndian.Uint16(buf[11:13]),
		RedShift:     buf[13],
		GreenShift:   buf[14],
		BlueShift:    buf[15],
	}
	if err := pf.validate(); err != nil {
		return err
	}
	sess.mu.Lock()
	sess.pf = pf
	sess.forceFull = true
	sess.mu.Unlock()

	s.cfg.Logger.Log(sess.id, sess.remoteAddr, "set_pixel_format", map[string]any{
		"bpp":         pf.BitsPerPixel,
		"depth":       pf.Depth,
		"big_endian":  pf.BigEndian != 0,
		"true_color":  pf.TrueColor != 0,
		"red_max":     pf.RedMax,
		"green_max":   pf.GreenMax,
		"blue_max":    pf.BlueMax,
		"red_shift":   pf.RedShift,
		"green_shift": pf.GreenShift,
		"blue_shift":  pf.BlueShift,
	})
	return nil
}

func (s *Server) handleSetEncodings(sess *session) error {
	var hdr [3]byte
	if _, err := io.ReadFull(sess.br, hdr[:]); err != nil {
		return err
	}
	count := int(binary.BigEndian.Uint16(hdr[1:3]))
	encs := make([]int32, count)
	hasZlib := false
	for i := 0; i < count; i++ {
		var e int32
		if err := binary.Read(sess.br, binary.BigEndian, &e); err != nil {
			return err
		}
		encs[i] = e
		if e == encodingZlib {
			hasZlib = true
		}
	}

	sess.mu.Lock()
	sess.useZlib = hasZlib
	sess.mu.Unlock()

	s.cfg.Logger.Log(sess.id, sess.remoteAddr, "set_encodings", map[string]any{
		"count":     count,
		"encodings": encs,
		"zlib":      hasZlib,
	})
	return nil
}

func (s *Server) handleFramebufferUpdateRequest(sess *session) error {
	var buf [9]byte
	if _, err := io.ReadFull(sess.br, buf[:]); err != nil {
		return err
	}
	incremental := buf[0] != 0
	x := int(binary.BigEndian.Uint16(buf[1:3]))
	y := int(binary.BigEndian.Uint16(buf[3:5]))
	w := int(binary.BigEndian.Uint16(buf[5:7]))
	h := int(binary.BigEndian.Uint16(buf[7:9]))

	req := image.Rect(x, y, x+w, y+h).Intersect(image.Rect(0, 0, ui.Width, ui.Height))

	sess.mu.Lock()
	sess.pendingUpdate = true
	if !req.Empty() {
		sess.reqRect = req
	} else {
		sess.reqRect = image.Rect(0, 0, ui.Width, ui.Height)
	}
	if !incremental {
		sess.forceFull = true
	}
	sess.mu.Unlock()

	s.cfg.Logger.Log(sess.id, sess.remoteAddr, "framebuffer_update_request", map[string]any{
		"incremental": incremental,
		"x":           x,
		"y":           y,
		"w":           w,
		"h":           h,
	})

	sess.notify()
	return nil
}

func (s *Server) handleKeyEvent(sess *session) error {
	var buf [7]byte
	if _, err := io.ReadFull(sess.br, buf[:]); err != nil {
		return err
	}
	down := buf[0] != 0
	keysym := binary.BigEndian.Uint32(buf[3:7])
	s.cfg.Logger.Log(sess.id, sess.remoteAddr, "key_event", map[string]any{
		"down":   down,
		"keysym": fmt.Sprintf("0x%04x", keysym),
		"key":    decodeKeysym(keysym),
	})
	return nil
}

func (s *Server) handlePointerEvent(sess *session) error {
	var buf [5]byte
	if _, err := io.ReadFull(sess.br, buf[:]); err != nil {
		return err
	}
	mask := buf[0]
	x := int(binary.BigEndian.Uint16(buf[1:3]))
	y := int(binary.BigEndian.Uint16(buf[3:5]))

	ctrl, hit := ui.HitTest(x, y)
	hoverID := ""
	if hit {
		hoverID = ctrl.ID
	}

	sess.mu.Lock()
	prevMask := sess.prevButtons
	sess.prevButtons = mask
	sess.hoverX = x
	sess.hoverY = y
	hoverChanged := hoverID != sess.prevHoverID
	sess.prevHoverID = hoverID
	sess.mu.Unlock()

	pressed := mask &^ prevMask
	released := prevMask &^ mask

	action := "move"
	switch {
	case pressed&0x18 != 0:
		action = "scroll"
	case pressed != 0:
		action = "down"
	case released != 0:
		action = "up"
	}

	s.cfg.Logger.Log(sess.id, sess.remoteAddr, "pointer_event", map[string]any{
		"action":      action,
		"x":           x,
		"y":           y,
		"button_mask": mask,
		"buttons":     decodeButtons(mask),
	})

	// Log any mouse button press (left, middle, right) with UI hit-test info.
	if pressed&0x07 != 0 {
		clickDetails := map[string]any{
			"x":       x,
			"y":       y,
			"buttons": decodeButtons(pressed & 0x07),
			"hit":     hit,
		}
		if hit {
			clickDetails["control_id"] = ctrl.ID
			clickDetails["control_label"] = ctrl.Label
		}
		s.cfg.Logger.Log(sess.id, sess.remoteAddr, "ui_click", clickDetails)
	}

	// Execute control on left-button rising edge.
	if pressed&0x01 != 0 && hit {
		label, oldState, newState, ok := s.cfg.Plant.ApplyControl(ctrl.ID)
		if ok {
			snap := s.cfg.Plant.Snapshot()
			s.cfg.Logger.Log(sess.id, sess.remoteAddr, "control_action", map[string]any{
				"control_id":    ctrl.ID,
				"control_label": label,
				"old_state":     oldState,
				"new_state":     newState,
				"station_mw":    fmt.Sprintf("%.1f", snap.TotalOutputMW),
				"station_state": snap.Status,
			})
			s.Broadcast()
			return nil
		}
	}

	if hoverChanged {
		sess.notify()
	}
	return nil
}

func (s *Server) handleClientCutText(sess *session) error {
	var hdr [7]byte
	if _, err := io.ReadFull(sess.br, hdr[:]); err != nil {
		return err
	}
	length := binary.BigEndian.Uint32(hdr[3:7])
	if length > maxCutTextSize {
		return fmt.Errorf("client_cut_text too large: %d bytes", length)
	}
	data := make([]byte, length)
	if _, err := io.ReadFull(sess.br, data); err != nil {
		return err
	}
	s.cfg.Logger.Log(sess.id, sess.remoteAddr, "client_cut_text", map[string]any{
		"length": length,
		"text":   string(data),
	})
	return nil
}

func (s *Server) writerLoop(ctx context.Context, sess *session) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-sess.notifyCh:
			if err := s.flushFrame(sess); err != nil {
				_ = sess.conn.Close()
				return
			}
		}
	}
}

func (s *Server) flushFrame(sess *session) error {
	sess.mu.Lock()
	if !sess.pendingUpdate {
		sess.mu.Unlock()
		return nil
	}
	pf := sess.pf
	useZlib := sess.useZlib
	forceFull := sess.forceFull
	reqRect := sess.reqRect
	hoverX := sess.hoverX
	hoverY := sess.hoverY
	sess.forceFull = false
	sess.mu.Unlock()

	if reqRect.Empty() {
		reqRect = image.Rect(0, 0, ui.Width, ui.Height)
	}

	cur := ui.Render(s.cfg.Plant.Snapshot(), hoverX, hoverY)

	var rects []image.Rectangle
	if forceFull || sess.prevFrame == nil {
		rects = []image.Rectangle{reqRect}
	} else {
		rects = diffTiles(sess.prevFrame, cur, reqRect)
		if len(rects) == 0 {
			// Leave pendingUpdate = true so the next tick or interaction sends changes.
			return nil
		}
	}

	// Mark this request serviced before writing; any newer request arriving while
	// writing sets pendingUpdate back to true.
	sess.mu.Lock()
	sess.pendingUpdate = false
	sess.mu.Unlock()

	var out bytes.Buffer
	out.WriteByte(0) // FramebufferUpdate message type
	out.WriteByte(0) // padding
	_ = binary.Write(&out, binary.BigEndian, uint16(len(rects)))

	for _, r := range rects {
		raw := encodeRect(cur, r, pf)
		_ = binary.Write(&out, binary.BigEndian, uint16(r.Min.X))
		_ = binary.Write(&out, binary.BigEndian, uint16(r.Min.Y))
		_ = binary.Write(&out, binary.BigEndian, uint16(r.Dx()))
		_ = binary.Write(&out, binary.BigEndian, uint16(r.Dy()))
		if useZlib && sess.zWriter != nil {
			_ = binary.Write(&out, binary.BigEndian, encodingZlib)
			sess.zBuf.Reset()
			if _, err := sess.zWriter.Write(raw); err != nil {
				return err
			}
			if err := sess.zWriter.Flush(); err != nil {
				return err
			}
			_ = binary.Write(&out, binary.BigEndian, uint32(sess.zBuf.Len()))
			out.Write(sess.zBuf.Bytes())
		} else {
			_ = binary.Write(&out, binary.BigEndian, encodingRaw)
			out.Write(raw)
		}
	}

	if _, err := sess.conn.Write(out.Bytes()); err != nil {
		return err
	}

	if sess.prevFrame == nil {
		sess.prevFrame = image.NewRGBA(cur.Bounds())
	}
	copy(sess.prevFrame.Pix, cur.Pix)
	return nil
}

func diffTiles(prev, cur *image.RGBA, clip image.Rectangle) []image.Rectangle {
	var dirty []image.Rectangle
	for ty := 0; ty < ui.Height; ty += tileSize {
		for tx := 0; tx < ui.Width; tx += tileSize {
			tile := image.Rect(tx, ty, tx+tileSize, ty+tileSize).Intersect(clip)
			if tile.Empty() {
				continue
			}
			if rectChanged(prev, cur, tile) {
				dirty = append(dirty, tile)
			}
		}
	}
	return dirty
}

func rectChanged(prev, cur *image.RGBA, r image.Rectangle) bool {
	rowBytes := r.Dx() * 4
	for y := r.Min.Y; y < r.Max.Y; y++ {
		off := cur.PixOffset(r.Min.X, y)
		if !bytes.Equal(prev.Pix[off:off+rowBytes], cur.Pix[off:off+rowBytes]) {
			return true
		}
	}
	return false
}

func encodeRect(img *image.RGBA, r image.Rectangle, pf PixelFormat) []byte {
	bytesPerPixel := int(pf.BitsPerPixel / 8)
	out := make([]byte, r.Dx()*r.Dy()*bytesPerPixel)
	idx := 0
	for y := r.Min.Y; y < r.Max.Y; y++ {
		off := img.PixOffset(r.Min.X, y)
		for x := r.Min.X; x < r.Max.X; x++ {
			cr := img.Pix[off]
			cg := img.Pix[off+1]
			cb := img.Pix[off+2]
			off += 4

			pv := scaleChannel(cr, pf.RedMax)<<pf.RedShift |
				scaleChannel(cg, pf.GreenMax)<<pf.GreenShift |
				scaleChannel(cb, pf.BlueMax)<<pf.BlueShift

			switch bytesPerPixel {
			case 1:
				out[idx] = byte(pv)
			case 2:
				if pf.BigEndian != 0 {
					binary.BigEndian.PutUint16(out[idx:idx+2], uint16(pv))
				} else {
					binary.LittleEndian.PutUint16(out[idx:idx+2], uint16(pv))
				}
			case 4:
				if pf.BigEndian != 0 {
					binary.BigEndian.PutUint32(out[idx:idx+4], pv)
				} else {
					binary.LittleEndian.PutUint32(out[idx:idx+4], pv)
				}
			}
			idx += bytesPerPixel
		}
	}
	return out
}

func scaleChannel(c uint8, maxVal uint16) uint32 {
	if maxVal == 255 {
		return uint32(c)
	}
	return (uint32(c)*uint32(maxVal) + 127) / 255
}

func decodeButtons(mask uint8) []string {
	var out []string
	if mask&0x01 != 0 {
		out = append(out, "left")
	}
	if mask&0x02 != 0 {
		out = append(out, "middle")
	}
	if mask&0x04 != 0 {
		out = append(out, "right")
	}
	if mask&0x08 != 0 {
		out = append(out, "wheel_up")
	}
	if mask&0x10 != 0 {
		out = append(out, "wheel_down")
	}
	return out
}

func decodeKeysym(k uint32) string {
	if k >= 0x20 && k <= 0x7e {
		return string(rune(k))
	}
	switch k {
	case 0xff08:
		return "BackSpace"
	case 0xff09:
		return "Tab"
	case 0xff0d:
		return "Return"
	case 0xff1b:
		return "Escape"
	case 0xff50:
		return "Home"
	case 0xff51:
		return "Left"
	case 0xff52:
		return "Up"
	case 0xff53:
		return "Right"
	case 0xff54:
		return "Down"
	case 0xff55:
		return "PageUp"
	case 0xff56:
		return "PageDown"
	case 0xff57:
		return "End"
	case 0xff63:
		return "Insert"
	case 0xffff:
		return "Delete"
	case 0xffe1:
		return "Shift_L"
	case 0xffe2:
		return "Shift_R"
	case 0xffe3:
		return "Control_L"
	case 0xffe4:
		return "Control_R"
	case 0xffe9:
		return "Alt_L"
	case 0xffea:
		return "Alt_R"
	case 0xffbe, 0xffbf, 0xffc0, 0xffc1, 0xffc2, 0xffc3,
		0xffc4, 0xffc5, 0xffc6, 0xffc7, 0xffc8, 0xffc9:
		return fmt.Sprintf("F%d", k-0xffbd)
	default:
		return fmt.Sprintf("keysym_0x%x", k)
	}
}
