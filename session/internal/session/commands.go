package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

var ErrDoctorFailed = errors.New("one or more checks failed")

func formatSocket(path string) string {
	info, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Sprintf("%s (missing)", path)
		}
		return fmt.Sprintf("%s (%v)", path, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		target, _ := os.Readlink(path)
		state := "ok"
		if _, err := os.Stat(path); err != nil {
			state = "dangling"
		}
		return fmt.Sprintf("%s -> %s (%s)", path, target, state)
	}
	return fmt.Sprintf("%s (present)", path)
}

func agentHealthURL(listen string) string {
	listen = strings.TrimSpace(listen)
	if listen == "" {
		return ""
	}
	host, port, err := net.SplitHostPort(listen)
	if err != nil || port == "" {
		return ""
	}
	switch host {
	case "", "0.0.0.0", "::", "*":
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port) + "/healthz"
}

type agentHealthResponse struct {
	OK      bool   `json:"ok"`
	Agent   string `json:"agent"`
	Version string `json:"version"`
}

func probeAgentHealth(listen string) (bool, string) {
	url := agentHealthURL(listen)
	if url == "" {
		return false, "cannot derive health URL from listen address"
	}
	client := &http.Client{Timeout: 1500 * time.Millisecond}
	response, err := client.Get(url)
	if err != nil {
		return false, fmt.Sprintf("%s: %v", url, err)
	}
	defer response.Body.Close()
	var payload agentHealthResponse
	if err := json.NewDecoder(response.Body).Decode(&payload); err != nil {
		return false, fmt.Sprintf("%s: invalid JSON: %v", url, err)
	}
	if !payload.OK {
		return false, fmt.Sprintf("%s: unexpected payload", url)
	}
	version := payload.Version
	if version == "" {
		version = "?"
	}
	agent := payload.Agent
	if agent == "" {
		agent = "agent"
	}
	return true, fmt.Sprintf("%s (%s %s)", url, agent, version)
}

func Status(out io.Writer) error {
	cfg, existed, err := LoadConfig()
	if err != nil {
		return err
	}
	configFile, _ := ConfigPath()
	runtime := RuntimeDir()
	source, err := DisplaySource(cfg)
	if err != nil {
		return err
	}
	privilege, err := AgentPrivilege(cfg)
	if err != nil {
		return err
	}
	configLabel := configFile
	if !existed {
		configLabel += " (not present; using defaults)"
	}
	fmt.Fprintf(out, "config: %s\n", configLabel)
	fmt.Fprintf(out, "runtime: %s\n", runtime)

	switch source {
	case "managed-sway":
		libseat, err := ResolveLibseat(cfg)
		if err != nil {
			return err
		}
		socketPath, err := SwayDisplaySocketPath(cfg)
		if err != nil {
			return err
		}
		swayState := ServiceState(SwayUnit)
		fmt.Fprintf(out, "sway: %s %s; %s\n", SwayUnit, swayState, formatSocket(socketPath))
		fmt.Fprintf(out, "libseat: %s\n", libseat)
	case "external-sway":
		socketPath, err := SwayDisplaySocketPath(cfg)
		if err != nil {
			fmt.Fprintf(out, "sway: external (%v)\n", err)
		} else {
			fmt.Fprintf(out, "sway: external; %s\n", formatSocket(socketPath))
		}
	case "kmsdrm":
		device := strings.TrimSpace(cfg.Display.KMSDRM.Device)
		if device == "" {
			device = "/dev/dri/card0"
		}
		fmt.Fprintf(out, "sway: kmsdrm; device %s\n", device)
	}

	if cfg.Virpipe.Enabled {
		virState := ServiceState(VirpipeUnit)
		fmt.Fprintf(out, "virpipe: enabled; %s %s; %s\n", VirpipeUnit, virState, formatSocket(filepath.Join(runtime, derivedVirpipeSock)))
	} else {
		fmt.Fprintln(out, "virpipe: disabled")
	}

	if cfg.Agent.Enabled {
		agentState := agentServiceState(cfg)
		ok, detail := probeAgentHealth(cfg.Agent.Listen)
		health := "health ok " + detail
		if !ok {
			health = "health unavailable (" + detail + ")"
		}
		binary, resolveErr := ResolveAgentBinary(cfg)
		if resolveErr != nil {
			binary = cfg.Agent.Binary
		}
		fmt.Fprintf(out, "agent: enabled; privilege %s; %s %s; %s; %s\n", privilege, AgentUnit, agentState, binary, health)
		audioSource := strings.TrimSpace(cfg.Agent.AudioSource)
		if audioSource == "" {
			audioSource = "auto"
		}
		fmt.Fprintf(out, "audio: %s\n", audioSource)
	} else {
		fmt.Fprintln(out, "agent: disabled")
	}
	return nil
}

