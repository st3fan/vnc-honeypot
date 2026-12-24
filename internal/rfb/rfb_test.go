package rfb

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/st3fan/vnc-honeypot/internal/logger"
	"github.com/st3fan/vnc-honeypot/internal/plant"
	"github.com/st3fan/vnc-honeypot/internal/ui"
)

func startTestServer(t *testing.T, authMode, password string, acceptAny bool) (addr string, logPath string, p *plant.Plant, stop func()) {
	t.Helper()
	logPath = filepath.Join(t.TempDir(), "honeypot.jsonl")
	l, err := logger.New(logPath, true)
	if err != nil {
		t.Fatalf("logger.New: %v", err)
	}
	p = plant.New()
	srv, err := NewServer(Config{
		Addr:              "127.0.0.1:0",
		DesktopName:       "Hydro Test Panel",
		AuthMode:          authMode,
		Password:          password,
		AcceptAnyPassword: acceptAny,
		TickInterval:      10 * time.Second, // manual broadcast during tests
		Plant:             p,
		Logger:            l,
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = srv.Serve(ctx, ln)
	}()

	stop = func() {
		cancel()
		<-done
		_ = l.Close()
	}
	return ln.Addr().String(), logPath, p, stop
}

func readEvents(t *testing.T, logPath string) []logger.Event {
	t.Helper()
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	var out []logger.Event
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if line == "" {
			continue
		}
		var ev logger.Event
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			t.Fatalf("unmarshal log line %q: %v", line, err)
		}
		out = append(out, ev)
	}
	return out
}

func hasEvent(events []logger.Event, name string) bool {
	for _, ev := range events {
		if ev.Event == name {
			return true
		}
	}
	return false
}

func findControlCenter(t *testing.T, id string) (int, int) {
	t.Helper()
	for _, c := range ui.LayoutControls() {
		if c.ID == id {
			return c.Rect.Min.X + c.Rect.Dx()/2, c.Rect.Min.Y + c.Rect.Dy()/2
		}
	}
	t.Fatalf("control %q not found", id)
	return 0, 0
}

func readServerInit(t *testing.T, r *bufio.Reader) (w, h uint16, name string) {
	t.Helper()
	if err := binary.Read(r, binary.BigEndian, &w); err != nil {
		t.Fatalf("read width: %v", err)
	}
	if err := binary.Read(r, binary.BigEndian, &h); err != nil {
		t.Fatalf("read height: %v", err)
	}
	var pf [16]byte
	if _, err := io.ReadFull(r, pf[:]); err != nil {
		t.Fatalf("read pf: %v", err)
	}
	var nameLen uint32
	if err := binary.Read(r, binary.BigEndian, &nameLen); err != nil {
		t.Fatalf("read name len: %v", err)
	}
	nb := make([]byte, nameLen)
	if _, err := io.ReadFull(r, nb); err != nil {
		t.Fatalf("read name: %v", err)
	}
	return w, h, string(nb)
}

func sendFBUReq(t *testing.T, conn net.Conn, incremental uint8, x, y, w, h uint16) {
	t.Helper()
	var buf [10]byte
	buf[0] = msgFramebufferUpdateRequest
	buf[1] = incremental
	binary.BigEndian.PutUint16(buf[2:4], x)
	binary.BigEndian.PutUint16(buf[4:6], y)
	binary.BigEndian.PutUint16(buf[6:8], w)
	binary.BigEndian.PutUint16(buf[8:10], h)
	if _, err := conn.Write(buf[:]); err != nil {
		t.Fatalf("send fbu req: %v", err)
	}
}

func sendPointer(t *testing.T, conn net.Conn, mask uint8, x, y uint16) {
	t.Helper()
	var buf [6]byte
	buf[0] = msgPointerEvent
	buf[1] = mask
	binary.BigEndian.PutUint16(buf[2:4], x)
	binary.BigEndian.PutUint16(buf[4:6], y)
	if _, err := conn.Write(buf[:]); err != nil {
		t.Fatalf("send pointer: %v", err)
	}
}

