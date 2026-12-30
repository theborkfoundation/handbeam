package session

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const ExampleConfig = `# Handbeam session configuration.
# Copy this file to ~/.config/handbeam/session.toml and edit as needed.
# Apply changes with: handbeam-session up

[display]
# Display source:
#   managed-sway  - launch and manage Sway (default)
#   external-sway - use an existing Wayland display socket
#   kmsdrm        - capture a DRM device directly without Sway
source = "managed-sway"

# Socket name used for managed-sway, or the existing display for external-sway.
# Leave empty for external-sway to inherit WAYLAND_DISPLAY.
sway_display = "sway-kiosk"

# Settings used only when source = "managed-sway".
# The Sway config is always generated at runtime; no custom config file is used.
[display.managed_sway]
width = 640
height = 480
renderer = "gles2"
backends = "headless,libinput"
libseat_backend = "auto"   # auto | seatd | builtin
# Background when no window is open: empty generates a dark gradient,
# a #rrggbb value uses a solid color, or a path uses an image file.
# background = ""

# Settings used only when source = "kmsdrm".
# [display.kmsdrm]
# device = "/dev/dri/card0"

[virpipe]
# Start the shared virpipe server and expose its GPU environment to commands.
enabled = false

[agent]
# Start the Handbeam agent and wait for its health endpoint.
enabled = true

# Agent privilege mode:
#   user          - run under the current user's systemd manager (default)
#   cap_sys_admin - run as the current user under the system systemd manager
#                   with CAP_SYS_ADMIN (requires passwordless sudo)
privilege = "user"

# Agent executable: absolute path, ~/path, or a command on PATH.
binary = "~/handbeam-agent"

# Listen address for HTTP/WebSocket.
listen = "[::]:8480"

# Pre-shared key file. Generated with a random key on first start if missing.
psk_file = "~/.config/handbeam/psk"

# Capture rate (1-30).
fps = 20

# Audio capture: auto | off | pipewire | pulse | alsa | command.
audio_source = "auto"

# Optional audio settings:
# audio_device = "handbeam_sink.monitor"
# audio_command = "..."   # required when audio_source = "command"
# audio_bitrate = "96k"
# bitrate = "1500k"
# encoder = "libx264"

[tasks]
# Optional resource limits for tasks created by run and shell.
# Empty values or zero mean no limit for that resource.
# memory_max = "2G"
# cpu_quota = "200%"
# tasks_max = 256
`

func ValidateConfig(cfg Config) error {
	source, err := DisplaySource(cfg)
	if err != nil {
		return err
	}
	if source == "managed-sway" || source == "external-sway" {
		if _, err := SwayDisplayName(cfg); err != nil {
			return err
		}
	}
	if source == "managed-sway" {
		managed := cfg.Display.ManagedSway
		if managed.Width < 1 || managed.Width > 4096 || managed.Height < 1 || managed.Height > 4096 {
			return fmt.Errorf("invalid display size %dx%d", managed.Width, managed.Height)
		}
		if strings.TrimSpace(managed.Renderer) == "" {
			return errors.New("display.managed_sway.renderer must not be empty")
		}
		if strings.TrimSpace(managed.Backends) == "" {
			return errors.New("display.managed_sway.backends must not be empty")
		}
		background := strings.TrimSpace(managed.Background)
		if background != "" && !strings.HasPrefix(background, "#") {
			path, err := ExpandPath(background)
			if err != nil {
				return fmt.Errorf("display.managed_sway.background: %w", err)
			}
			info, err := os.Stat(path)
			if err != nil || info.IsDir() {
				return fmt.Errorf("display.managed_sway.background image not found: %s", path)
			}
		}
		if _, err := ResolveLibseat(cfg); err != nil {
			return err
		}
	}
	if source == "kmsdrm" && strings.TrimSpace(cfg.Display.KMSDRM.Device) == "" {
		return errors.New("display.kmsdrm.device must not be empty")
	}
	if _, err := AgentPrivilege(cfg); err != nil {
		return err
	}
	if cfg.Agent.FPS < 1 || cfg.Agent.FPS > 30 {
		return fmt.Errorf("agent.fps must be between 1 and 30, got %d", cfg.Agent.FPS)
	}
	audioSource := strings.ToLower(strings.TrimSpace(cfg.Agent.AudioSource))
	if audioSource == "" {
		audioSource = "auto"
	}
	switch audioSource {
	case "auto", "off", "pipewire", "pulse", "alsa":
	case "command":
		if strings.TrimSpace(cfg.Agent.AudioCommand) == "" {
			return errors.New("agent.audio_command is required when audio_source = command")
		}
	default:
		return fmt.Errorf("invalid agent.audio_source: %q", cfg.Agent.AudioSource)
	}
	if cfg.Agent.Enabled {
		if strings.TrimSpace(cfg.Agent.Binary) == "" {
			return errors.New("agent.binary must not be empty when agent is enabled")
		}
		if strings.TrimSpace(cfg.Agent.Listen) == "" {
			return errors.New("agent.listen must not be empty when agent is enabled")
		}
		if strings.TrimSpace(cfg.Agent.PSKFile) == "" {
			return errors.New("agent.psk_file must not be empty when agent is enabled")
		}
	}
	if cfg.Tasks.TasksMax < 0 {
		return fmt.Errorf("tasks.tasks_max must not be negative, got %d", cfg.Tasks.TasksMax)
	}
	return nil
}

