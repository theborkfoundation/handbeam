# Handbeam

A self-hosted remote screen, audio and control tool for Linux handhelds and
desktops. A single static Go agent runs on the device, captures the screen and
audio with ffmpeg, serves a WebSocket endpoint, and exposes virtual input
devices. The viewer is an installable web app (PWA) built with Vite, React and
Tailwind CSS that can be served from GitHub Pages and driven from an iPhone.

```
iPhone Safari PWA / desktop browser
   │  wss:// through your reverse proxy (PSK auth, JSON control, fMP4 media)
   ▼
handbeam-agent (single Go binary, plain HTTP/WS on 127.0.0.1:8480)
   ├── video: wlroots screencopy (native Wayland client) ──┐
   │          kmsdrm (direct DRM planes) ──────────────────┼─► H.264 (ffmpeg) ─┐
   │          test pattern (lavfi) ─────────────────────────┘                    ├─► fragmented MP4 over WebSocket
   ├── audio: auto / pulse / pipewire / alsa / command / off ─► AAC-LC (ffmpeg) ┘
   ├── /dev/uinput: Xbox 360-compatible gamepad
   └── /dev/uinput: absolute single-touch touchscreen
```

## Components

- `agent/` — Go module producing one static `handbeam-agent` executable.
- `session/` — Go `handbeam-session` helper for headless Sway sessions,
  optional shared virpipe, and the agent service.
- `web/` — Vite + React + TypeScript + Tailwind PWA viewer.
- `.github/workflows/pages.yml` — builds `web/` and deploys it to GitHub Pages.

## Agent

### Requirements

- Linux with `ffmpeg` in `PATH` (needs `libx264`, `aac`, and the input formats
  for the chosen video/audio sources).
- `WAYLAND_DISPLAY` / `XDG_RUNTIME_DIR` access for the `wlroots` source (or
  pass `--wayland-display`), or access to the DRM device for `kmsdrm`.
- `/dev/uinput` access (usually root or a udev rule) for the virtual gamepad
  and touchscreen. Streaming still works if the virtual devices cannot be
  created; the input capabilities are reported in the `ready` message.

### Build

```sh
# from the repository root
make agent          # host arch -> dist/handbeam-agent-<arch>
make agent-arm64    # cross-compile for aarch64 -> dist/handbeam-agent-arm64

# equivalent manual builds
cd agent
CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags "-s -w" \
  -o ../dist/handbeam-agent-"$(go env GOARCH)" ./cmd/handbeam-agent

# cross-compile for an aarch64 Linux handheld
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 \
  go build -trimpath -ldflags "-s -w" -o ../dist/handbeam-agent-arm64 ./cmd/handbeam-agent
```

### Run

```sh
./dist/handbeam-agent-$(go env GOARCH) --listen 127.0.0.1:8480 --psk change-me \
  --source wlroots --wayland-display wayland-0
```

For example, on a headless Linux host, build the agent and session helper,
place the agent binary, and run through the lazy session helper:

```sh
make agent session
install -m 755 dist/handbeam-agent-$(go env GOARCH) ~/handbeam-agent
./dist/handbeam-session-$(go env GOARCH) up
./dist/handbeam-session-$(go env GOARCH) run -- ./game
```

`handbeam-session up` reconciles transient Wayland, optional virpipe, and
agent user services from `~/.config/handbeam/session.toml`; no install step or
persistent units are required. `run` requires the session to be up first.
Enable virpipe in the config file on hosts that have it. See
`session/README.md` for configuration, commands, and service details.

Run as root (or with a suitable udev rule) when you want the virtual gamepad
and touchscreen to be created.

### Flags

| Flag | Default | Meaning |
|---|---|---|
| `--listen` | `127.0.0.1:8480` | HTTP/WebSocket listen address; put a TLS reverse proxy in front |
| `--psk` / `--psk-file` | required | pre-shared key clients must send in the first WebSocket message |
| `--source` | `wlroots` | `wlroots`, `kmsdrm` or `test` |
| `--wayland-display` | `$WAYLAND_DISPLAY` or `wayland-0` | Wayland socket name/path for `wlroots` |
| `--wayland-output` | first output | wlroots output name |
| `--kms-device` | `/dev/dri/card0` | DRM device for `kmsdrm` (direct plane read) |
| `--fps` | `20` | capture frame rate, 1–30 |
| `--width` / `--height` | native | optional output scaling |
| `--bitrate` | `1500k` | video bitrate |
| `--encoder` | `libx264` | ffmpeg video encoder |
| `--audio-source` | `auto` | `auto`, `off`, `pipewire`, `pulse`, `alsa`, `command` |
| `--audio-device` | source default | monitor/source/device name for pulse/pipewire/alsa |
| `--audio-command` | — | PCM capture command for `command` (s16le, 48 kHz, stereo on stdout) |
| `--audio-bitrate` | `96k` | AAC bitrate |

### Video sources

- **`wlroots`** — a native Go Wayland client using `wl_shm` and
  `wlr-screencopy-unstable-v1`. It captures the composited output of sway or
  another wlroots compositor without external screenshot helpers, supports
  selecting an output, and converts frames to rawvideo for ffmpeg. Frames are
  paced in the agent at `--fps`.
- **`kmsdrm`** — reads the active DRM plane and framebuffer directly in Go
  (`GETPLANE`/`GETFB`/`PRIME_HANDLE_TO_FD`), copies BGRA frames to rawvideo for
  ffmpeg, and feeds H.264.
- **`test`** — ffmpeg `testsrc2` pattern for development without a compositor.

Raw capture sources timestamp frames with ffmpeg's wall clock and pass them
through as variable frame rate instead of assuming the requested FPS was
achieved. If capture runs slower than requested, the media timeline and audio
stay wall-synchronized instead of drifting into multi-second stalls.

