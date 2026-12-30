package session

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type InstallOptions struct {
	Virpipe *bool
	Agent   *bool
	Libseat string
}

func statePath(name string) (string, error) {
	dir, err := StateDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, name), nil
}

func readStateHash(name string) string {
	path, err := statePath(name)
	if err != nil {
		return ""
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

func writeStateHash(name, hash string) error {
	path, err := statePath(name)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(hash+"\n"), 0o644)
}

func computeWaylandHash(cfg Config, swayConfigPath string) (string, error) {
	sessionData, err := json.Marshal(cfg.Session)
	if err != nil {
		return "", err
	}
	swayData, err := os.ReadFile(swayConfigPath)
	if err != nil {
		return "", err
	}
	hasher := sha256.New()
	_, _ = hasher.Write(sessionData)
	_, _ = hasher.Write([]byte{0})
	_, _ = hasher.Write(swayData)
	return hex.EncodeToString(hasher.Sum(nil)), nil
}

func computeFileHash(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

func InstallScript(out io.Writer) (bool, error) {
	src, err := os.Executable()
	if err != nil {
		return false, fmt.Errorf("find current executable: %w", err)
	}
	if resolved, err := filepath.EvalSymlinks(src); err == nil {
		src = resolved
	}
	home, err := HomeDir()
	if err != nil {
		return false, err
	}
	target := filepath.Join(home, ".local", "bin", ScriptName)
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return false, err
	}
	newBytes, err := os.ReadFile(src)
	if err != nil {
		return false, fmt.Errorf("read current executable: %w", err)
	}
	if src == target {
		fmt.Fprintf(out, "already installed: %s\n", target)
		return false, nil
	}
	existed := false
	if oldBytes, err := os.ReadFile(target); err == nil {
		existed = true
		if string(oldBytes) == string(newBytes) {
			_ = os.Chmod(target, 0o755)
			fmt.Fprintf(out, "already installed: %s\n", target)
			return false, nil
		}
	}
	tmp, err := os.CreateTemp(filepath.Dir(target), ".handbeam-session-*")
	if err != nil {
		return false, err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(newBytes); err != nil {
		_ = tmp.Close()
		return false, err
	}
	if err := tmp.Chmod(0o755); err != nil {
		_ = tmp.Close()
		return false, err
	}
	if err := tmp.Close(); err != nil {
		return false, err
	}
	if err := os.Rename(tmpName, target); err != nil {
		return false, err
	}
	cleanup = false
	_ = os.Chmod(target, 0o755)
	action := "installed"
	if existed {
		action = "updated"
	}
	fmt.Fprintf(out, "%s %s\n", action, target)
	return true, nil
}

func applyInstallOptions(cfg *Config, existed bool, opts InstallOptions) (bool, error) {
	changed := !existed
	if opts.Virpipe != nil && cfg.Virpipe.Enabled != *opts.Virpipe {
		cfg.Virpipe.Enabled = *opts.Virpipe
		changed = true
	}
	if opts.Agent != nil && cfg.Agent.Enabled != *opts.Agent {
		cfg.Agent.Enabled = *opts.Agent
		changed = true
	}
	libseat := strings.ToLower(strings.TrimSpace(opts.Libseat))
	if libseat != "" {
		switch libseat {
		case "auto", "seatd", "builtin":
		default:
			return false, fmt.Errorf("invalid --libseat %q (use auto, seatd or builtin)", opts.Libseat)
		}
		if strings.ToLower(strings.TrimSpace(cfg.Session.LibseatBackend)) != libseat {
			cfg.Session.LibseatBackend = libseat
			changed = true
		}
	}
	return changed, nil
}

func Install(out io.Writer, opts InstallOptions) error {
	if os.Geteuid() == 0 {
		return errors.New("install must be run as the session user, not root")
	}

	cfg, existed, err := LoadConfig(false)
	if err != nil {
		return err
	}
	changed, err := applyInstallOptions(&cfg, existed, opts)
	if err != nil {
		return err
	}
	if !existed || changed {
		if _, err := WriteConfigFile(out, cfg); err != nil {
			return err
		}
	} else {
		path, _ := ConfigPath()
		fmt.Fprintf(out, "config unchanged: %s\n", path)
		if dir, err := ConfigDir(); err == nil {
			_ = os.Chmod(dir, 0o700)
		}
	}

	if _, err := exec.LookPath("sway"); err != nil {
		return errors.New("sway not found; install sway first")
	}
	swayConf, err := EnsureSwayConfig(out, cfg)
	if err != nil {
		return err
	}
	if _, err := os.Stat(swayConf); err != nil {
		return fmt.Errorf("sway config missing: %s", swayConf)
	}

	var virpipeServer string
	if cfg.Virpipe.Enabled {
		server, err := exec.LookPath("virgl_test_server")
		if err != nil {
			return errors.New("virgl_test_server not found; install mesa-utils-extra or pass --no-virpipe")
		}
		virpipeServer = server
	}

	var agentBinary string
	if cfg.Agent.Enabled {
		agentBinary, err = ExpandPath(cfg.Agent.Binary)
		if err != nil {
			return err
		}
		info, statErr := os.Stat(agentBinary)
		if statErr != nil || !info.Mode().IsRegular() || info.Mode()&0o111 == 0 {
			return fmt.Errorf("agent binary not found or not executable: %s\ninstall it or pass --no-agent", agentBinary)
		}
		if _, err := EnsurePSKFile(out, cfg); err != nil {
			return err
		}
	}

	unitsDir, err := UnitDir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(unitsDir, 0o755); err != nil {
		return err
	}
	scriptChanged, err := InstallScript(out)
	if err != nil {
		return err
	}

	waylandChanged, err := WriteUnit(out, WaylandUnit, RenderWaylandUnit())
	if err != nil {
		return err
	}
	virpipeChanged := false
	if cfg.Virpipe.Enabled {
		virpipeChanged, err = WriteUnit(out, VirpipeUnit, RenderVirpipeUnit(virpipeServer))
		if err != nil {
			return err
		}
	}
	agentChanged := false
	if cfg.Agent.Enabled {
		agentUnit, err := RenderAgentUnit(cfg)
		if err != nil {
			return err
		}
		agentChanged, err = WriteUnit(out, AgentUnit, agentUnit)
		if err != nil {
			return err
		}
	}

	EnsureLinger(out)
	if err := DaemonReload(out); err != nil {
		return err
	}

	if !cfg.Virpipe.Enabled {
		StopDisable(out, VirpipeUnit)
	}
	if !cfg.Agent.Enabled {
		StopDisable(out, AgentUnit)
	}

	runtime := RuntimeDir()
	display := strings.TrimSpace(cfg.Session.WaylandDisplay)
	if display == "" {
		display = "wayland-kiosk"
	}
	waylandSocket := filepath.Join(runtime, display)

	waylandHash, err := computeWaylandHash(cfg, swayConf)
	if err != nil {
		return err
	}
	waylandStateChanged := readStateHash("wayland.state") != waylandHash
	waylandActive, err := IsActive(WaylandUnit)
	if err != nil {
		return err
	}
	if err := EnableUnit(out, WaylandUnit); err != nil {
		return err
	}
	if waylandChanged || scriptChanged || waylandStateChanged || !waylandActive {
		if err := RestartUnit(out, WaylandUnit); err != nil {
			return err
		}
	}
	if err := WaitForPath(waylandSocket, 15*time.Second, "Wayland socket"); err != nil {
		return err
	}
	if err := writeStateHash("wayland.state", waylandHash); err != nil {
		return err
	}

	if cfg.Virpipe.Enabled {
		virpipeActive, err := IsActive(VirpipeUnit)
		if err != nil {
			return err
		}
		if err := EnableUnit(out, VirpipeUnit); err != nil {
			return err
		}
		if virpipeChanged || !virpipeActive {
			if err := RestartUnit(out, VirpipeUnit); err != nil {
				return err
			}
		}
		if err := WaitForPath(filepath.Join(runtime, derivedVirpipeSock), 8*time.Second, "virpipe socket"); err != nil {
			return err
		}
	}

	if cfg.Agent.Enabled {
		agentActive, err := IsActive(AgentUnit)
		if err != nil {
			return err
		}
		agentHash, err := computeFileHash(agentBinary)
		if err != nil {
			return err
		}
		agentStateChanged := readStateHash("agent.state") != agentHash
		if err := EnableUnit(out, AgentUnit); err != nil {
			return err
		}
		if agentChanged || agentStateChanged || !agentActive {
			if err := RestartUnit(out, AgentUnit); err != nil {
				return err
			}
		}
		if err := writeStateHash("agent.state", agentHash); err != nil {
			return err
		}
	}

	fmt.Fprintln(out)
	fmt.Fprintf(out, "wayland: %s (%s)\n", WaylandUnit, waylandSocket)
	if cfg.Virpipe.Enabled {
		fmt.Fprintf(out, "virpipe: enabled (%s)\n", filepath.Join(runtime, derivedVirpipeSock))
	} else {
		fmt.Fprintln(out, "virpipe: disabled")
	}
	if cfg.Agent.Enabled {
		fmt.Fprintf(out, "agent: %s (%s)\n", AgentUnit, agentBinary)
	} else {
		fmt.Fprintln(out, "agent: disabled")
	}
	installed := filepath.Join(targetHomeBin(), ScriptName)
	fmt.Fprintf(out, "run commands: %s run -- <command>\n", installed)
	fmt.Fprintf(out, "status:       %s status\n", installed)
	fmt.Fprintf(out, "checks:       %s doctor\n", installed)
	return nil
}

func targetHomeBin() string {
	home, err := HomeDir()
	if err != nil {
		return "~/.local/bin"
	}
	return filepath.Join(home, ".local", "bin")
}
