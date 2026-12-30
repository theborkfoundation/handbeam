package session

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func currentExecutablePath() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("find current executable: %w", err)
	}
	if resolved, resolveErr := filepath.EvalSymlinks(exe); resolveErr == nil {
		exe = resolved
	}
	return exe, nil
}

func waylandDisplay(cfg Config) string {
	display := strings.TrimSpace(cfg.Session.WaylandDisplay)
	if display == "" {
		return "wayland-kiosk"
	}
	return display
}

func removePathIfExists(path string) {
	if _, err := os.Lstat(path); err == nil {
		_ = os.Remove(path)
	}
}

func ensureWayland(out io.Writer, cfg Config) error {
	if _, err := EnsureSwayConfig(cfg); err != nil {
		return err
	}
	signature, command, err := waylandSpec(cfg)
	if err != nil {
		return err
	}
	runtime := RuntimeDir()
	display := waylandDisplay(cfg)
	socketPath := filepath.Join(runtime, display)

	active, err := IsActive(WaylandUnit)
	if err != nil {
		return err
	}
	restart := false
	if active {
		if readSignature(waylandSignatureFile) != signature {
			fmt.Fprintf(out, "restarting %s (configuration changed)\n", WaylandUnit)
			restart = true
		} else if !pathReady(socketPath, 2*time.Second) {
			fmt.Fprintf(out, "restarting %s (socket missing)\n", WaylandUnit)
			restart = true
		}
	}
	if restart {
		if _, err := StopUnit(out, WaylandUnit); err != nil {
			return err
		}
		removePathIfExists(socketPath)
		removeSignature(waylandSignatureFile)
	}
	if !active || restart {
		removePathIfExists(socketPath)
		fmt.Fprintf(out, "starting %s\n", WaylandUnit)
		if err := StartTransientUnit(WaylandUnit, "Handbeam Wayland kiosk", "always", command); err != nil {
			return err
		}
		if err := WaitForPath(socketPath, 15*time.Second, "Wayland socket"); err != nil {
			return err
		}
		if err := writeSignature(waylandSignatureFile, signature); err != nil {
			return err
		}
	}
	return nil
}

func ensureVirpipe(out io.Writer, cfg Config) error {
	signature, command, err := virpipeSpec(cfg)
	if err != nil {
		return err
	}
	runtime := RuntimeDir()
	socketPath := filepath.Join(runtime, derivedVirpipeSock)
	socketDir := filepath.Dir(socketPath)

	active, err := IsActive(VirpipeUnit)
	if err != nil {
		return err
	}
	restart := false
	if active {
		if readSignature(virpipeSignatureFile) != signature {
			fmt.Fprintf(out, "restarting %s (configuration changed)\n", VirpipeUnit)
			restart = true
		} else if !pathReady(socketPath, 2*time.Second) {
			fmt.Fprintf(out, "restarting %s (socket missing)\n", VirpipeUnit)
			restart = true
		}
	}
	if restart {
		if _, err := StopUnit(out, VirpipeUnit); err != nil {
			return err
		}
		removePathIfExists(socketPath)
		removeSignature(virpipeSignatureFile)
	}
	if !active || restart {
		if err := os.MkdirAll(socketDir, 0o700); err != nil {
			return err
		}
		_ = os.Chmod(socketDir, 0o700)
		removePathIfExists(socketPath)
		fmt.Fprintf(out, "starting %s\n", VirpipeUnit)
		if err := StartTransientUnit(VirpipeUnit, "Handbeam virpipe server", "always", command); err != nil {
			return err
		}
		if err := WaitForPath(socketPath, 8*time.Second, "virpipe socket"); err != nil {
			return err
		}
		if err := writeSignature(virpipeSignatureFile, signature); err != nil {
			return err
		}
	}
	return nil
}

func waitAgentHealth(cfg Config, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	lastDetail := ""
	for {
		ok, detail := probeAgentHealth(cfg.Agent.Listen)
		if ok {
			return nil
		}
		lastDetail = detail
		if time.Now().After(deadline) {
			break
		}
		time.Sleep(150 * time.Millisecond)
	}
	return fmt.Errorf("agent health check failed: %s\ncheck: %s logs agent", lastDetail, ScriptName)
}

