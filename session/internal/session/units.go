package session

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

func SystemdArg(value string) string {
	if value == "" {
		return `""`
	}
	escaped := strings.ReplaceAll(value, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `"`, `\"`)
	escaped = strings.ReplaceAll(escaped, "%", "%%")
	escaped = strings.ReplaceAll(escaped, "$", "$$")
	if strings.ContainsAny(value, " \t\r\n\"'\\;#") {
		return `"` + escaped + `"`
	}
	return escaped
}

func RenderSwayConfig(cfg Config) string {
	width := cfg.Session.Width
	if width <= 0 {
		width = 640
	}
	height := cfg.Session.Height
	if height <= 0 {
		height = 480
	}
	return fmt.Sprintf("%s\nxwayland disable\noutput * resolution %dx%d\noutput * bg #000000 solid_color\nfor_window [app_id=\".*\"] fullscreen enable\nfor_window [class=\".*\"] fullscreen enable\n",
		generatedSwayHeader, width, height)
}

func EnsureSwayConfig(out io.Writer, cfg Config) (string, error) {
	path, err := ExpandPath(cfg.Session.SwayConfig)
	if err != nil {
		return "", fmt.Errorf("resolve sway config path: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	desired := RenderSwayConfig(cfg)
	data, err := os.ReadFile(path)
	if err == nil {
		current := string(data)
		if strings.HasPrefix(current, generatedSwayHeader) && current != desired {
			if err := os.WriteFile(path, []byte(desired), 0o644); err != nil {
				return "", err
			}
			_ = os.Chmod(path, 0o644)
			fmt.Fprintf(out, "updated generated %s\n", path)
		} else if !strings.HasPrefix(current, generatedSwayHeader) {
			fmt.Fprintf(out, "keeping existing %s\n", path)
		}
		return path, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("read sway config %s: %w", path, err)
	}
	if err := os.WriteFile(path, []byte(desired), 0o644); err != nil {
		return "", err
	}
	_ = os.Chmod(path, 0o644)
	fmt.Fprintf(out, "wrote %s\n", path)
	return path, nil
}

func ResolveLibseat(cfg Config) (string, error) {
	value := strings.ToLower(strings.TrimSpace(cfg.Session.LibseatBackend))
	switch value {
	case "seatd", "builtin":
		return value, nil
	case "", "auto":
		path := "/run/seatd.sock"
		info, err := os.Stat(path)
		if err != nil {
			return "builtin", nil
		}
		if info.Mode()&os.ModeSocket != 0 && unix.Access(path, unix.W_OK) == nil {
			return "seatd", nil
		}
		return "builtin", nil
	default:
		return "", fmt.Errorf("invalid [session] libseat_backend: %q (use auto, seatd or builtin)", value)
	}
}

func RenderWaylandUnit() string {
	return fmt.Sprintf(`[Unit]
Description=Wayland kiosk compositor (Sway headless)
After=dbus.service

[Service]
Type=simple
ExecStart=%%h/.local/bin/%s serve-wayland
Restart=always
RestartSec=2

[Install]
WantedBy=default.target
`, ScriptName)
}

func RenderVirpipeUnit(server string) string {
	return fmt.Sprintf(`[Unit]
Description=VirGL test server (shared virpipe endpoint)

[Service]
Type=simple
RuntimeDirectory=virpipe
RuntimeDirectoryMode=0700
ExecStartPre=-/bin/rm -f %%t/%s
ExecStart=%s --use-egl-surfaceless --socket-path=%%t/%s
Restart=always
RestartSec=1

[Install]
WantedBy=default.target
`, derivedVirpipeSock, SystemdArg(server), derivedVirpipeSock)
}

func AgentCommand(cfg Config) ([]string, error) {
	display := strings.TrimSpace(cfg.Session.WaylandDisplay)
	if display == "" {
		display = "wayland-kiosk"
	}
	binary, err := ExpandPath(cfg.Agent.Binary)
	if err != nil {
		return nil, fmt.Errorf("agent binary path: %w", err)
	}
	pskFile, err := ExpandPath(cfg.Agent.PSKFile)
	if err != nil {
		return nil, fmt.Errorf("agent PSK path: %w", err)
	}
	fps := cfg.Agent.FPS
	if fps <= 0 {
		fps = 20
	}
	audioSource := strings.TrimSpace(cfg.Agent.AudioSource)
	if audioSource == "" {
		audioSource = "auto"
	}
	cmd := []string{
		binary,
		"--listen", strings.TrimSpace(cfg.Agent.Listen),
		"--psk-file", pskFile,
		"--source", "wlroots",
		"--wayland-display", display,
		"--fps", strconv.Itoa(fps),
		"--audio-source", audioSource,
	}
	optional := []struct {
		value string
		flag  string
	}{
		{cfg.Agent.AudioDevice, "--audio-device"},
		{cfg.Agent.AudioCommand, "--audio-command"},
		{cfg.Agent.Bitrate, "--bitrate"},
		{cfg.Agent.AudioBitrate, "--audio-bitrate"},
		{cfg.Agent.Encoder, "--encoder"},
	}
	for _, item := range optional {
		value := strings.TrimSpace(item.value)
		if value != "" {
			cmd = append(cmd, item.flag, value)
		}
	}
	return cmd, nil
}

func RenderAgentUnit(cfg Config) (string, error) {
	cmd, err := AgentCommand(cfg)
	if err != nil {
		return "", err
	}
	parts := make([]string, len(cmd))
	for i, arg := range cmd {
		parts[i] = SystemdArg(arg)
	}
	return fmt.Sprintf(`[Unit]
Description=Handbeam remote screen, audio and input agent
After=%s
Wants=%s

[Service]
Type=simple
ExecStart=%s
Restart=on-failure
RestartSec=2

[Install]
WantedBy=default.target
`, WaylandUnit, WaylandUnit, strings.Join(parts, " ")), nil
}

func UnitPath(name string) (string, error) {
	dir, err := UnitDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, name), nil
}

func WriteUnit(out io.Writer, name, content string) (bool, error) {
	path, err := UnitPath(name)
	if err != nil {
		return false, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return false, err
	}
	if old, err := os.ReadFile(path); err == nil {
		if string(old) == content {
			fmt.Fprintf(out, "unit unchanged: %s\n", path)
			return false, nil
		}
		backup, err := backupFile(path)
		if err != nil {
			return false, fmt.Errorf("backup %s: %w", path, err)
		}
		fmt.Fprintf(out, "updating %s (previous copy: %s)\n", path, backup)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return false, err
	}
	_ = os.Chmod(path, 0o644)
	fmt.Fprintf(out, "wrote %s\n", path)
	return true, nil
}

func EnsurePSKFile(out io.Writer, cfg Config) (string, error) {
	path, err := ExpandPath(cfg.Agent.PSKFile)
	if err != nil {
		return "", fmt.Errorf("resolve PSK path: %w", err)
	}
	if info, err := os.Stat(path); err == nil {
		if info.IsDir() {
			return "", fmt.Errorf("PSK path is a directory: %s", path)
		}
		return path, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", err
	}
	_ = os.Chmod(filepath.Dir(path), 0o700)
	secret := make([]byte, 16)
	if _, err := rand.Read(secret); err != nil {
		return "", fmt.Errorf("generate PSK: %w", err)
	}
	text := hex.EncodeToString(secret) + "\n"
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		return "", err
	}
	_ = os.Chmod(path, 0o600)
	fmt.Fprintf(out, "generated pre-shared key: %s\n", path)
	return path, nil
}