func runCommandWithEnv(env []string, timeout time.Duration, name string, args ...string) (string, string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = env
	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		return stdout.String(), stderr.String(), fmt.Errorf("%s timed out", name)
	}
	return stdout.String(), stderr.String(), err
}

func Doctor(out io.Writer) error {
	failed := false
	check := func(ok, warn bool, label, detail string) {
		status := "OK  "
		if !ok {
			if warn {
				status = "WARN"
			} else {
				status = "FAIL"
				failed = true
			}
		}
		if detail != "" {
			fmt.Fprintf(out, "%s %s - %s\n", status, label, detail)
		} else {
			fmt.Fprintf(out, "%s %s\n", status, label)
		}
	}

	configFile, _ := ConfigPath()
	cfg, existed, err := LoadConfig()
	if err != nil {
		check(false, false, "session config", err.Error())
		return ErrDoctorFailed
	}
	if existed {
		check(true, false, "session config", configFile)
	} else {
		check(true, false, "session config", configFile+" (not present; using defaults)")
	}
	privilege, privilegeErr := AgentPrivilege(cfg)
	if privilegeErr == nil {
		check(true, false, "agent privilege", privilege)
	} else {
		check(false, false, "agent privilege", privilegeErr.Error())
	}

	runtime := RuntimeDir()
	bus := UserBusSocketPath()
	if _, err := os.Stat(bus); err == nil {
		check(true, false, "user systemd bus", bus)
	} else {
		check(false, false, "user systemd bus", bus+" missing")
	}
	for _, tool := range []string{"systemctl", "systemd-run"} {
		if path, err := exec.LookPath(tool); err == nil {
			check(true, false, tool, path)
		} else {
			check(false, false, tool, "not on PATH")
		}
	}
	if privilegeErr == nil && privilege == AgentPrivilegeCapSysAdmin {
		if sudoPath, err := exec.LookPath("sudo"); err == nil {
			check(true, false, "sudo", sudoPath)
			_, stderr, err := runCommandWithEnv(os.Environ(), 5*time.Second, sudoPath, "-n", "true")
			if err == nil {
				check(true, false, "passwordless sudo", "available for systemd-run --system and systemctl --system")
			} else {
				detail := strings.TrimSpace(stderr)
				if detail == "" {
					detail = err.Error()
				}
				check(false, false, "passwordless sudo", detail)
			}
		} else {
			check(false, false, "sudo", "not on PATH (required for agent.privilege = cap_sys_admin)")
		}
	}

	source, sourceErr := DisplaySource(cfg)
	if sourceErr != nil {
		check(false, false, "display source", sourceErr.Error())
	} else {
		check(true, false, "display source", source)
	}

	switch source {
	case "managed-sway":
		sway, swayErr := exec.LookPath("sway")
		if swayErr == nil {
			check(true, false, "sway binary", sway)
		} else {
			check(false, false, "sway binary", "not on PATH")
		}
		swayConf := SwayConfigPath()
		info, statErr := os.Stat(runtime)
		if statErr == nil && info.IsDir() {
			check(true, false, "sway config", "runtime-generated "+swayConf)
		} else {
			check(false, false, "sway config", "runtime directory missing: "+runtime)
		}
		libseat, err := ResolveLibseat(cfg)
		if err != nil {
			check(false, false, "libseat backend", err.Error())
		} else if libseat == "seatd" {
			path := "/run/seatd.sock"
			if _, err := os.Stat(path); err == nil && unix.Access(path, unix.W_OK) == nil {
				check(true, false, "libseat seatd socket", path)
			} else {
				check(false, false, "libseat seatd socket", path+" not accessible")
			}
		} else {
			check(true, false, "libseat backend", "builtin")
		}
		socketPath, err := SwayDisplaySocketPath(cfg)
		if err != nil {
			check(false, false, "Sway display", err.Error())
		} else {
			swayActive, _ := IsActive(SwayUnit)
			if swayActive {
				check(true, false, SwayUnit, ServiceState(SwayUnit))
				if _, err := os.Stat(socketPath); err == nil {
					check(true, false, "Sway socket", formatSocket(socketPath))
				} else {
					check(false, false, "Sway socket", formatSocket(socketPath))
				}
			} else {
				check(false, true, SwayUnit, ServiceState(SwayUnit)+" (run: handbeam-session up)")
			}
		}
		renderNodes, _ := filepath.Glob("/dev/dri/renderD*")
		var accessibleNodes []string
		for _, node := range renderNodes {
			if unix.Access(node, unix.W_OK) == nil {
				accessibleNodes = append(accessibleNodes, node)
			}
		}
		if len(accessibleNodes) > 0 {
			check(true, false, "DRM render node", strings.Join(accessibleNodes, ", "))
		} else {
			detail := "no writable /dev/dri/renderD*"
			if len(renderNodes) > 0 {
				detail += " (" + strings.Join(renderNodes, ", ") + ")"
			}
			check(false, true, "DRM render node", detail)
		}
	case "external-sway":
		socketPath, err := SwayDisplaySocketPath(cfg)
		if err != nil {
			check(false, false, "Sway display", err.Error())
		} else if _, err := os.Stat(socketPath); err == nil {
			check(true, false, "Sway display socket", formatSocket(socketPath))
		} else {
			check(false, false, "Sway display socket", formatSocket(socketPath))
		}
		if active, _ := IsActive(SwayUnit); active {
			check(false, true, "managed Sway unit", SwayUnit+" is active but display.source is external-sway")
		}
	case "kmsdrm":
		device := strings.TrimSpace(cfg.Display.KMSDRM.Device)
		if device == "" {
			device = "/dev/dri/card0"
		}
		if err := unix.Access(device, unix.R_OK|unix.W_OK); err == nil {
			check(true, false, "kmsdrm device", device)
		} else {
			check(false, false, "kmsdrm device", "not accessible: "+device)
		}
		if active, _ := IsActive(SwayUnit); active {
			check(false, true, "managed Sway unit", SwayUnit+" is active but display.source is kmsdrm")
		}
	}

	if cfg.Virpipe.Enabled {
		server, serverErr := exec.LookPath("virgl_test_server")
		if serverErr == nil {
			check(true, false, "virgl_test_server", server)
		} else {
			check(false, false, "virgl_test_server", "not on PATH")
		}
		virActive, _ := IsActive(VirpipeUnit)
		if virActive {
			check(true, false, VirpipeUnit, ServiceState(VirpipeUnit))
			virSocket := filepath.Join(runtime, derivedVirpipeSock)
			if _, err := os.Stat(virSocket); err == nil {
				check(true, false, "virpipe socket", formatSocket(virSocket))
			} else {
				check(false, false, "virpipe socket", formatSocket(virSocket))
			}
		} else {
			check(false, true, VirpipeUnit, ServiceState(VirpipeUnit)+" (run: handbeam-session up)")
		}
	} else {
		fmt.Fprintln(out, "SKIP virpipe (disabled)")
	}

	binary, resolveErr := ResolveAgentBinary(cfg)
	if cfg.Agent.Enabled {
		if resolveErr == nil {
			check(true, false, "agent binary", binary)
		} else {
			check(false, false, "agent binary", resolveErr.Error())
		}
		psk, _ := ExpandPath(cfg.Agent.PSKFile)
		if info, err := os.Stat(psk); err == nil && !info.IsDir() {
			check(true, false, "agent PSK file", psk)
		} else {
			check(false, true, "agent PSK file", psk+" (will be generated on first start)")
		}
		if ffmpeg, err := exec.LookPath("ffmpeg"); err == nil {
			check(true, false, "ffmpeg", ffmpeg)
		} else {
			check(false, false, "ffmpeg", "not on PATH")
		}
		if unix.Access("/dev/uinput", unix.R_OK|unix.W_OK) == nil {
			check(true, false, "/dev/uinput access", "/dev/uinput")
		} else {
			check(false, true, "/dev/uinput access", "not writable")
		}
		audioSource := strings.TrimSpace(cfg.Agent.AudioSource)
		if audioSource == "" {
			audioSource = "auto"
		}
		switch audioSource {
		case "auto", "pulse", "pipewire":
			if _, err := exec.LookPath("pactl"); err != nil {
				check(false, true, "audio capture", fmt.Sprintf("source=%s, pactl not found", audioSource))
			} else {
				stdout, _, err := runCommandWithEnv(UserEnv(), 5*time.Second, "pactl", "get-default-sink")
				sink := strings.TrimSpace(stdout)
				ok := err == nil && sink != ""
				detailSink := sink
				if detailSink == "" {
					detailSink = "unavailable"
				}
				check(ok, true, "audio capture", fmt.Sprintf("source=%s, default sink=%s", audioSource, detailSink))
			}
		case "off":
			fmt.Fprintln(out, "OK   audio capture - source=off")
		case "command":
			command := strings.TrimSpace(cfg.Agent.AudioCommand)
			check(command != "", false, "audio command", command)
		default:
			fmt.Fprintf(out, "OK   audio capture - source=%s\n", audioSource)
		}
		agentScope, scopeErr := agentUnitScope(cfg)
		if scopeErr != nil {
			agentScope = unitScopeUser
		}
		agentActive, _ := isActiveInScope(agentScope, AgentUnit)
		agentState := serviceStateInScope(agentScope, AgentUnit)
		if agentActive {
			check(true, false, AgentUnit, agentState+" ("+scopeLabel(agentScope)+" scope)")
			ok, detail := probeAgentHealth(cfg.Agent.Listen)
			check(ok, false, "agent health", detail)
		} else {
			check(false, true, AgentUnit, agentState+" ("+scopeLabel(agentScope)+" scope; run: handbeam-session up)")
		}
	} else {
		if resolveErr == nil {
			check(true, false, "agent binary", binary+" (agent disabled)")
		} else {
			check(false, true, "agent binary", resolveErr.Error()+" (agent disabled)")
		}
		fmt.Fprintln(out, "SKIP agent (disabled)")
	}

	for _, legacy := range []string{"sway-vnc-kiosk.service", "wayland-kiosk.service", "virpipe.service", "handbeam-agent.service"} {
		if active, _ := IsActive(legacy); active {
			check(false, true, "conflicting persistent unit", legacy+" active; stop and disable it")
		}
	}
	if active, _ := isActiveInScope(unitScopeSystem, "handbeam-agent.service"); active {
		check(false, true, "conflicting persistent system unit", "handbeam-agent.service active; stop and disable it")
	}

	if failed {
		return ErrDoctorFailed
	}
	return nil
}

