package session

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"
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

func removePathIfExists(path string) {
	if path == "" {
		return
	}
	if _, err := os.Lstat(path); err == nil {
		_ = os.Remove(path)
	}
}

func ensureSway(out io.Writer, cfg Config) error {
	if _, err := EnsureSwayConfig(cfg); err != nil {
		return err
	}
	signature, command, err := swaySpec(cfg)
	if err != nil {
		return err
	}
	socketPath, err := SwayDisplaySocketPath(cfg)
	if err != nil {
		return err
	}

	active, err := IsActive(SwayUnit)
	if err != nil {
		return err
	}
	restart := false
	if active {
		if readSignature(swaySignatureFile) != signature {
			fmt.Fprintf(out, "restarting %s (configuration changed)\n", SwayUnit)
			restart = true
		} else if !pathReady(socketPath, 2*time.Second) {
			fmt.Fprintf(out, "restarting %s (socket missing)\n", SwayUnit)
			restart = true
		}
	}
	if restart {
		if _, err := StopUnit(out, SwayUnit); err != nil {
			return err
		}
		removePathIfExists(socketPath)
		removeSignature(swaySignatureFile)
	}
	if !active || restart {
		removePathIfExists(socketPath)
		fmt.Fprintf(out, "starting %s\n", SwayUnit)
		if err := StartTransientUnit(SwayUnit, "Handbeam Sway compositor", "always", command); err != nil {
			return err
		}
		if err := WaitForPath(socketPath, 15*time.Second, "Sway socket"); err != nil {
			return err
		}
		if err := writeSignature(swaySignatureFile, signature); err != nil {
			return err
		}
	}
	return nil
}

