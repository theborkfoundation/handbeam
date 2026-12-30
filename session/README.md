# handbeam-session

`handbeam-session` runs a headless Sway session, an optional shared virpipe
server, and the Handbeam agent on demand as transient systemd user units. It
does not require an install step or persistent unit files.

## Build

From the repository root:

```sh
make session          # host arch -> dist/handbeam-session-<arch>
make session-arm64    # cross-compile for aarch64 -> dist/handbeam-session-arm64
make test-session
```

The utility is a static Go binary. It can be run directly from the repository
or copied anywhere on `PATH`.

## Usage

```sh
handbeam-session up
handbeam-session run -- ./game
handbeam-session run --no-virpipe -- ./game
handbeam-session run --env FOO=bar --dry-run -- ./game
handbeam-session shell
handbeam-session down
handbeam-session env
handbeam-session status
handbeam-session doctor
handbeam-session logs [wayland|virpipe|agent]
handbeam-session logs -f agent
handbeam-session restart [wayland|virpipe|agent]
```

### `up`

`up` is the only command that starts, stops, or restarts session services. It
takes no arguments or service options; `~/.config/handbeam/session.toml` (with
built-in defaults for omitted fields) is the only source of truth.

`up` reconciles the session:

- Starts missing enabled services.
- Restarts active services when their configuration or binary changed.
- Stops transient services that are active but disabled in config.
- Leaves already-correct services alone.
- Waits for sockets and agent health.

It is idempotent. Running `up` again with unchanged config and binaries does
not restart anything.

### `run` and `shell`

`run` and `shell` never start, stop, or restart services. They require `up` to
have been run first and validate that:

- Every enabled service is active.
- Disabled services are not still active.
- Active services match the current config and binary signatures.
- Sockets exist and agent health responds.

If the session is not running or is out of date, they fail with an actionable
message:

```text
error: session is not running (handbeam-session-wayland.service is inactive)
run `handbeam-session up` first
```

```text
error: session is out of date (handbeam-session-agent.service configuration changed)
run `handbeam-session up` first
```

Dry-run output does not require the session to be up:

```sh
handbeam-session run --dry-run -- ./game
handbeam-session env
```

### Other commands

- `down` stops all transient session services and removes signatures and
  runtime files.
- `restart [service]` stops and starts one service, or all enabled services.
- `status` shows service state, sockets, and health.
- `doctor` checks prerequisites and session configuration.
- `logs` shows user journal logs for the transient units.

## Environment

The command environment includes:

```text
XDG_RUNTIME_DIR=/run/user/<uid>
DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/<uid>/bus
WAYLAND_DISPLAY=wayland-kiosk
XDG_SESSION_TYPE=wayland
```

When virpipe is enabled, it also includes:

```text
GALLIUM_DRIVER=virpipe
VTEST_SOCKET_NAME=/run/user/<uid>/virpipe/vtest.sock
```

`--no-virpipe` is a command-only environment opt-out. It omits those two
variables for the launched command but does not change service state; the
configured session still requires `up`. Use `--env KEY=VALUE` to add or
override variables per command.

## Requirements

- A reachable systemd user manager with `systemctl`, `systemd-run` and
  `journalctl`.
- `sway` and a working wlroots headless/GLES2 setup.
- `seatd` (preferred) or a working libseat builtin setup. With
  `libseat_backend = "auto"`, the utility uses `seatd` when
  `/run/seatd.sock` is accessible, otherwise `builtin`.
- `virgl_test_server` when virpipe is enabled.
- `ffmpeg` and `pactl` for agent streaming/audio when the agent is enabled.
- `/dev/uinput` access for virtual input devices.
- For services to remain alive after SSH/logout on a headless host,
  `loginctl enable-linger <user>` is still recommended.

## Configuration

Configuration is optional. Without a file, built-in defaults are used. To
override defaults, create `~/.config/handbeam/session.toml`:

```toml
[session]
wayland_display = "wayland-kiosk"
width = 640
height = 480
renderer = "gles2"
backends = "headless,libinput"
libseat_backend = "auto"
sway_config = ""

[virpipe]
enabled = false

[agent]
enabled = true
binary = "~/handbeam-agent"
listen = "[::]:8480"
psk_file = "~/.config/handbeam/psk"
fps = 20
audio_source = "auto"
audio_device = ""
audio_command = ""
bitrate = ""
audio_bitrate = ""
encoder = ""
```

Notes:

- `session.sway_config` defaults to an empty string, which generates the sway
  config at `$XDG_RUNTIME_DIR/handbeam-session/sway.conf` on `up`. Set it to a
  path to use your own sway config instead.
- `agent.psk_file` is created automatically with a random key and mode `0600`
  the first time `up` starts the agent.
- `agent.binary` may be a path or a command name on `PATH`.
- `virpipe.enabled` is `false` by default. Set it to `true` on hosts where
  `virgl_test_server` is available.
- Service-defining settings are taken only from this file. Use `up` to apply
  changes; `run` and `shell` only validate the running session.

## Transient units and signatures

The user units are named:

- `handbeam-session-wayland.service`
- `handbeam-session-virpipe.service`
- `handbeam-session-agent.service`

They are launched with `systemd-run --user --collect` and are not present after
`down`, logout, or reboot. Signatures for the desired service definitions are
stored under `$XDG_RUNTIME_DIR/handbeam-session/` so `run` can detect stale
services and `up` can reconcile them.

Logs are in the user journal:

```sh
journalctl --user -u handbeam-session-wayland.service \
  -u handbeam-session-virpipe.service \
  -u handbeam-session-agent.service
```

## Legacy units

This utility does not manage or migrate old persistent units. Before switching
a host, stop and disable any old `sway-vnc-kiosk.service`,
`wayland-kiosk.service`, `virpipe.service`, or `handbeam-agent.service` user
units. `handbeam-session doctor` warns if a conflicting persistent unit is
active.