func ResolveUnit(name string) (string, error) {
	if strings.HasSuffix(name, ".service") {
		return name, nil
	}
	switch name {
	case "sway", "kiosk", "sway-kiosk":
		return SwayUnit, nil
	case "virpipe":
		return VirpipeUnit, nil
	case "agent", "handbeam-agent":
		return AgentUnit, nil
	default:
		return "", fmt.Errorf("unknown service %q (use sway, virpipe, agent or a unit name)", name)
	}
}

func journalctlArgs(scope unitScope, units []string, follow bool, lines int) []string {
	args := []string{"--" + string(scope)}
	for _, unit := range units {
		args = append(args, "-u", unit)
	}
	if lines >= 0 {
		args = append(args, "-n", fmt.Sprintf("%d", lines))
	}
	if follow {
		args = append(args, "-f")
	}
	return args
}

func journalCommand(scope unitScope, args []string) (string, []string, []string, error) {
	journalctl, err := exec.LookPath("journalctl")
	if err != nil {
		return "", nil, nil, errors.New("journalctl not found")
	}
	if scope == unitScopeSystem {
		sudo, err := exec.LookPath("sudo")
		if err != nil {
			return "", nil, nil, errors.New("sudo not found (required for system journal logs)")
		}
		return sudo, append([]string{"sudo", "-n", journalctl}, args...), os.Environ(), nil
	}
	return journalctl, append([]string{"journalctl"}, args...), UserEnv(), nil
}

