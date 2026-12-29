package agent

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

type audioSetup struct {
	name      string
	enabled   bool
	inputArgs []string
	command   string
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func runQuietOutput(timeout time.Duration, name string, args ...string) string {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func defaultPulseMonitor() string {
	if _, err := exec.LookPath("pactl"); err != nil {
		return ""
	}
	sink := runQuietOutput(2*time.Second, "pactl", "get-default-sink")
	if sink == "" {
		return ""
	}
	return sink + ".monitor"
}

func commandAudioSetup(name, command string) *audioSetup {
	return &audioSetup{
		name:      name,
		enabled:   true,
		inputArgs: []string{"-f", "s16le", "-ar", "48000", "-ac", "2", "-i", "pipe:3"},
		command:   command,
	}
}

func resolveAudio(cfg *Config) (*audioSetup, error) {
	switch cfg.AudioSource {
	case "off":
		return &audioSetup{name: "off"}, nil

	case "command":
		return commandAudioSetup("command", cfg.AudioCommand), nil

	case "pulse":
		dev := cfg.AudioDevice
		if dev == "" {
			dev = defaultPulseMonitor()
		}
		if dev == "" {
			dev = "default"
		}
		return &audioSetup{
			name:      "pulse",
			enabled:   true,
			inputArgs: []string{"-f", "pulse", "-i", dev},
		}, nil

	case "pipewire":
		if pw, err := exec.LookPath("pw-record"); err == nil {
			cmd := shellQuote(pw) + " --format=s16 --rate=48000 --channels=2"
			if cfg.AudioDevice != "" {
				cmd += " --target " + shellQuote(cfg.AudioDevice)
			}
			cmd += " -"
			return commandAudioSetup("pipewire", cmd), nil
		}
		dev := cfg.AudioDevice
		if dev == "" {
			dev = defaultPulseMonitor()
		}
		if dev == "" {
			return nil, errors.New("pipewire audio requested, but neither pw-record nor a Pulse monitor was found")
		}
		return &audioSetup{
			name:      "pipewire",
			enabled:   true,
			inputArgs: []string{"-f", "pulse", "-i", dev},
		}, nil

	case "alsa":
		dev := cfg.AudioDevice
		if dev == "" {
			dev = "default"
		}
		return &audioSetup{
			name:      "alsa",
			enabled:   true,
			inputArgs: []string{"-f", "alsa", "-i", dev},
		}, nil

	case "auto":
		if dev := defaultPulseMonitor(); dev != "" {
			if cfg.AudioDevice != "" {
				dev = cfg.AudioDevice
			}
			return &audioSetup{
				name:      "pulse",
				enabled:   true,
				inputArgs: []string{"-f", "pulse", "-i", dev},
			}, nil
		}
		return &audioSetup{name: "off"}, nil

	default:
		return nil, fmt.Errorf("unknown audio source %q", cfg.AudioSource)
	}
}
