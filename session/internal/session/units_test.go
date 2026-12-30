package session

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRenderSwayConfig(t *testing.T) {
	cfg := DefaultConfig()
	got := RenderSwayConfig(cfg)
	for _, want := range []string{
		generatedSwayHeader,
		"xwayland disable",
		"output * resolution 640x480",
		"for_window [class=\".*\"] fullscreen enable",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
}

func TestEnsureSwayConfigGeneratedRuntime(t *testing.T) {
	home, runtime := tempHome(t)
	cfg := DefaultConfig()
	cfg.Session.Width = 800
	cfg.Session.Height = 600
	path, err := EnsureSwayConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	wantPath := filepath.Join(runtime, "handbeam-session", "sway.conf")
	if path != wantPath {
		t.Fatalf("path = %q, want %q", path, wantPath)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "output * resolution 800x600") {
		t.Fatalf("unexpected sway config:\n%s", data)
	}
	// Generated runtime config should be regenerated from config each time.
	cfg.Session.Width = 1024
	cfg.Session.Height = 768
	if _, err := EnsureSwayConfig(cfg); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(path)
	if !strings.Contains(string(data), "output * resolution 1024x768") {
		t.Fatalf("generated config not updated:\n%s", data)
	}
	_ = home
}

func TestEnsureSwayConfigCustom(t *testing.T) {
	home, _ := tempHome(t)
	cfg := DefaultConfig()
	customPath := filepath.Join(home, "my-sway.conf")
	cfg.Session.SwayConfig = customPath
	if _, err := EnsureSwayConfig(cfg); err == nil {
		t.Fatal("expected missing custom sway config error")
	}
	custom := "# custom\noutput * resolution 1024x768\n"
	if err := os.WriteFile(customPath, []byte(custom), 0o644); err != nil {
		t.Fatal(err)
	}
	path, err := EnsureSwayConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if path != customPath {
		t.Fatalf("path = %q want %q", path, customPath)
	}
	data, _ := os.ReadFile(customPath)
	if string(data) != custom {
		t.Fatalf("custom config was modified:\n%s", data)
	}
}

func TestResolveLibseatExplicit(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Session.LibseatBackend = "seatd"
	if got, err := ResolveLibseat(cfg); err != nil || got != "seatd" {
		t.Fatalf("got %q err %v", got, err)
	}
	cfg.Session.LibseatBackend = "builtin"
	if got, err := ResolveLibseat(cfg); err != nil || got != "builtin" {
		t.Fatalf("got %q err %v", got, err)
	}
	cfg.Session.LibseatBackend = "nonsense"
	if _, err := ResolveLibseat(cfg); err == nil {
		t.Fatal("expected invalid libseat error")
	}
}

func TestAgentCommandAndResolveBinary(t *testing.T) {
	home, _ := tempHome(t)
	agentBin := filepath.Join(home, "handbeam-agent")
	if err := os.WriteFile(agentBin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := DefaultConfig()
	resolved, err := ResolveAgentBinary(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if resolved != agentBin {
		t.Fatalf("resolved = %q want %q", resolved, agentBin)
	}
	cfg.Agent.AudioSource = "auto"
	cfg.Agent.AudioDevice = "handbeam_sink.monitor"
	cfg.Agent.Bitrate = "2000k"
	cmd, err := AgentCommand(cfg, resolved)
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(cmd, " ")
	for _, want := range []string{
		agentBin,
		"--listen [::]:8480",
		"--psk-file " + filepath.Join(home, ".config", "handbeam", "psk"),
		"--source wlroots",
		"--wayland-display wayland-kiosk",
		"--fps 20",
		"--audio-source auto",
		"--audio-device handbeam_sink.monitor",
		"--bitrate 2000k",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("agent command missing %q:\n%s", want, joined)
		}
	}
}

func TestEnsurePSKFile(t *testing.T) {
	_, _ = tempHome(t)
	cfg := DefaultConfig()
	var out strings.Builder
	path, err := EnsurePSKFile(&out, cfg)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("PSK mode = %o, want 600", info.Mode().Perm())
	}
	data1, _ := os.ReadFile(path)
	if len(strings.TrimSpace(string(data1))) < 32 {
		t.Fatalf("PSK too short: %q", data1)
	}
	// Second call keeps the existing key.
	if _, err := EnsurePSKFile(&out, cfg); err != nil {
		t.Fatal(err)
	}
	data2, _ := os.ReadFile(path)
	if string(data1) != string(data2) {
		t.Fatal("existing PSK was overwritten")
	}
}

func TestShellQuoteAndJoin(t *testing.T) {
	if got := ShellQuote("simple/path"); got != "simple/path" {
		t.Fatalf("simple quote: %q", got)
	}
	if got := ShellQuote("a b"); got != "'a b'" {
		t.Fatalf("space quote: %q", got)
	}
	if got := ShellQuote("it's"); got != `'it'\''s'` {
		t.Fatalf("single quote: %q", got)
	}
	if got := ShellJoin([]string{"./game", "--foo", "a b"}); got != "./game --foo 'a b'" {
		t.Fatalf("join: %q", got)
	}
}