func Logs(service string, follow bool, lines int) error {
	cfg, _, err := LoadConfig()
	if err != nil {
		return err
	}
	units := []string{}
	if service != "" {
		unit, err := ResolveUnit(service)
		if err != nil {
			return err
		}
		units = append(units, unit)
	} else {
		source, err := DisplaySource(cfg)
		if err != nil {
			return err
		}
		if source == "managed-sway" {
			units = append(units, SwayUnit)
		}
		if cfg.Virpipe.Enabled {
			units = append(units, VirpipeUnit)
		}
		if cfg.Agent.Enabled {
			units = append(units, AgentUnit)
		}
	}
	userUnits := []string{}
	systemUnits := []string{}
	for _, unit := range units {
		scope := unitScopeUser
		if unit == AgentUnit {
			agentScope, err := agentUnitScope(cfg)
			if err != nil {
				return err
			}
			scope = agentScope
		}
		if scope == unitScopeSystem {
			systemUnits = append(systemUnits, unit)
		} else {
			userUnits = append(userUnits, unit)
		}
	}
	if len(userUnits) > 0 && len(systemUnits) > 0 && follow {
		return errors.New("cannot follow user and system units together; specify a service")
	}
	type logGroup struct {
		scope unitScope
		units []string
	}
	groups := []logGroup{}
	if len(userUnits) > 0 || len(units) == 0 {
		groups = append(groups, logGroup{scope: unitScopeUser, units: userUnits})
	}
	if len(systemUnits) > 0 {
		groups = append(groups, logGroup{scope: unitScopeSystem, units: systemUnits})
	}
	if len(groups) == 1 {
		group := groups[0]
		args := journalctlArgs(group.scope, group.units, follow, lines)
		path, argv, env, err := journalCommand(group.scope, args)
		if err != nil {
			return err
		}
		if err := unix.Exec(path, argv, env); err != nil {
			return fmt.Errorf("exec journalctl: %w", err)
		}
		return nil
	}
	for _, group := range groups {
		args := journalctlArgs(group.scope, group.units, false, lines)
		path, argv, env, err := journalCommand(group.scope, args)
		if err != nil {
			return err
		}
		cmd := exec.Command(path, argv[1:]...)
		cmd.Env = env
		cmd.Stdin = os.Stdin
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			return err
		}
	}
	return nil
}
