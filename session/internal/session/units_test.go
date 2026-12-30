package session

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSystemdArg(t *testing.T) {
	cases := map[string]string{
		"":                 `""`,
		"simple":           "simple",
		"[::]:8480":        "[::]:8480",
		"path with spaces": `"path with spaces"`,
		`a"b`:              `"a\"b"`,
		`50% done`:         `"50%% done"`,
		`$HOME/x`:          `$$HOME/x`,
		`a;b#c`:            `"a;b#c"`,
	}
	for input, want := range cases {
		if got := SystemdArg(input); got != want {
			t.Errorf("SystemdArg(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestRenderAgentUnitQuotesAudioCommand(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Agent.AudioSource = "command"
	cfg.Agent.AudioCommand = "ffmpeg -f lavfi -i sine=frequency=440:50% -f s16le pipe:1"
	unit, err := RenderAgentUnit(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(unit, `--audio-command "ffmpeg -f lavfi -i sine=frequency=440:50%% -f s16le pipe:1"`) {
		t.Fatalf("expected quoted audio command in unit:\n%s", unit)
	}
	if !strings.Contains(unit, "After=wayland-kiosk.service") {
		t.Fatalf("expected wayland ordering:\n%s", unit)
	}
}

func TestRenderWaylandUnitUsesSpecifier(t *testing.T) {
	unit := RenderWaylandUnit()
	if !strings.Contains(unit, "ExecStart=%h/.local/bin/handbeam-session serve-wayland") {
		t.Fatalf("unexpected wayland unit:\n%s", unit)
	}
}

func TestRenderVirpipeUnitUsesSpecifier(t *testing.T) {
	unit := RenderVirpipeUnit("/usr/bin/virgl_test_server")
	if !strings.Contains(unit, "ExecStart=/usr/bin/virgl_test_server --use-egl-surfaceless --socket-path=%t/virpipe/vtest.sock") {
		t.Fatalf("unexpected virpipe unit:\n%s", unit)
	}
}

func TestEnsureSwayConfigGeneratedAndCustom(t *testing.T) {
	home, _ := tempHome(t)
	cfg := DefaultConfig()
	path, err := EnsureSwayConfig(&strings.Builder{}, cfg)
	if err != nil {
		t.Fatal(err)
	}
	wantPath := filepath.Join(home, ".config", "handbeam", "sway.conf")
	if path != wantPath {
		t.Fatalf("path = %q, want %q", path, wantPath)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "output * resolution 640x480") {
		t.Fatalf("unexpected sway config:\n%s", data)
	}
	cfg.Session.Width = 800
	cfg.Session.Height = 600
	if _, err := EnsureSwayConfig(&strings.Builder{}, cfg); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(path)
	if !strings.Contains(string(data), "output * resolution 800x600") {
		t.Fatalf("generated config not updated:\n%s", data)
	}
	custom := "# custom\noutput * resolution 1024x768\n"
	if err := os.WriteFile(path, []byte(custom), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg.Session.Width = 320
	cfg.Session.Height = 240
	if _, err := EnsureSwayConfig(&strings.Builder{}, cfg); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(path)
	if string(data) != custom {
		t.Fatalf("custom config was overwritten:\n%s", data)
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
