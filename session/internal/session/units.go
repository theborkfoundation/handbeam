package session

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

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

func SwayConfigPath(cfg Config) (string, bool, error) {
	value := strings.TrimSpace(cfg.Session.SwayConfig)
	if value == "" {
		return filepath.Join(RuntimeDir(), "handbeam-session", "sway.conf"), true, nil
	}
	path, err := ExpandPath(value)
	if err != nil {
		return "", false, fmt.Errorf("resolve sway config path: %w", err)
	}
	return path, false, nil
}

func EnsureSwayConfig(cfg Config) (string, error) {
	path, generated, err := SwayConfigPath(cfg)
	if err != nil {
		return "", err
	}
	if !generated {
		info, statErr := os.Stat(path)
		if statErr != nil || info.IsDir() {
			return "", fmt.Errorf("sway config not found: %s", path)
		}
		return path, nil
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	_ = os.Chmod(dir, 0o700)
	if err := os.WriteFile(path, []byte(RenderSwayConfig(cfg)), 0o644); err != nil {
		return "", err
	}
	_ = os.Chmod(path, 0o644)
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

func isExecutableFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Mode()&0o111 != 0
}

func ResolveAgentBinary(cfg Config) (string, error) {
	raw := strings.TrimSpace(cfg.Agent.Binary)
	if raw == "" {
		return "", errors.New("agent binary path is empty")
	}
	if raw == "~" || strings.HasPrefix(raw, "~/") || strings.ContainsRune(raw, '/') {
		path, err := ExpandPath(raw)
		if err != nil {
			return "", fmt.Errorf("agent binary path: %w", err)
		}
		if !isExecutableFile(path) {
			return "", fmt.Errorf("agent binary not found or not executable: %s", path)
		}
		return path, nil
	}
	if path, err := ExpandPath(raw); err == nil && isExecutableFile(path) {
		return path, nil
	}
	path, err := exec.LookPath(raw)
	if err != nil {
		return "", fmt.Errorf("agent binary not found or not executable: %s", raw)
	}
	return path, nil
}

func AgentCommand(cfg Config, binary string) ([]string, error) {
	display := strings.TrimSpace(cfg.Session.WaylandDisplay)
	if display == "" {
		display = "wayland-kiosk"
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
	listen := strings.TrimSpace(cfg.Agent.Listen)
	if listen == "" {
		listen = "[::]:8480"
	}
	cmd := []string{
		binary,
		"--listen", listen,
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