func ensureDisplay(out io.Writer, cfg Config) error {
	source, err := DisplaySource(cfg)
	if err != nil {
		return err
	}
	switch source {
	case "managed-sway":
		return ensureSway(out, cfg)
	case "external-sway":
		socketPath, err := SwayDisplaySocketPath(cfg)
		if err != nil {
			return err
		}
		if _, err := os.Stat(socketPath); err != nil {
			return fmt.Errorf("external Sway display socket not found: %s", socketPath)
		}
		return nil
	case "kmsdrm":
		device := strings.TrimSpace(cfg.Display.KMSDRM.Device)
		if device == "" {
			device = "/dev/dri/card0"
		}
		if err := unix.Access(device, unix.R_OK|unix.W_OK); err != nil {
			return fmt.Errorf("kmsdrm device is not accessible: %s", device)
		}
		return nil
	default:
		return fmt.Errorf("unsupported display source %q", source)
	}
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

func agentUnitScope(cfg Config) (unitScope, error) {
	privilege, err := AgentPrivilege(cfg)
	if err != nil {
		return "", err
	}
	if privilege == AgentPrivilegeCapSysAdmin {
		return unitScopeSystem, nil
	}
	return unitScopeUser, nil
}

func agentServiceState(cfg Config) string {
	scope, err := agentUnitScope(cfg)
	if err != nil {
		return "unknown"
	}
	return serviceStateInScope(scope, AgentUnit)
}

func currentUserIdentity() (string, string, error) {
	current, err := user.Current()
	if err != nil {
		return "", "", fmt.Errorf("resolve current user: %w", err)
	}
	if strings.TrimSpace(current.Username) == "" {
		return "", "", errors.New("current user name is empty")
	}
	group, err := user.LookupGroupId(current.Gid)
	if err != nil {
		return "", "", fmt.Errorf("resolve primary group %s: %w", current.Gid, err)
	}
	if strings.TrimSpace(group.Name) == "" {
		return "", "", errors.New("current group name is empty")
	}
	return current.Username, group.Name, nil
}

func capabilityAgentEnvironment() (map[string]string, error) {
	home, err := HomeDir()
	if err != nil {
		return nil, err
	}
	env := map[string]string{
		"HOME":                     home,
		"XDG_RUNTIME_DIR":          RuntimeDir(),
		"DBUS_SESSION_BUS_ADDRESS": UserBusAddress(),
	}
	if configHome := os.Getenv("XDG_CONFIG_HOME"); configHome != "" {
		env["XDG_CONFIG_HOME"] = configHome
	}
	for _, key := range []string{"PULSE_SERVER", "PULSE_COOKIE"} {
		if value := os.Getenv(key); value != "" {
			env[key] = value
		}
	}
	return env, nil
}

func startCapabilityAgentUnit(command []string) error {
	username, group, err := currentUserIdentity()
	if err != nil {
		return err
	}
	env, err := capabilityAgentEnvironment()
	if err != nil {
		return fmt.Errorf("build capability agent environment: %w", err)
	}
	return StartSystemTransientUnit(SystemTransientUnitOptions{
		Unit:                 AgentUnit,
		Description:          "Handbeam remote screen, audio and input agent",
		Restart:              "on-failure",
		Command:              command,
		User:                 username,
		Group:                group,
		AmbientCapabilities:  []string{"CAP_SYS_ADMIN"},
		BoundingCapabilities: []string{"CAP_SYS_ADMIN"},
		Environment:          env,
	})
}

func stopOppositeAgentScope(out io.Writer, scope unitScope) error {
	other := oppositeScope(scope)
	stopped, err := stopUnitInScope(out, other, AgentUnit)
	if err != nil {
		return err
	}
	if stopped {
		fmt.Fprintf(out, "stopped %s (%s scope; agent privilege changed)\n", AgentUnit, scopeLabel(other))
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
	scope, err := agentUnitScope(cfg)
	if err != nil {
		return err
	}
	if err := stopOppositeAgentScope(out, scope); err != nil {
		return err
	}
	active, err := isActiveInScope(scope, AgentUnit)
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
		if _, err := stopUnitInScope(out, scope, AgentUnit); err != nil {
			return err
		}
		removeSignature(agentSignatureFile)
	}
	if !active || restart {
		fmt.Fprintf(out, "starting %s\n", AgentUnit)
		if scope == unitScopeSystem {
			if err := startCapabilityAgentUnit(command); err != nil {
				return err
			}
		} else if err := StartTransientUnit(AgentUnit, "Handbeam remote screen, audio and input agent", "on-failure", command); err != nil {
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
	source, err := DisplaySource(cfg)
	if err != nil {
		return err
	}
	if source != "managed-sway" {
		stopped, err := StopUnit(out, SwayUnit)
		if err != nil {
			return err
		}
		if stopped {
			fmt.Fprintf(out, "stopped %s (display.source is %s)\n", SwayUnit, source)
		}
		removeSignature(swaySignatureFile)
		if socketPath, pathErr := SwayDisplaySocketPath(cfg); pathErr == nil && socketPath != "" {
			if info, lstatErr := os.Lstat(socketPath); lstatErr == nil && info.Mode()&os.ModeSymlink != 0 {
				_ = os.Remove(socketPath)
			}
		}
	}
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
		stoppedAny := false
		for _, scope := range []unitScope{unitScopeUser, unitScopeSystem} {
			stopped, err := stopUnitInScope(out, scope, AgentUnit)
			if err != nil {
				return err
			}
			if stopped {
				stoppedAny = true
			}
		}
		if stoppedAny {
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
	if err := ensureDisplay(out, cfg); err != nil {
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
	source, err := DisplaySource(cfg)
	if err != nil {
		return err
	}
	agentScope, err := agentUnitScope(cfg)
	if err != nil {
		return err
	}
	privilege, err := AgentPrivilege(cfg)
	if err != nil {
		return err
	}
	inactive := []string{}
	swayActive, err := IsActive(SwayUnit)
	if err != nil {
		return err
	}
	if source == "managed-sway" && !swayActive {
		inactive = append(inactive, SwayUnit+" is inactive")
	}
	virpipeActive, err := IsActive(VirpipeUnit)
	if err != nil {
		return err
	}
	if cfg.Virpipe.Enabled && !virpipeActive {
		inactive = append(inactive, VirpipeUnit+" is inactive")
	}
	agentActive, err := isActiveInScope(agentScope, AgentUnit)
	if err != nil {
		return err
	}
	agentOtherScope := oppositeScope(agentScope)
	agentOtherActive, err := isActiveInScope(agentOtherScope, AgentUnit)
	if err != nil {
		return err
	}
	if cfg.Agent.Enabled && !agentActive {
		inactive = append(inactive, fmt.Sprintf("%s (%s scope) is inactive", AgentUnit, scopeLabel(agentScope)))
	}
	if len(inactive) > 0 {
		return sessionNotReadyError(fmt.Sprintf("session is not running (%s)", strings.Join(inactive, ", ")))
	}

	stale := []string{}
	if source != "managed-sway" && swayActive {
		stale = append(stale, SwayUnit+" is active but display.source is "+source)
	}
	if !cfg.Virpipe.Enabled && virpipeActive {
		stale = append(stale, VirpipeUnit+" is active but virpipe is disabled")
	}
	if !cfg.Agent.Enabled && agentActive {
		stale = append(stale, AgentUnit+" is active but agent is disabled")
	}
	if agentOtherActive {
		if cfg.Agent.Enabled {
			stale = append(stale, fmt.Sprintf("%s is active as a %s unit but agent.privilege is %s", AgentUnit, scopeLabel(agentOtherScope), privilege))
		} else {
			stale = append(stale, fmt.Sprintf("%s is active as a %s unit but agent is disabled", AgentUnit, scopeLabel(agentOtherScope)))
		}
	}
	if source == "managed-sway" {
		swaySig, _, err := swaySpec(cfg)
		if err != nil {
			return sessionNotReadyError(fmt.Sprintf("cannot validate session configuration: %v", err))
		}
		if readSignature(swaySignatureFile) != swaySig {
			stale = append(stale, SwayUnit+" configuration changed")
		}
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
	switch source {
	case "managed-sway", "external-sway":
		socketPath, err := SwayDisplaySocketPath(cfg)
		if err != nil {
			return sessionNotReadyError(fmt.Sprintf("cannot resolve Sway display: %v", err))
		}
		if _, err := os.Stat(socketPath); err != nil {
			return sessionNotReadyError(fmt.Sprintf("session is not ready (Sway display socket missing: %s)", socketPath))
		}
	case "kmsdrm":
		device := strings.TrimSpace(cfg.Display.KMSDRM.Device)
		if device == "" {
			device = "/dev/dri/card0"
		}
		if err := unix.Access(device, unix.R_OK|unix.W_OK); err != nil {
			return sessionNotReadyError(fmt.Sprintf("session is not ready (kmsdrm device not accessible: %s)", device))
		}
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
	tasks, err := activeTaskInfos()
	if err != nil {
		return err
	}
	if len(tasks) > 0 {
		fmt.Fprintf(out, "warning: stopping %d active task(s):\n", len(tasks))
		for _, task := range tasks {
			fmt.Fprintf(out, "  %s (%s)\n", task.Name, task.Unit)
		}
		if err := stopTaskInfos(out, tasks); err != nil {
			return err
		}
	}
	stoppedAny, agentStopped := false, false
	for _, scope := range []unitScope{unitScopeUser, unitScopeSystem} {
		stopped, err := stopUnitInScope(out, scope, AgentUnit)
		if err != nil {
			return err
		}
		if stopped {
			agentStopped = true
		}
	}
	if agentStopped {
		fmt.Fprintf(out, "stopped %s\n", AgentUnit)
		stoppedAny = true
	} else {
		fmt.Fprintf(out, "not running %s\n", AgentUnit)
	}
	for _, unit := range []string{VirpipeUnit, SwayUnit} {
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
	removeSignature(swaySignatureFile)
	removeSignature(virpipeSignatureFile)
	removeSignature(agentSignatureFile)
	runtime := RuntimeDir()
	if socketPath, pathErr := SwayDisplaySocketPath(cfg); pathErr == nil && socketPath != "" {
		if info, lstatErr := os.Lstat(socketPath); lstatErr == nil && info.Mode()&os.ModeSymlink != 0 {
			_ = os.Remove(socketPath)
		}
	}
	_ = os.Remove(filepath.Join(runtime, derivedVirpipeSock))
	_ = os.Remove(filepath.Join(runtime, "virpipe"))
	_ = os.RemoveAll(stateDir())
	_, _, _ = Systemctl("stop", TaskSlice)
	if !stoppedAny {
		fmt.Fprintln(out, "session already stopped")
	}
	return nil
}

func restartSway(out io.Writer, cfg Config) error {
	source, err := DisplaySource(cfg)
	if err != nil {
		return err
	}
	if source != "managed-sway" {
		return fmt.Errorf("display.source is %s; the Sway service is not used", source)
	}
	if _, err := StopUnit(out, SwayUnit); err != nil {
		return err
	}
	if socketPath, pathErr := SwayDisplaySocketPath(cfg); pathErr == nil {
		removePathIfExists(socketPath)
	}
	removeSignature(swaySignatureFile)
	return ensureSway(out, cfg)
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
	scope, err := agentUnitScope(cfg)
	if err != nil {
		return err
	}
	if _, err := stopUnitInScope(out, scope, AgentUnit); err != nil {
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
		case SwayUnit:
			if err := restartSway(out, cfg); err != nil {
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
			return fmt.Errorf("unknown service %q (use sway, virpipe or agent)", service)
		}
		fmt.Fprintf(out, "restarted %s\n", unit)
		return nil
	}
	source, err := DisplaySource(cfg)
	if err != nil {
		return err
	}
	if source == "managed-sway" {
		if err := restartSway(out, cfg); err != nil {
			return err
		}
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
