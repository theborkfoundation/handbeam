package session

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

func clampColor(value float64) uint8 {
	if value < 0 {
		return 0
	}
	if value > 255 {
		return 255
	}
	return uint8(math.Round(value))
}

func writeGeneratedBackground(path string) error {
	const width = 640
	const height = 480
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	cx := float64(width) * 0.5
	cy := float64(height) * 0.42
	for y := 0; y < height; y++ {
		t := float64(y) / float64(height-1)
		for x := 0; x < width; x++ {
			dx := (float64(x) - cx) / (float64(width) * 0.72)
			dy := (float64(y) - cy) / (float64(height) * 0.72)
			glow := math.Max(0, 1-math.Sqrt(dx*dx+dy*dy))
			glow *= glow
			r := 14 + 9*(1-t) + 24*glow
			g := 19 + 12*(1-t) + 34*glow
			b := 28 + 18*(1-t) + 52*glow
			img.SetRGBA(x, y, color.RGBA{R: clampColor(r), G: clampColor(g), B: clampColor(b), A: 255})
		}
	}
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := png.Encode(file, img); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Chmod(path, 0o644)
}

func backgroundDirective(cfg Config) (string, error) {
	background := strings.TrimSpace(cfg.Display.ManagedSway.Background)
	if background == "" {
		path := filepath.Join(filepath.Dir(SwayConfigPath()), "background.png")
		return fmt.Sprintf("output * bg %s fill", strconv.Quote(path)), nil
	}
	if strings.HasPrefix(background, "#") {
		return fmt.Sprintf("output * bg %s solid_color", background), nil
	}
	path, err := ExpandPath(background)
	if err != nil {
		return "", fmt.Errorf("display.managed_sway.background: %w", err)
	}
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return "", fmt.Errorf("display.managed_sway.background image not found: %s", path)
	}
	return fmt.Sprintf("output * bg %s fill", strconv.Quote(path)), nil
}

func RenderSwayConfig(cfg Config) (string, error) {
	width := cfg.Display.ManagedSway.Width
	if width <= 0 {
		width = 640
	}
	height := cfg.Display.ManagedSway.Height
	if height <= 0 {
		height = 480
	}
	background, err := backgroundDirective(cfg)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s\nxwayland disable\noutput * resolution %dx%d\n%s\nfor_window [app_id=\".*\"] fullscreen enable\nfor_window [class=\".*\"] fullscreen enable\n",
		generatedSwayHeader, width, height, background), nil
}

func SwayConfigPath() string {
	return filepath.Join(RuntimeDir(), "handbeam-session", "sway.conf")
}

func EnsureSwayConfig(cfg Config) (string, error) {
	path := SwayConfigPath()
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	_ = os.Chmod(dir, 0o700)
	if strings.TrimSpace(cfg.Display.ManagedSway.Background) == "" {
		if err := writeGeneratedBackground(filepath.Join(dir, "background.png")); err != nil {
			return "", err
		}
	}
	rendered, err := RenderSwayConfig(cfg)
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(path, []byte(rendered), 0o644); err != nil {
		return "", err
	}
	_ = os.Chmod(path, 0o644)
	return path, nil
}

func ResolveLibseat(cfg Config) (string, error) {
	value := strings.ToLower(strings.TrimSpace(cfg.Display.ManagedSway.LibseatBackend))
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
		return "", fmt.Errorf("invalid [display.managed_sway] libseat_backend: %q (use auto, seatd or builtin)", value)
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
	source, err := DisplaySource(cfg)
	if err != nil {
		return nil, err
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
		"--fps", strconv.Itoa(fps),
		"--audio-source", audioSource,
	}
	switch source {
	case "managed-sway", "external-sway":
		display, err := SwayDisplayName(cfg)
		if err != nil {
			return nil, err
		}
		cmd = append(cmd, "--source", "wlroots", "--wayland-display", display)
	case "kmsdrm":
		device := strings.TrimSpace(cfg.Display.KMSDRM.Device)
		if device == "" {
			device = "/dev/dri/card0"
		}
		cmd = append(cmd, "--source", "kmsdrm", "--kms-device", device)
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