### Audio sources

- **`auto`** — uses the Pulse/PipeWire default sink monitor when `pactl` is
  available, otherwise turns audio off.
- **`pulse`** — ffmpeg `-f pulse`; `--audio-device` selects a source/monitor,
  otherwise `<default-sink>.monitor` from `pactl` (or `default`).
- **`pipewire`** — uses `pw-record` when installed (with optional
  `--audio-device` target), else PipeWire's Pulse compatibility input.
- **`alsa`** — ffmpeg `-f alsa -i <device>` (default `default`).
- **`command`** — runs `--audio-command` and pipes its stdout (raw `s16le`,
  48 kHz, stereo) into ffmpeg; use any capture tool or source.
- **`off`** — video only.

### Virtual input devices

- **Handbeam Gamepad** — Xbox 360-compatible uinput device (`045e:028e`):
  11 buttons, two sticks, D-pad hat axes, and triggers as `ABS_Z`/`ABS_RZ`.
- **Handbeam Touchscreen** — absolute single-touch device with
  `INPUT_PROP_DIRECT` and `BTN_TOUCH`; viewer coordinates are normalized 0..1
  and mapped to `ABS_X`/`ABS_Y` 0..32767.

## Web viewer

### Development and build

```sh
cd web
bun install
bun run dev      # http://localhost:5173
bun run build    # dist/
```

### Features

- **Multiple servers** stored in localStorage (name, base URL, PSK,
  per-server last-used timestamp shown in the list) with add/edit/delete.
  Enter the base address without `/ws`; `http(s)://` URLs are normalized to
  `ws(s)://`. The list shows agent health via `/healthz`, and saving a server
  verifies that endpoint is reachable.
- **Live stream** via native WebSocket. WebCodecs (`VideoDecoder` and
  `AudioDecoder`) demuxes fragmented MP4 (H.264 Constrained Baseline +
  AAC-LC), renders video frames directly to a canvas, and plays audio through
  Web Audio. WebCodecs is required; it needs a secure context (HTTPS or
  localhost), and full WebCodecs audio requires Safari 26+ on iOS/macOS.
- **Stream stats overlay**: toggle in the header. Shows network bitrate and
  fragment rate, incoming/drawn FPS, decode latency and queue, skipped frames,
  frame age, stream clock speed, audio lead/clock/drops, and session time.
- **Touch forwarding** on the video surface with a visible touch indicator
  (toggle in the header). Single-touch absolute coordinates are sent as
  normalized values.
- **On-screen gamepad**: D-pad, both analog sticks, A/B/X/Y, L1/L2/R1/R2,
  Select/Start/Fn (toggle in the header), plus desktop keyboard mapping:
  - D-pad: arrows or WASD
  - A/B/X/Y: `Z`/`X`/`C`/`V` (or `J`/`K`/`L`/`I`), Space = A
  - L1/R1/L2/R2: `Q`/`E`/`U`/`O`
  - Start/Select/Fn: Enter/Backspace/`M`
- **iPhone PWA**: standalone manifest, Apple touch icon, safe-area insets,
  no-zoom/no-bounce touch handling, `playsinline` video, tap-to-enable sound,
  responsive portrait and landscape layout.
- Automatic reconnect with backoff when the connection drops; errors show a
  Retry button.

### HTTPS and reverse proxy

Agents speak plain HTTP/WebSocket (`ws://`) and are expected to sit behind a
TLS-terminating reverse proxy so the GitHub Pages PWA can connect with
`wss://` and probe `/healthz` over `https://`. Example nginx locations:

```nginx
location /ws {
    proxy_pass http://127.0.0.1:8480/ws;
    proxy_http_version 1.1;
    proxy_set_header Upgrade $http_upgrade;
    proxy_set_header Connection "upgrade";
    proxy_read_timeout 3600s;
    proxy_buffering off;
}

location /healthz {
    proxy_pass http://127.0.0.1:8480/healthz;
}
```

Use `wss://your-host` as the server address in the viewer (without `/ws`) and
the same PSK as `--psk` on the agent.

### GitHub Pages

The workflow in `.github/workflows/pages.yml` runs
`bun install --frozen-lockfile && bun run build` in `web/` and publishes
`web/dist` with GitHub Pages. In the repository settings,
set **Pages → Build and deployment → Source** to **GitHub Actions**. The Vite
`base` is `./`, so project-page URLs work without configuration.

## WebSocket protocol

Connect to `/ws`, then send text (JSON) and receive text JSON plus binary MP4
chunks:

1. Server sends `{"type":"hello","protocol":1,"agent":"handbeam",...}`.
2. Client sends `{"type":"auth","psk":"..."}` within 10 seconds. Invalid keys
   receive an `error` message and close code `1008`.
3. Server replies `{"type":"ready",...,"input":{"gamepad":true,"touch":true}}`.
4. Client sends `{"type":"start"}`. Server streams:
   - text `{"type":"metadata","container":"mp4","mime":"video/mp4; codecs=\"avc1.42c01f, mp4a.40.2\"","video":{...},"audio":{...}}`
   - binary WebSocket messages: first `ftyp`+`moov` init segment, then
     `moof`+`mdat` fragments (about one frame, 50 ms at the default 20 fps;
     keyframes every 10 frames, about 500 ms).
5. Input messages (any time after auth):
   - `{"type":"button","name":"BTN_SOUTH","down":true}`
   - `{"type":"axis","name":"ABS_X","value":-32767}`
   - `{"type":"touch","action":"down"|"move"|"up","x":0.0..1.0,"y":0.0..1.0}`
   - `{"type":"release"}` releases all keys, axes and touch.
6. `{"type":"stop"}` stops the stream; disconnecting also releases input and
   stops the capture after the last streaming client leaves.