func ConfigPathCommand(out io.Writer) error {
	path, err := ConfigPath()
	if err != nil {
		return err
	}
	fmt.Fprintln(out, path)
	return nil
}

func ConfigView(out io.Writer) error {
	path, err := ConfigPath()
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "config: %s\n", path)
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			fmt.Fprintln(out, "(not present; built-in defaults are active)")
			return nil
		}
		return fmt.Errorf("read %s: %w", path, err)
	}
	fmt.Fprintln(out)
	if _, err := out.Write(data); err != nil {
		return err
	}
	if len(data) > 0 && data[len(data)-1] != '\n' {
		fmt.Fprintln(out)
	}
	return nil
}

func ConfigExample(out io.Writer) error {
	_, err := io.WriteString(out, ExampleConfig)
	return err
}

func ConfigValidate(out io.Writer) error {
	path, err := ConfigPath()
	if err != nil {
		return err
	}
	cfg, existed, err := LoadConfig()
	if err != nil {
		return err
	}
	if err := ValidateConfig(cfg); err != nil {
		return err
	}
	if existed {
		fmt.Fprintf(out, "config valid: %s\n", path)
	} else {
		fmt.Fprintf(out, "config valid: %s (not present; defaults valid)\n", path)
	}
	return nil
}

func ConfigInit(out io.Writer, force bool) error {
	path, err := ConfigPath()
	if err != nil {
		return err
	}
	if data, err := os.ReadFile(path); err == nil {
		if !force {
			return fmt.Errorf("config already exists: %s (use --force to overwrite)", path)
		}
		backup := fmt.Sprintf("%s.bak-%s", path, time.Now().Format("20060102150405"))
		for i := 1; ; i++ {
			if _, statErr := os.Lstat(backup); errors.Is(statErr, os.ErrNotExist) {
				break
			}
			backup = fmt.Sprintf("%s.bak-%s.%d", path, time.Now().Format("20060102150405"), i)
		}
		info, statErr := os.Stat(path)
		mode := os.FileMode(0o644)
		if statErr == nil {
			mode = info.Mode().Perm()
		}
		if err := os.WriteFile(backup, data, mode); err != nil {
			return fmt.Errorf("backup existing config: %w", err)
		}
		fmt.Fprintf(out, "backup: %s\n", backup)
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read %s: %w", path, err)
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	_ = os.Chmod(dir, 0o700)
	if err := os.WriteFile(path, []byte(ExampleConfig), 0o644); err != nil {
		return err
	}
	_ = os.Chmod(path, 0o644)
	fmt.Fprintf(out, "wrote %s\n", path)
	return nil
}
