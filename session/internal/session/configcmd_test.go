package session

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"
)

func TestExampleConfigMatchesDefaults(t *testing.T) {
	cfg := DefaultConfig()
	if err := toml.Unmarshal([]byte(ExampleConfig), &cfg); err != nil {
		t.Fatalf("example config does not parse: %v", err)
	}
	defaults := DefaultConfig()
	if cfg != defaults {
		t.Fatalf("example config differs from defaults:\nwant %+v\ngot  %+v", defaults, cfg)
	}
	if err := ValidateConfig(cfg); err != nil {
		t.Fatalf("default/example config should validate: %v", err)
	}
}

func TestConfigCommands(t *testing.T) {
	home, _ := tempHome(t)
	path := filepath.Join(home, ".config", "handbeam", "session.toml")

	var out strings.Builder
	if err := ConfigPathCommand(&out); err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(out.String()) != path {
		t.Fatalf("path output = %q, want %q", out.String(), path)
	}

	out.Reset()
	if err := ConfigView(&out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "config: "+path) || !strings.Contains(out.String(), "not present") {
		t.Fatalf("unexpected missing-config view:\n%s", out.String())
	}

	out.Reset()
	if err := ConfigInit(&out, false); err != nil {
		t.Fatalf("init failed: %v\n%s", err, out.String())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != ExampleConfig {
		t.Fatalf("written config does not match example:\n%s", data)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o644 {
		t.Fatalf("config mode issue: info=%v err=%v", info, err)
	}

	if err := ConfigInit(&strings.Builder{}, false); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("expected existing config error, got %v", err)
	}

	out.Reset()
	if err := ConfigView(&out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "config: "+path) || !strings.Contains(out.String(), "[display]") {
		t.Fatalf("unexpected config view:\n%s", out.String())
	}

	out.Reset()
	if err := ConfigExample(&out); err != nil {
		t.Fatal(err)
	}
	if out.String() != ExampleConfig {
		t.Fatal("example output mismatch")
	}

	out.Reset()
	if err := ConfigValidate(&out); err != nil {
		t.Fatalf("validate failed: %v", err)
	}
	if !strings.Contains(out.String(), "config valid: "+path) {
		t.Fatalf("unexpected validate output:\n%s", out.String())
	}

	out.Reset()
	if err := ConfigInit(&out, true); err != nil {
		t.Fatalf("forced init failed: %v\n%s", err, out.String())
	}
	backups, err := filepath.Glob(path + ".bak-*")
	if err != nil || len(backups) == 0 {
		t.Fatalf("expected backup after --force, got %v err=%v", backups, err)
	}
}

func TestConfigValidateRejectsInvalidValues(t *testing.T) {
	cases := []struct {
		name string
		edit func(*Config)
		want string
	}{
		{
			name: "display source",
			edit: func(cfg *Config) { cfg.Display.Source = "bogus" },
			want: "invalid [display] source",
		},
		{
			name: "display size",
			edit: func(cfg *Config) { cfg.Display.ManagedSway.Width = 0 },
			want: "invalid display size",
		},
		{
			name: "libseat",
			edit: func(cfg *Config) { cfg.Display.ManagedSway.LibseatBackend = "bogus" },
			want: "libseat_backend",
		},
		{
			name: "agent privilege",
			edit: func(cfg *Config) { cfg.Agent.Privilege = "root" },
			want: "agent.privilege",
		},
		{
			name: "fps",
			edit: func(cfg *Config) { cfg.Agent.FPS = 99 },
			want: "agent.fps",
		},
		{
			name: "audio source",
			edit: func(cfg *Config) { cfg.Agent.AudioSource = "bogus" },
			want: "agent.audio_source",
		},
		{
			name: "audio command",
			edit: func(cfg *Config) { cfg.Agent.AudioSource = "command"; cfg.Agent.AudioCommand = "" },
			want: "audio_command",
		},
		{
			name: "agent binary",
			edit: func(cfg *Config) { cfg.Agent.Binary = " " },
			want: "agent.binary",
		},
		{
			name: "tasks max",
			edit: func(cfg *Config) { cfg.Tasks.TasksMax = -1 },
			want: "tasks.tasks_max",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := DefaultConfig()
			tc.edit(&cfg)
			err := ValidateConfig(cfg)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected error containing %q, got %v", tc.want, err)
			}
		})
	}
}