func sendKey(t *testing.T, conn net.Conn, down uint8, keysym uint32) {
	t.Helper()
	var buf [8]byte
	buf[0] = msgKeyEvent
	buf[1] = down
	binary.BigEndian.PutUint32(buf[4:8], keysym)
	if _, err := conn.Write(buf[:]); err != nil {
		t.Fatalf("send key: %v", err)
	}
}

func sendCutText(t *testing.T, conn net.Conn, text string) {
	t.Helper()
	var buf bytes.Buffer
	buf.Write([]byte{msgClientCutText, 0, 0, 0})
	_ = binary.Write(&buf, binary.BigEndian, uint32(len(text)))
	buf.WriteString(text)
	if _, err := conn.Write(buf.Bytes()); err != nil {
		t.Fatalf("send cut text: %v", err)
	}
}

func sendSetPixelFormat16RGB565(t *testing.T, conn net.Conn) {
	t.Helper()
	var buf bytes.Buffer
	buf.Write([]byte{msgSetPixelFormat, 0, 0, 0})
	writePixelFormat(&buf, PixelFormat{
		BitsPerPixel: 16,
		Depth:        16,
		BigEndian:    0,
		TrueColor:    1,
		RedMax:       31,
		GreenMax:     63,
		BlueMax:      31,
		RedShift:     11,
		GreenShift:   5,
		BlueShift:    0,
	})
	if _, err := conn.Write(buf.Bytes()); err != nil {
		t.Fatalf("send set pixel format: %v", err)
	}
}

func sendSetEncodings(t *testing.T, conn net.Conn, encs ...int32) {
	t.Helper()
	var buf bytes.Buffer
	buf.Write([]byte{msgSetEncodings, 0})
	_ = binary.Write(&buf, binary.BigEndian, uint16(len(encs)))
	for _, e := range encs {
		_ = binary.Write(&buf, binary.BigEndian, e)
	}
	if _, err := conn.Write(buf.Bytes()); err != nil {
		t.Fatalf("send set encodings: %v", err)
	}
}

func readRawFBU(t *testing.T, r *bufio.Reader, bpp int) int {
	t.Helper()
	var hdr [4]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		t.Fatalf("read fbu hdr: %v", err)
	}
	if hdr[0] != 0 {
		t.Fatalf("expected msg type 0, got %d", hdr[0])
	}
	numRects := int(binary.BigEndian.Uint16(hdr[2:4]))
	for i := 0; i < numRects; i++ {
		var rh [12]byte
		if _, err := io.ReadFull(r, rh[:]); err != nil {
			t.Fatalf("read rect hdr: %v", err)
		}
		rw := int(binary.BigEndian.Uint16(rh[4:6]))
		rhH := int(binary.BigEndian.Uint16(rh[6:8]))
		enc := int32(binary.BigEndian.Uint32(rh[8:12]))
		if enc != encodingRaw {
			t.Fatalf("expected Raw encoding, got %d", enc)
		}
		pix := make([]byte, rw*rhH*bpp)
		if _, err := io.ReadFull(r, pix); err != nil {
			t.Fatalf("read raw pixels: %v", err)
		}
	}
	return numRects
}

