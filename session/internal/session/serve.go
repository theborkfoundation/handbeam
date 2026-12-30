package session

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

func snapshotWaylandSockets(runtime string) map[string]uint64 {
	snapshot := make(map[string]uint64)
	entries, err := os.ReadDir(runtime)
	if err != nil {
		return snapshot
	}
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasPrefix(name, "wayland-") || strings.HasSuffix(name, ".lock") {
			continue
		}
		suffix := strings.TrimPrefix(name, "wayland-")
		if suffix == "" {
			continue
		}
		if _, err := strconv.Atoi(suffix); err != nil {
			continue
		}
		path := filepath.Join(runtime, name)
		var info unix.Stat_t
		if err := unix.Lstat(path, &info); err != nil {
			continue
		}
		if info.Mode&unix.S_IFMT == unix.S_IFSOCK {
			snapshot[name] = info.Ino
		}
	}
	return snapshot
}

func ServeWayland(out io.Writer) error {
	if os.Geteuid() == 0 {
		return errors.New("serve-wayland must run as the session user, not root")
	}
	cfg, _, err := LoadConfig()
	if err != nil {
		return err
	}
	display := strings.TrimSpace(cfg.Session.WaylandDisplay)
	if display == "" {
		display = "wayland-kiosk"
	}
	if strings.ContainsRune(display, '/') || display == "." || display == ".." {
		return fmt.Errorf("invalid [session] wayland_display: %q", display)
	}
	runtime := RuntimeDir()
	sway, err := exec.LookPath("sway")
	if err != nil {
		return errors.New("sway not found")
	}
	swayConf, err := EnsureSwayConfig(cfg)
	if err != nil {
		return err
	}
	alias := filepath.Join(runtime, display)
	if _, err := os.Lstat(alias); err == nil {
		if err := os.Remove(alias); err != nil {
			return fmt.Errorf("remove stale socket alias %s: %w", alias, err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	libseat, err := ResolveLibseat(cfg)
	if err != nil {
		return err
	}
	backends := strings.TrimSpace(cfg.Session.Backends)
	if backends == "" {
		backends = "headless,libinput"
	}
	renderer := strings.TrimSpace(cfg.Session.Renderer)
	if renderer == "" {
		renderer = "gles2"
	}
	env := environMap()
	env["XDG_RUNTIME_DIR"] = runtime
	env["WLR_BACKENDS"] = backends
	env["WLR_RENDERER"] = renderer
	env["WLR_NO_HARDWARE_CURSORS"] = "1"
	env["LIBSEAT_BACKEND"] = libseat

	known := snapshotWaylandSockets(runtime)
	fmt.Fprintf(out, "starting sway on %s (%s renderer, libseat=%s)\n", runtime, renderer, libseat)
	cmd := exec.Command(sway, "-c", swayConf)
	cmd.Env = envSlice(env)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start sway: %w", err)
	}

	waitCh := make(chan error, 1)
	go func() { waitCh <- cmd.Wait() }()
	finished := false
	var socketName string
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGTERM, syscall.SIGINT)
	defer signal.Stop(sigCh)

	terminate := func() {
		if finished {
			return
		}
		_ = cmd.Process.Signal(syscall.SIGTERM)
		select {
		case <-waitCh:
			finished = true
		case <-time.After(5 * time.Second):
			_ = cmd.Process.Kill()
			select {
			case <-waitCh:
			case <-time.After(2 * time.Second):
			}
			finished = true
		}
	}
	defer func() {
		terminate()
		if info, err := os.Lstat(alias); err == nil && info.Mode()&os.ModeSymlink != 0 {
			_ = os.Remove(alias)
		}
		if socketName != "" {
			_ = os.Remove(filepath.Join(runtime, socketName))
			_ = os.Remove(filepath.Join(runtime, socketName+".lock"))
		}
	}()

	deadline := time.Now().Add(15 * time.Second)
	for socketName == "" {
		if time.Now().After(deadline) {
			return errors.New("sway did not create a Wayland socket within 15s")
		}
		select {
		case sig := <-sigCh:
			fmt.Fprintf(out, "received %s, shutting down\n", sig)
			return nil
		case err := <-waitCh:
			finished = true
			if err != nil {
				return fmt.Errorf("sway exited before creating a socket: %w", err)
			}
			return errors.New("sway exited before creating a socket")
		default:
		}
		for name, inode := range snapshotWaylandSockets(runtime) {
			if known[name] != inode {
				socketName = name
				break
			}
		}
		if socketName == "" {
			time.Sleep(100 * time.Millisecond)
		}
	}
	if err := os.Symlink(socketName, alias); err != nil {
		return fmt.Errorf("publish Wayland socket %s: %w", alias, err)
	}
	fmt.Fprintf(out, "Wayland socket %s, published as %s\n", socketName, display)

	select {
	case sig := <-sigCh:
		fmt.Fprintf(out, "received %s, shutting down\n", sig)
		return nil
	case err := <-waitCh:
		finished = true
		if err != nil {
			fmt.Fprintf(out, "sway exited: %v\n", err)
			return fmt.Errorf("sway exited: %w", err)
		}
		fmt.Fprintln(out, "sway exited")
		return errors.New("sway exited")
	}
}