func ensureAgent(out io.Writer, cfg Config) error {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		return errors.New("ffmpeg not found; install ffmpeg or disable the agent")
	}
	if _, err := EnsurePSKFile(out, cfg); err != nil {
		return err
	}
	signature, command, err := agentSpec(cfg)
	if err != nil {
		return err
	}
	active, err := IsActive(AgentUnit)
	if err != nil {
		return err
	}
	restart := false
	if active {
		if readSignature(agentSignatureFile) != signature {
			fmt.Fprintf(out, "restarting %s (configuration changed)\n", AgentUnit)
			restart = true
		} else if err := waitAgentHealth(cfg, 2*time.Second); err != nil {
			fmt.Fprintf(out, "restarting %s (agent not healthy)\n", AgentUnit)
			restart = true
		}
	}
	if restart {
		if _, err := StopUnit(out, AgentUnit); err != nil {
			return err
		}
		removeSignature(agentSignatureFile)
	}
	if !active || restart {
		fmt.Fprintf(out, "starting %s\n", AgentUnit)
		if err := StartTransientUnit(AgentUnit, "Handbeam remote screen, audio and input agent", "on-failure", command); err != nil {
			return err
		}
		if err := waitAgentHealth(cfg, 8*time.Second); err != nil {
			return err
		}
		if err := writeSignature(agentSignatureFile, signature); err != nil {
			return err
		}
	}
	return nil
}

func stopDisabledServices(out io.Writer, cfg Config) error {
	if !cfg.Virpipe.Enabled {
		stopped, err := StopUnit(out, VirpipeUnit)
		if err != nil {
			return err
		}
		if stopped {
			fmt.Fprintf(out, "stopped %s (disabled)\n", VirpipeUnit)
		}
		removeSignature(virpipeSignatureFile)
		removePathIfExists(filepath.Join(RuntimeDir(), derivedVirpipeSock))
		_ = os.Remove(filepath.Join(RuntimeDir(), "virpipe"))
	}
	if !cfg.Agent.Enabled {
		stopped, err := StopUnit(out, AgentUnit)
		if err != nil {
			return err
		}
		if stopped {
			fmt.Fprintf(out, "stopped %s (disabled)\n", AgentUnit)
		}
		removeSignature(agentSignatureFile)
	}
	return nil
}

func Up(out io.Writer) error {
	cfg, _, err := LoadConfig()
	if err != nil {
		return err
	}
	if err := stopDisabledServices(out, cfg); err != nil {
		return err
	}
	if err := ensureWayland(out, cfg); err != nil {
		return err
	}
	if cfg.Virpipe.Enabled {
		if err := ensureVirpipe(out, cfg); err != nil {
			return err
		}
	}
	if cfg.Agent.Enabled {
		if err := ensureAgent(out, cfg); err != nil {
			return err
		}
	}
	return Status(out)
}

func sessionNotReadyError(detail string) error {
	return fmt.Errorf("%s\nrun `%s up` first", detail, ScriptName)
}

// ValidateSession confirms that services are running and were started from the
// current configuration. It never starts, stops, or writes anything.
func ValidateSession(cfg Config) error {
	inactive := []string{}
	waylandActive, err := IsActive(WaylandUnit)
	if err != nil {
		return err
	}
	if !waylandActive {
		inactive = append(inactive, WaylandUnit+" is inactive")
	}
	virpipeActive, err := IsActive(VirpipeUnit)
	if err != nil {
		return err
	}
	if cfg.Virpipe.Enabled && !virpipeActive {
		inactive = append(inactive, VirpipeUnit+" is inactive")
	}
	agentActive, err := IsActive(AgentUnit)
	if err != nil {
		return err
	}
	if cfg.Agent.Enabled && !agentActive {
		inactive = append(inactive, AgentUnit+" is inactive")
	}
	if len(inactive) > 0 {
		return sessionNotReadyError(fmt.Sprintf("session is not running (%s)", strings.Join(inactive, ", ")))
	}

	stale := []string{}
	if !cfg.Virpipe.Enabled && virpipeActive {
		stale = append(stale, VirpipeUnit+" is active but virpipe is disabled")
	}
	if !cfg.Agent.Enabled && agentActive {
		stale = append(stale, AgentUnit+" is active but agent is disabled")
	}
	waylandSig, _, err := waylandSpec(cfg)
	if err != nil {
		return sessionNotReadyError(fmt.Sprintf("cannot validate session configuration: %v", err))
	}
	if readSignature(waylandSignatureFile) != waylandSig {
		stale = append(stale, WaylandUnit+" configuration changed")
	}
	if cfg.Virpipe.Enabled {
		virpipeSig, _, err := virpipeSpec(cfg)
		if err != nil {
			return sessionNotReadyError(fmt.Sprintf("cannot validate session configuration: %v", err))
		}
		if readSignature(virpipeSignatureFile) != virpipeSig {
			stale = append(stale, VirpipeUnit+" configuration changed")
		}
	}
	if cfg.Agent.Enabled {
		agentSig, _, err := agentSpec(cfg)
		if err != nil {
			return sessionNotReadyError(fmt.Sprintf("cannot validate session configuration: %v", err))
		}
		if readSignature(agentSignatureFile) != agentSig {
			stale = append(stale, AgentUnit+" configuration changed")
		}
	}
	if len(stale) > 0 {
		return sessionNotReadyError(fmt.Sprintf("session is out of date (%s)", strings.Join(stale, ", ")))
	}

	runtime := RuntimeDir()
	waylandSocket := filepath.Join(runtime, waylandDisplay(cfg))
	if _, err := os.Stat(waylandSocket); err != nil {
		return sessionNotReadyError(fmt.Sprintf("session is not ready (Wayland socket missing: %s)", waylandSocket))
	}
	if cfg.Virpipe.Enabled {
		virpipeSocket := filepath.Join(runtime, derivedVirpipeSock)
		if _, err := os.Stat(virpipeSocket); err != nil {
			return sessionNotReadyError(fmt.Sprintf("session is not ready (virpipe socket missing: %s)", virpipeSocket))
		}
	}
	if cfg.Agent.Enabled {
		ok, detail := probeAgentHealth(cfg.Agent.Listen)
		if !ok {
			return sessionNotReadyError(fmt.Sprintf("session is not ready (agent health failed: %s)", detail))
		}
	}
	return nil
}