func TestFullRFB38RawClickAndLogging(t *testing.T) {
	addr, logPath, p, stop := startTestServer(t, "none", "", false)

	conn, err := net.DialTimeout("tcp", addr, 2*time.Second)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	r := bufio.NewReader(conn)

	// Handshake RFB 3.8.
	ver := make([]byte, 12)
	if _, err := io.ReadFull(r, ver); err != nil {
		t.Fatalf("read ver: %v", err)
	}
	if string(ver) != "RFB 003.008\n" {
		t.Fatalf("unexpected server version %q", string(ver))
	}
	_, _ = conn.Write([]byte("RFB 003.008\n"))

	// Security None.
	numSec, _ := r.ReadByte()
	secTypes := make([]byte, numSec)
	_, _ = io.ReadFull(r, secTypes)
	if len(secTypes) != 1 || secTypes[0] != secTypeNone {
		t.Fatalf("unexpected sec types: %v", secTypes)
	}
	_, _ = conn.Write([]byte{secTypeNone})
	var secRes uint32
	if err := binary.Read(r, binary.BigEndian, &secRes); err != nil || secRes != 0 {
		t.Fatalf("expected security ok, got err=%v res=%d", err, secRes)
	}

	// ClientInit / ServerInit.
	_, _ = conn.Write([]byte{1})
	w, h, name := readServerInit(t, r)
	if w != ui.Width || h != ui.Height || name != "Hydro Test Panel" {
		t.Fatalf("unexpected ServerInit: %dx%d %q", w, h, name)
	}

	// SetPixelFormat (16bpp RGB565), SetEncodings (Raw).
	sendSetPixelFormat16RGB565(t, conn)
	sendSetEncodings(t, conn, encodingRaw)

	// Full FramebufferUpdate.
	sendFBUReq(t, conn, 0, 0, 0, uint16(ui.Width), uint16(ui.Height))
	if rects := readRawFBU(t, r, 2); rects != 1 {
		t.Fatalf("expected 1 full rect, got %d", rects)
	}

	// Request incremental update, then click spillway_gate.
	sendFBUReq(t, conn, 1, 0, 0, uint16(ui.Width), uint16(ui.Height))
	cx, cy := findControlCenter(t, "spillway_gate")
	sendPointer(t, conn, 1, uint16(cx), uint16(cy))
	sendPointer(t, conn, 0, uint16(cx), uint16(cy))

	// Incremental dirty-tile update must arrive and contain fewer than all 160 tiles.
	dirtyRects := readRawFBU(t, r, 2)
	if dirtyRects == 0 || dirtyRects >= 160 {
		t.Fatalf("expected partial dirty-tile update, got %d rects", dirtyRects)
	}
	if !p.Snapshot().SpillwayOpen {
		t.Fatal("expected spillway_gate click to open spillway")
	}

	// KeyEvent & ClientCutText.
	sendKey(t, conn, 1, 'A')
	sendKey(t, conn, 0, 'A')
	sendCutText(t, conn, "operator clipboard test")

	// Wait until the server has logged client_cut_text before tearing down.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if hasEvent(readEvents(t, logPath), "client_cut_text") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	_ = conn.Close()
	stop()

	events := readEvents(t, logPath)
	required := []string{
		"server_start",
		"connect",
		"handshake",
		"auth",
		"client_init",
		"set_pixel_format",
		"set_encodings",
		"framebuffer_update_request",
		"pointer_event",
		"ui_click",
		"control_action",
		"key_event",
		"client_cut_text",
		"disconnect",
		"server_stop",
	}
	for _, req := range required {
		if !hasEvent(events, req) {
			t.Errorf("missing expected log event %q", req)
		}
	}
}

func TestAppleScreenSharingVersion3889(t *testing.T) {
	addr, _, _, stop := startTestServer(t, "none", "", false)
	defer stop()

	conn, err := net.DialTimeout("tcp", addr, 2*time.Second)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	r := bufio.NewReader(conn)

	ver := make([]byte, 12)
	_, _ = io.ReadFull(r, ver)
	_, _ = conn.Write([]byte("RFB 003.889\n"))

	numSec, _ := r.ReadByte()
	secTypes := make([]byte, numSec)
	_, _ = io.ReadFull(r, secTypes)
	_, _ = conn.Write([]byte{secTypeNone})
	var secRes uint32
	if err := binary.Read(r, binary.BigEndian, &secRes); err != nil || secRes != 0 {
		t.Fatalf("expected RFB 3.889 security ok, got err=%v res=%d", err, secRes)
	}
	_, _ = conn.Write([]byte{1})
	w, h, _ := readServerInit(t, r)
	if w != ui.Width || h != ui.Height {
		t.Fatalf("unexpected dimensions: %dx%d", w, h)
	}
}

