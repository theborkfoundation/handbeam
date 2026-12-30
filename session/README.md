# handbeam-session

`handbeam-session` manages a headless Sway session, an optional shared virpipe
server, and the Handbeam agent on demand as transient systemd units. Sway and
virpipe use the user manager. The agent normally uses the user manager too,
and can optionally use a transient system unit with `CAP_SYS_ADMIN`. It does
not require an install step or persistent unit files.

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
handbeam-session run --name game -- ./game
handbeam-session run --dir ~/Games/game1 -- ./game
handbeam-session run --background --name server --dir ~/server -- ./server
handbeam-session run --no-virpipe -- ./game
handbeam-session run --env FOO=bar --dry-run -- ./game
handbeam-session shell
handbeam-session shell --name debug --dir ~/Projects/game1
handbeam-session tasks
handbeam-session kill game
handbeam-session kill --all
handbeam-session down
handbeam-session env
handbeam-session status
handbeam-session doctor
handbeam-session logs [sway|virpipe|agent]
handbeam-session logs -f agent
handbeam-session restart [sway|virpipe|agent]
handbeam-session config view
handbeam-session config example
handbeam-session config path
handbeam-session config validate
handbeam-session config init [--force]
```

### `up`

`up` is the only command that starts, stops, or restarts session services. It
takes no arguments or service options; `~/.config/handbeam/session.toml` (with
built-in defaults for omitted fields) is the only source of truth.

`up` reconciles the session:

- Starts missing enabled services.
- Restarts active services when their configuration or binary changed.
- Stops transient services that are active but disabled in config.
- Stops the managed Sway service when `display.source` is not
  `managed-sway`.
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
error: session is not running (handbeam-session-sway.service is inactive)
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

### Tasks

`run` and `shell` execute each invocation as a transient systemd task unit
under `handbeam-session-tasks.slice`:

- Foreground `run` and all `shell` invocations use a transient `.scope`.
- `run --background` uses a transient `.service` and returns immediately;
  output goes to the user journal.
- `--name <name>` assigns a stable task name. Names use
  `[A-Za-z0-9][A-Za-z0-9_-]*`; names starting with `anon-` are reserved.
  A duplicate active name fails before starting:

  ```text
  error: task "game" is already running (handbeam-task-game.scope)
  hint: handbeam-session kill game
  ```

- Without `--name`, an anonymous ID such as `anon-a1b2c3d4` is generated.
- `--dir <path>` sets the task working directory for both `run` and `shell`.
  It defaults to the caller's current directory, supports `~`/environment
  expansion, resolves relative paths against the caller's directory, and
  validates that the result is an accessible directory. Relative command paths
  such as `./game` are resolved from that directory, and `PWD` is set to it.
- Task cgroups keep detached children (`setsid`/double-fork) accounted for and
  killable.

`tasks` lists named and anonymous active tasks with mode, unit, state, PID,
and command.

`kill <name>` gracefully stops one task scope/service using
`systemctl --user stop`, which sends SIGTERM and escalates to SIGKILL according
to systemd's stop timeout. `kill --all` stops all task units. Neither command
starts or stops Sway, virpipe, or the agent.

### Other commands

- `down` prints a warning listing active tasks, stops them first, then stops
  all transient session services and removes signatures and runtime files.
- `restart [service]` stops and starts one service, or all enabled services.
- `status` shows service state, sockets, health, and the agent privilege mode.
- `doctor` checks prerequisites, session configuration, and sudo access when
  capability mode is enabled.
- `logs` shows journal logs for the transient units, using system journal logs
  for a capability-mode agent.

## Environment

For `managed-sway` and `external-sway`, the command environment includes:

```text
XDG_RUNTIME_DIR=/run/user/<uid>
DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/<uid>/bus
WAYLAND_DISPLAY=sway-kiosk
XDG_SESSION_TYPE=wayland
```

For `kmsdrm`, `WAYLAND_DISPLAY` and `XDG_SESSION_TYPE` are not injected and
are removed from the inherited command environment.

When virpipe is enabled, the environment also includes:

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
- For `managed-sway`: `sway`, a working wlroots headless/GLES2 setup, and
  `seatd` or a working libseat builtin setup. With
  `libseat_backend = "auto"`, the utility uses `seatd` when
  `/run/seatd.sock` is accessible, otherwise `builtin`.
- For `external-sway`: an existing Sway/Wayland display socket.
- For `kmsdrm`: an accessible DRM device at `display.kmsdrm.device`.
- `virgl_test_server` when virpipe is enabled.
- `ffmpeg` and `pactl` for agent streaming/audio when the agent is enabled.
- `/dev/uinput` access for virtual input devices.
- For `agent.privilege = "cap_sys_admin"`: `sudo`, passwordless sudo access to
  `systemd-run --system`, `systemctl --system`, and `journalctl`, and a running
  systemd system manager.
- For services to remain alive after SSH/logout on a headless host,
  `loginctl enable-linger <user>` is still recommended.

## Configuration

Configuration is optional. Without a file, built-in defaults are used. The
config helpers are:

- `config view`: print the config path and raw file contents. If the file is
  missing, report that built-in defaults are active.
- `config example`: print the commented example config, which is valid TOML
  and matches the built-in defaults.
- `config path`: print only the config file path.
- `config validate`: parse and validate the effective config without checking
  host services.
- `config init`: create the config from the example if missing. Existing files
  are not overwritten unless `--force` is passed, which first creates a backup.

To override defaults, create `~/.config/handbeam/session.toml`:

```toml
[display]
source = "managed-sway"   # managed-sway | external-sway | kmsdrm
sway_display = "sway-kiosk"

