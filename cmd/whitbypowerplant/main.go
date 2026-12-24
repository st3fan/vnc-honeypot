package main

import (
	"context"
	"flag"
	"fmt"
	"image/png"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/st3fan/vnc-honeypot/internal/logger"
	"github.com/st3fan/vnc-honeypot/internal/plant"
	"github.com/st3fan/vnc-honeypot/internal/rfb"
	"github.com/st3fan/vnc-honeypot/internal/ui"
)

func main() {
	addr := flag.String("addr", ":5900", "TCP listen address")
	logPath := flag.String("log", "honeypot.jsonl", "JSONL log file path")
	authMode := flag.String("auth", "none", "RFB auth mode: none or vnc")
	password := flag.String("password", "", "VNC password (used when -auth=vnc)")
	acceptAny := flag.Bool("accept-any-password", true, "In -auth=vnc mode, log challenge-response and grant access anyway")
	desktopName := flag.String("name", "Hydro Control Panel - Whitby Generating Station", "VNC desktop name")
	tick := flag.Duration("tick", time.Second, "Simulation update interval")
	quietStdout := flag.Bool("quiet-stdout", false, "Omit repetitive framebuffer_update_request and pointer_move lines from stdout (still logged to JSONL)")
	snapshot := flag.String("snapshot", "", "Render one Hydro Control Panel frame to this PNG path and exit")
	flag.Parse()

	p := plant.New()

	if *snapshot != "" {
		img := ui.Render(p.Snapshot(), -1, -1)
		f, err := os.Create(*snapshot)
		if err != nil {
			fmt.Fprintf(os.Stderr, "create snapshot %q: %v\n", *snapshot, err)
			os.Exit(1)
		}
		if err := png.Encode(f, img); err != nil {
			_ = f.Close()
			fmt.Fprintf(os.Stderr, "encode snapshot PNG: %v\n", err)
			os.Exit(1)
		}
		if err := f.Close(); err != nil {
			fmt.Fprintf(os.Stderr, "close snapshot file: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("Saved Hydro Control Panel snapshot to %s (%dx%d)\n", *snapshot, ui.Width, ui.Height)
		return
	}

	log, err := logger.New(*logPath, *quietStdout)
	if err != nil {
		fmt.Fprintf(os.Stderr, "init logger: %v\n", err)
		os.Exit(1)
	}
	defer func() {
		_ = log.Close()
	}()

	srv, err := rfb.NewServer(rfb.Config{
		Addr:              *addr,
		DesktopName:       *desktopName,
		AuthMode:          *authMode,
		Password:          *password,
		AcceptAnyPassword: *acceptAny,
		TickInterval:      *tick,
		Plant:             p,
		Logger:            log,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "init server: %v\n", err)
		os.Exit(1)
	}

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "listen on %s: %v\n", *addr, err)
		os.Exit(1)
	}

	fmt.Println("============================================================")
	fmt.Println("  Whitby Generating Station - Hydro Control Panel (VNC)")
	fmt.Println("============================================================")
	fmt.Printf("  Listen address : %s\n", ln.Addr().String())
	fmt.Printf("  Desktop name   : %s\n", *desktopName)
	fmt.Printf("  Resolution     : %dx%d\n", ui.Width, ui.Height)
	fmt.Printf("  Auth mode      : %s (accept-any=%v)\n", *authMode, *acceptAny)
	fmt.Printf("  Tick interval  : %s\n", *tick)
	fmt.Printf("  JSONL log      : %s\n", *logPath)
	fmt.Println("============================================================")

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := srv.Serve(ctx, ln); err != nil {
		fmt.Fprintf(os.Stderr, "server error: %v\n", err)
		os.Exit(1)
	}
}