func TestVNCAuthAndZlibContinuousStream(t *testing.T) {
	addr, logPath, _, stop := startTestServer(t, "vnc", "hydro123", false)

	conn, err := net.DialTimeout("tcp", addr, 2*time.Second)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	r := bufio.NewReader(conn)

	ver := make([]byte, 12)
	_, _ = io.ReadFull(r, ver)
	_, _ = conn.Write([]byte("RFB 003.008\n"))

	numSec, _ := r.ReadByte()
	secTypes := make([]byte, numSec)
	_, _ = io.ReadFull(r, secTypes)
	if len(secTypes) != 1 || secTypes[0] != secTypeVNC {
		t.Fatalf("expected VNCAuth type 2, got %v", secTypes)
	}
	_, _ = conn.Write([]byte{secTypeVNC})

	challenge := make([]byte, 16)
	_, _ = io.ReadFull(r, challenge)
	resp, err := EncryptVNCChallenge(challenge, "hydro123")
	if err != nil {
		t.Fatalf("encrypt challenge: %v", err)
	}
	_, _ = conn.Write(resp)

	var secRes uint32
	if err := binary.Read(r, binary.BigEndian, &secRes); err != nil || secRes != 0 {
		t.Fatalf("expected VNCAuth success, got err=%v res=%d", err, secRes)
	}

	_, _ = conn.Write([]byte{1})
	_, _, _ = readServerInit(t, r)

	sendSetEncodings(t, conn, encodingZlib, encodingRaw)
	sendFBUReq(t, conn, 0, 0, 0, uint16(ui.Width), uint16(ui.Height))

	// Continuous zlib reader spanning multiple updates/rectangles.
	var zStream bytes.Buffer
	var zr io.ReadCloser

	readZlibUpdate := func() int {
		var hdr [4]byte
		if _, err := io.ReadFull(r, hdr[:]); err != nil {
			t.Fatalf("read fbu hdr: %v", err)
		}
		numRects := int(binary.BigEndian.Uint16(hdr[2:4]))
		for i := 0; i < numRects; i++ {
			var rh [12]byte
			if _, err := io.ReadFull(r, rh[:]); err != nil {
				t.Fatalf("read rect hdr: %v", err)
			}
			rw := int(binary.BigEndian.Uint16(rh[4:6]))
			rhH := int(binary.BigEndian.Uint16(rh[6:8]))
			enc := int32(binary.BigEndian.Uint32(rh[8:12]))
			if enc != encodingZlib {
				t.Fatalf("expected Zlib encoding, got %d", enc)
			}
			var zlen uint32
			if err := binary.Read(r, binary.BigEndian, &zlen); err != nil {
				t.Fatalf("read zlib len: %v", err)
			}
			chunk := make([]byte, zlen)
			if _, err := io.ReadFull(r, chunk); err != nil {
				t.Fatalf("read zlib payload: %v", err)
			}
			zStream.Write(chunk)
			if zr == nil {
				var err error
				zr, err = zlib.NewReader(&zStream)
				if err != nil {
					t.Fatalf("zlib.NewReader: %v", err)
				}
			}
			decoded := make([]byte, rw*rhH*4)
			if _, err := io.ReadFull(zr, decoded); err != nil {
				t.Fatalf("zlib decompress rect %d (%dx%d): %v", i, rw, rhH, err)
			}
		}
		return numRects
	}

	if rects := readZlibUpdate(); rects != 1 {
		t.Fatalf("expected 1 full zlib rect, got %d", rects)
	}

	sendFBUReq(t, conn, 1, 0, 0, uint16(ui.Width), uint16(ui.Height))
	cx, cy := findControlCenter(t, "unit1_toggle")
	sendPointer(t, conn, 1, uint16(cx), uint16(cy))
	if rects := readZlibUpdate(); rects == 0 {
		t.Fatal("expected dirty zlib update after clicking unit1_toggle")
	}

	if zr != nil {
		_ = zr.Close()
	}
	_ = conn.Close()
	stop()

	events := readEvents(t, logPath)
	foundAuth := false
	for _, ev := range events {
		if ev.Event == "auth" && ev.Details["mode"] == "vnc" && ev.Details["password_match"] == true {
			foundAuth = true
		}
	}
	if !foundAuth {
		t.Fatal("expected VNCAuth password_match=true log event")
	}
}