[display.kmsdrm]
device = "/dev/dri/card0"

[display.managed_sway]
width = 640
height = 480
renderer = "gles2"
backends = "headless,libinput"
libseat_backend = "auto"
background = ""

[virpipe]
enabled = false

[agent]
enabled = true
privilege = "user"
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

[tasks]
memory_max = ""
cpu_quota = ""
tasks_max = 0
```

Task limits map to systemd properties:

- `tasks.memory_max` -> `MemoryMax=`
- `tasks.cpu_quota` -> `CPUQuota=`
- `tasks.tasks_max` -> `TasksMax=`

Empty strings or zero mean no limit. Examples: `memory_max = "2G"`,
`cpu_quota = "200%"`, `tasks_max = 256`.

Display sources:

- `managed-sway`: start and manage the Sway compositor. `sway_display` is the
  published runtime socket name. The Sway config is always generated at
  `$XDG_RUNTIME_DIR/handbeam-session/sway.conf` from the
  `[display.managed_sway]` values; supplying a custom Sway config is not
  supported. The agent captures with `--source wlroots --wayland-display
  <sway_display>`. `background` controls the desktop shown when no window is
  open: empty generates a dark gradient at runtime, `#rrggbb` uses a solid
  color, or a path uses that image file.
- `external-sway`: use an existing Wayland socket instead of starting Sway.
  Set `sway_display`, or leave it empty to inherit `WAYLAND_DISPLAY` from the
  environment. The agent captures with `--source wlroots --wayland-display
  <display>`.
- `kmsdrm`: do not start or require a Sway display. The agent captures with
  `--source kmsdrm --kms-device <display.kmsdrm.device>`. `run` does not inject Wayland
  environment variables.

Agent privilege modes:

- `user` (default): launch the agent as a transient unit under the current
  user's systemd manager, as the current user.
- `cap_sys_admin`: launch the agent as a transient unit under the system
  systemd manager, still running with the current user's UID and primary group,
  but with ambient and bounding capabilities limited to `CAP_SYS_ADMIN`. This
  is useful on kernels where direct DRM framebuffer capture requires
  `CAP_SYS_ADMIN` even though the agent otherwise runs as an unprivileged user.
  The launch uses `sudo -n systemd-run --system` and lifecycle operations use
  `sudo -n systemctl --system`. `up` passes the current user's `HOME`,
  `XDG_RUNTIME_DIR`, D-Bus session address, and any set `XDG_CONFIG_HOME`,
  `PULSE_SERVER`, and `PULSE_COOKIE` variables into the unit. Switching between
  privilege modes stops the agent unit in the old scope before starting the
  new one.

Other notes:

- `agent.psk_file` is created automatically with a random key and mode `0600`
  the first time `up` starts the agent.
- `agent.binary` may be a path or a command name on `PATH`.
- `virpipe.enabled` is `false` by default. Set it to `true` on hosts where
  `virgl_test_server` is available.
- Service-defining settings are taken only from this file. Use `up` to apply
  changes; `run` and `shell` only validate the running session.

## Transient units and signatures

The transient units are named:

- `handbeam-session-sway.service` (user manager, only with
  `display.source = managed-sway`)
- `handbeam-session-virpipe.service` (user manager)
- `handbeam-session-agent.service` (user manager by default, or system manager
  with `agent.privilege = "cap_sys_admin"`)

They are launched with `systemd-run --user --collect` for user units and
`sudo -n systemd-run --system --collect` for a capability-mode agent, and are
not present after `down`, logout, or reboot. Signatures for the desired service
definitions are stored under `$XDG_RUNTIME_DIR/handbeam-session/` so `run` can
detect stale services and `up` can reconcile them. The signature includes the
agent privilege mode.

Logs for user units are in the user journal; capability-mode agent logs are in
the system journal. `handbeam-session logs agent` selects the correct journal
and escalates with `sudo -n` for the system unit:

```sh
journalctl --user -u handbeam-session-sway.service \
  -u handbeam-session-virpipe.service
sudo journalctl -u handbeam-session-agent.service
```

## Legacy units

This utility does not manage or migrate old persistent units. Before switching
a host, stop and disable any old `sway-vnc-kiosk.service`,
`wayland-kiosk.service`, `virpipe.service`, or `handbeam-agent.service` user
units, and any old persistent system `handbeam-agent.service` unit.
`handbeam-session doctor` warns if a conflicting persistent unit is active.
