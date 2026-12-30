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
	cfg, _, err := LoadConfig(true)
	if err != nil {
		return err
	}
	configFile, _ := ConfigPath()
	runtime := RuntimeDir()
	display := strings.TrimSpace(cfg.Session.WaylandDisplay)
	if display == "" {
		display = "wayland-kiosk"
	}
	libseat, err := ResolveLibseat(cfg)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "config: %s\n", configFile)
	fmt.Fprintf(out, "runtime: %s\n", runtime)
	fmt.Fprintf(out, "libseat: %s\n", libseat)

	waylandState := ServiceState(WaylandUnit)
	fmt.Fprintf(out, "wayland: %s %s; %s\n", WaylandUnit, waylandState, formatSocket(filepath.Join(runtime, display)))

	if cfg.Virpipe.Enabled {
		virState := ServiceState(VirpipeUnit)
		fmt.Fprintf(out, "virpipe: enabled; %s %s; %s\n", VirpipeUnit, virState, formatSocket(filepath.Join(runtime, derivedVirpipeSock)))
	} else {
		fmt.Fprintln(out, "virpipe: disabled")
	}

	if cfg.Agent.Enabled {
		agentState := ServiceState(AgentUnit)
		ok, detail := probeAgentHealth(cfg.Agent.Listen)
		health := "health ok " + detail
		if !ok {
			health = "health unavailable (" + detail + ")"
		}
		binary, _ := ExpandPath(cfg.Agent.Binary)
		fmt.Fprintf(out, "agent: enabled; %s %s; %s; %s\n", AgentUnit, agentState, binary, health)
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
	if _, err := os.Stat(configFile); err != nil {
		check(false, false, "session config", fmt.Sprintf("%s - run %s install", configFile, ScriptName))
		return ErrDoctorFailed
	}
	check(true, false, "session config", configFile)
	cfg, _, err := LoadConfig(true)
	if err != nil {
		check(false, false, "session config parse", err.Error())
		return ErrDoctorFailed
	}

	runtime := RuntimeDir()
	bus := filepath.Join(runtime, "bus")
	if _, err := os.Stat(bus); err == nil {
		check(true, false, "user systemd bus", bus)
	} else {
		check(false, false, "user systemd bus", bus+" missing")
	}

	sway, swayErr := exec.LookPath("sway")
	if swayErr == nil {
		check(true, false, "sway binary", sway)
	} else {
		check(false, false, "sway binary", "not on PATH")
	}
	swayConf, _ := ExpandPath(cfg.Session.SwayConfig)
	if _, err := os.Stat(swayConf); err == nil {
		check(true, false, "sway config", swayConf)
	} else {
		check(false, false, "sway config", swayConf+" missing")
	}

	display := strings.TrimSpace(cfg.Session.WaylandDisplay)
	if display == "" {
		display = "wayland-kiosk"
	}
	waylandSocket := filepath.Join(runtime, display)
	waylandState := ServiceState(WaylandUnit)
	check(waylandState == "active", false, WaylandUnit, waylandState)
	if _, err := os.Stat(waylandSocket); err == nil {
		check(true, false, "Wayland socket", formatSocket(waylandSocket))
	} else {
		check(false, false, "Wayland socket", formatSocket(waylandSocket))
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

	if cfg.Virpipe.Enabled {
		server, serverErr := exec.LookPath("virgl_test_server")
		if serverErr == nil {
			check(true, false, "virgl_test_server", server)
		} else {
			check(false, false, "virgl_test_server", "not on PATH")
		}
		virState := ServiceState(VirpipeUnit)
		check(virState == "active", false, VirpipeUnit, virState)
		virSocket := filepath.Join(runtime, derivedVirpipeSock)
		if _, err := os.Stat(virSocket); err == nil {
			check(true, false, "virpipe socket", formatSocket(virSocket))
		} else {
			check(false, false, "virpipe socket", formatSocket(virSocket))
		}
	} else {
		fmt.Fprintln(out, "SKIP virpipe (disabled)")
	}

	if cfg.Agent.Enabled {
		binary, _ := ExpandPath(cfg.Agent.Binary)
		if info, err := os.Stat(binary); err == nil && info.Mode().IsRegular() && info.Mode()&0o111 != 0 {
			check(true, false, "agent binary", binary)
		} else {
			check(false, false, "agent binary", binary)
		}
		psk, _ := ExpandPath(cfg.Agent.PSKFile)
		if info, err := os.Stat(psk); err == nil && !info.IsDir() {
			check(true, false, "agent PSK file", psk)
		} else {
			check(false, false, "agent PSK file", psk)
		}
		agentState := ServiceState(AgentUnit)
		check(agentState == "active", false, AgentUnit, agentState)
		ok, detail := probeAgentHealth(cfg.Agent.Listen)
		check(ok, false, "agent health", detail)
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
	} else {
		fmt.Fprintln(out, "SKIP agent (disabled)")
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
	case "wayland", "kiosk", "wayland-kiosk":
		return WaylandUnit, nil
	case "virpipe":
		return VirpipeUnit, nil
	case "agent", "handbeam-agent":
		return AgentUnit, nil
	default:
		return "", fmt.Errorf("unknown service %q (use wayland, virpipe, agent or a unit name)", name)
	}
}

func Logs(service string, follow bool, lines int) error {
	cfg, _, err := LoadConfig(true)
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
		units = append(units, WaylandUnit)
		if cfg.Virpipe.Enabled {
			units = append(units, VirpipeUnit)
		}
		if cfg.Agent.Enabled {
			units = append(units, AgentUnit)
		}
	}
	args := []string{"--user"}
	for _, unit := range units {
		args = append(args, "-u", unit)
	}
	if lines >= 0 {
		args = append(args, "-n", fmt.Sprintf("%d", lines))
	}
	if follow {
		args = append(args, "-f")
	}
	journalctl, err := exec.LookPath("journalctl")
	if err != nil {
		return errors.New("journalctl not found")
	}
	if err := unix.Exec(journalctl, append([]string{"journalctl"}, args...), UserEnv()); err != nil {
		return fmt.Errorf("exec journalctl: %w", err)
	}
	return nil
}

