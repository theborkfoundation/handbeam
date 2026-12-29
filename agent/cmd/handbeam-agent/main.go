package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/theborkfoundation/handbeam/agent/internal/agent"
)

func main() {
	def := agent.DefaultConfig()
	var (
		listen      = flag.String("listen", def.Listen, "HTTP/WebSocket listen address")
		psk         = flag.String("psk", "", "pre-shared key required from clients")
		pskFile     = flag.String("psk-file", "", "read the pre-shared key from this file")
		source      = flag.String("source", def.Source, "video source: wlroots, kmsdrm or test")
		waylandDisp = flag.String("wayland-display", def.WaylandDisplay, "Wayland display socket name")
		waylandOut  = flag.String("wayland-output", "", "wlroots output name (default: first output)")
		kmsDevice   = flag.String("kms-device", def.KMSDevice, "DRM device for kmsdrm source")
		fps         = flag.Int("fps", def.FPS, "capture frame rate (1-30)")
		width       = flag.Int("width", 0, "optional output width (with --height)")
		height      = flag.Int("height", 0, "optional output height (with --width)")
		bitrate     = flag.String("bitrate", def.Bitrate, "video bitrate (e.g. 1500k)")
		encoder     = flag.String("encoder", def.Encoder, "ffmpeg video encoder (default libx264)")
		audioSource = flag.String("audio-source", def.AudioSource, "audio source: auto, off, pipewire, pulse, alsa or command")
		audioDevice = flag.String("audio-device", "", "audio source/device/monitor name")
		audioCmd    = flag.String("audio-command", "", "PCM command for --audio-source command")
		audioRate   = flag.String("audio-bitrate", def.AudioBitrate, "AAC bitrate")
		showVersion = flag.Bool("version", false, "print version and exit")
	)
	flag.Parse()

	if *showVersion {
		fmt.Printf("handbeam-agent %s\n", agent.Version)
		return
	}

	cfg := agent.DefaultConfig()
	cfg.Listen = *listen
	cfg.PSK = *psk
	if *pskFile != "" {
		data, err := os.ReadFile(*pskFile)
		if err != nil {
			log.Fatalf("read --psk-file: %v", err)
		}
		cfg.PSK = strings.TrimSpace(string(data))
	}
	cfg.Source = *source
	cfg.WaylandDisplay = *waylandDisp
	cfg.WaylandOutput = *waylandOut
	cfg.KMSDevice = *kmsDevice
	cfg.FPS = *fps
	cfg.Width = *width
	cfg.Height = *height
	cfg.Bitrate = *bitrate
	cfg.Encoder = *encoder
	cfg.AudioSource = *audioSource
	cfg.AudioDevice = *audioDevice
	cfg.AudioCommand = *audioCmd
	cfg.AudioBitrate = *audioRate
	if cfg.WaylandDisplay == "" {
		cfg.WaylandDisplay = os.Getenv("WAYLAND_DISPLAY")
	}
	if err := cfg.Validate(); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(2)
	}

	input := agent.NewInputManager()
	defer input.Close()
	hub := agent.NewHub(cfg, input)
	defer hub.Close()

	ln, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		log.Fatalf("listen %s: %v", cfg.Listen, err)
	}
	server := &http.Server{Handler: hub.Handler()}
	log.Printf("handbeam-agent %s listening on %s (source=%s, fps=%d, audio=%s)",
		agent.Version, ln.Addr(), cfg.Source, cfg.FPS, cfg.AudioSource)

	errCh := make(chan error, 1)
	go func() {
		err := server.Serve(ln)
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
			return
		}
		errCh <- nil
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	select {
	case sig := <-sigCh:
		log.Printf("received %s, shutting down", sig)
	case err := <-errCh:
		if err != nil {
			log.Printf("server error: %v", err)
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = server.Shutdown(ctx)
	hub.Close()
	input.Close()
}