func Down(out io.Writer) error {
	cfg, _, err := LoadConfig()
	if err != nil {
		cfg = DefaultConfig()
	}
	stoppedAny := false
	for _, unit := range []string{AgentUnit, VirpipeUnit, WaylandUnit} {
		stopped, err := StopUnit(out, unit)
		if err != nil {
			return err
		}
		if stopped {
			fmt.Fprintf(out, "stopped %s\n", unit)
			stoppedAny = true
		} else {
			fmt.Fprintf(out, "not running %s\n", unit)
		}
	}
	removeSignature(waylandSignatureFile)
	removeSignature(virpipeSignatureFile)
	removeSignature(agentSignatureFile)
	runtime := RuntimeDir()
	alias := filepath.Join(runtime, waylandDisplay(cfg))
	if info, err := os.Lstat(alias); err == nil && info.Mode()&os.ModeSymlink != 0 {
		_ = os.Remove(alias)
	}
	_ = os.Remove(filepath.Join(runtime, derivedVirpipeSock))
	_ = os.Remove(filepath.Join(runtime, "virpipe"))
	_ = os.RemoveAll(stateDir())
	if !stoppedAny {
		fmt.Fprintln(out, "session already stopped")
	}
	return nil
}

func restartWayland(out io.Writer, cfg Config) error {
	if _, err := StopUnit(out, WaylandUnit); err != nil {
		return err
	}
	removePathIfExists(filepath.Join(RuntimeDir(), waylandDisplay(cfg)))
	removeSignature(waylandSignatureFile)
	return ensureWayland(out, cfg)
}

func restartVirpipe(out io.Writer, cfg Config) error {
	if !cfg.Virpipe.Enabled {
		return errors.New("virpipe is disabled in session config")
	}
	if _, err := StopUnit(out, VirpipeUnit); err != nil {
		return err
	}
	removeSignature(virpipeSignatureFile)
	return ensureVirpipe(out, cfg)
}

func restartAgent(out io.Writer, cfg Config) error {
	if !cfg.Agent.Enabled {
		return errors.New("agent is disabled in session config")
	}
	if _, err := StopUnit(out, AgentUnit); err != nil {
		return err
	}
	removeSignature(agentSignatureFile)
	return ensureAgent(out, cfg)
}

func RestartSession(out io.Writer, service string) error {
	cfg, _, err := LoadConfig()
	if err != nil {
		return err
	}
	if service != "" {
		unit, err := ResolveUnit(service)
		if err != nil {
			return err
		}
		switch unit {
		case WaylandUnit:
			if err := restartWayland(out, cfg); err != nil {
				return err
			}
		case VirpipeUnit:
			if err := restartVirpipe(out, cfg); err != nil {
				return err
			}
		case AgentUnit:
			if err := restartAgent(out, cfg); err != nil {
				return err
			}
		default:
			return fmt.Errorf("unknown service %q (use wayland, virpipe or agent)", service)
		}
		fmt.Fprintf(out, "restarted %s\n", unit)
		return nil
	}
	if err := restartWayland(out, cfg); err != nil {
		return err
	}
	if cfg.Virpipe.Enabled {
		if err := restartVirpipe(out, cfg); err != nil {
			return err
		}
	}
	if cfg.Agent.Enabled {
		if err := restartAgent(out, cfg); err != nil {
			return err
		}
	}
	fmt.Fprintln(out, "session restarted")
	return nil
}
