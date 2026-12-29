package agent

import (
	"errors"
	"fmt"
	"os"
	"strings"
)

const (
	Version         = "0.1.0"
	DefaultListen   = "127.0.0.1:8480"
	DefaultFPS      = 10
	DefaultBitrate  = "1500k"
	DefaultAudioBit = "96k"
	ProtocolVersion = 1
)

type Config struct {
	Listen string
	PSK    string

	Source         string
	WaylandDisplay string
	WaylandOutput  string
	KMSDevice      string

	FPS     int
	Width   int
	Height  int
	Bitrate string
	Encoder string

	AudioSource  string
	AudioDevice  string
	AudioCommand string
	AudioBitrate string
}

func DefaultConfig() *Config {
	display := os.Getenv("WAYLAND_DISPLAY")
	if display == "" {
		display = "wayland-0"
	}
	return &Config{
		Listen:         DefaultListen,
		Source:         "wlroots",
		WaylandDisplay: display,
		KMSDevice:      "/dev/dri/card0",
		FPS:            DefaultFPS,
		Bitrate:        DefaultBitrate,
		Encoder:        "libx264",
		AudioSource:    "auto",
		AudioBitrate:   DefaultAudioBit,
	}
}

func (c *Config) Validate() error {
	if c.PSK == "" {
		return errors.New("a pre-shared key is required (--psk or --psk-file)")
	}
	c.Source = strings.ToLower(strings.TrimSpace(c.Source))
	switch c.Source {
	case "wlroots", "kmsdrm", "test":
	default:
		return fmt.Errorf("unsupported --source %q (use wlroots, kmsdrm or test)", c.Source)
	}
	if c.FPS < 1 || c.FPS > 30 {
		return fmt.Errorf("--fps must be between 1 and 30")
	}
	if (c.Width == 0) != (c.Height == 0) {
		return errors.New("--width and --height must be set together")
	}
	if c.Width < 0 || c.Height < 0 {
		return errors.New("--width/--height must not be negative")
	}
	if c.Width > 4096 || c.Height > 4096 {
		return errors.New("--width/--height must be at most 4096")
	}
	c.AudioSource = strings.ToLower(strings.TrimSpace(c.AudioSource))
	switch c.AudioSource {
	case "auto", "off", "pipewire", "pulse", "alsa", "command":
	default:
		return fmt.Errorf("unsupported --audio-source %q", c.AudioSource)
	}
	if c.AudioSource == "command" && strings.TrimSpace(c.AudioCommand) == "" {
		return errors.New("--audio-source command requires --audio-command")
	}
	if strings.TrimSpace(c.Bitrate) == "" {
		c.Bitrate = DefaultBitrate
	}
	if strings.TrimSpace(c.AudioBitrate) == "" {
		c.AudioBitrate = DefaultAudioBit
	}
	if strings.TrimSpace(c.Encoder) == "" {
		c.Encoder = "libx264"
	}
	if strings.TrimSpace(c.KMSDevice) == "" {
		c.KMSDevice = "/dev/dri/card0"
	}
	return nil
}