func Restart(out io.Writer, service string) error {
	cfg, _, err := LoadConfig(true)
	if err != nil {
		return err
	}
	runtime := RuntimeDir()
	display := strings.TrimSpace(cfg.Session.WaylandDisplay)
	if display == "" {
		display = "wayland-kiosk"
	}
	restartUnit := func(unit, socketPath string, timeout time.Duration) error {
		if !UnitExists(unit) {
			return fmt.Errorf("%s is not installed; run: %s install", unit, ScriptName)
		}
		if err := SystemctlDo(out, "restart", unit); err != nil {
			return err
		}
		if socketPath != "" {
			if err := WaitForPath(socketPath, timeout, "socket"); err != nil {
				return err
			}
		}
		fmt.Fprintf(out, "restarted %s\n", unit)
		return nil
	}
	if service != "" {
		unit, err := ResolveUnit(service)
		if err != nil {
			return err
		}
		switch unit {
		case WaylandUnit:
			return restartUnit(unit, filepath.Join(runtime, display), 15*time.Second)
		case VirpipeUnit:
			return restartUnit(unit, filepath.Join(runtime, derivedVirpipeSock), 8*time.Second)
		default:
			return restartUnit(unit, "", 0)
		}
	}
	if err := restartUnit(WaylandUnit, filepath.Join(runtime, display), 15*time.Second); err != nil {
		return err
	}
	if cfg.Virpipe.Enabled {
		if err := restartUnit(VirpipeUnit, filepath.Join(runtime, derivedVirpipeSock), 8*time.Second); err != nil {
			return err
		}
	}
	if cfg.Agent.Enabled {
		if err := restartUnit(AgentUnit, "", 0); err != nil {
			return err
		}
	}
	return nil
}
