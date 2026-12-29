import {
  Activity,
  AlertTriangle,
  ArrowLeft,
  Gamepad2,
  Hand,
  LoaderCircle,
  Play,
  RefreshCw,
  Volume2,
  VolumeX,
} from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { useHandbeam } from '../lib/useHandbeam'
import type { ServerEntry, StreamStatus } from '../lib/types'
import { GamepadOverlay } from './GamepadOverlay'
import { StatsOverlay } from './StatsOverlay'
import { TouchLayer } from './TouchLayer'

interface StreamViewProps {
  server: ServerEntry
  onBack: () => void
}

type KeyAction =
  | { kind: 'button'; name: string }
  | { kind: 'dpad'; dir: 'up' | 'down' | 'left' | 'right' }

const KEY_MAP: Record<string, KeyAction> = {
  KeyW: { kind: 'dpad', dir: 'up' },
  ArrowUp: { kind: 'dpad', dir: 'up' },
  KeyS: { kind: 'dpad', dir: 'down' },
  ArrowDown: { kind: 'dpad', dir: 'down' },
  KeyA: { kind: 'dpad', dir: 'left' },
  ArrowLeft: { kind: 'dpad', dir: 'left' },
  KeyD: { kind: 'dpad', dir: 'right' },
  ArrowRight: { kind: 'dpad', dir: 'right' },
  KeyZ: { kind: 'button', name: 'BTN_SOUTH' },
  KeyJ: { kind: 'button', name: 'BTN_SOUTH' },
  Space: { kind: 'button', name: 'BTN_SOUTH' },
  KeyX: { kind: 'button', name: 'BTN_EAST' },
  KeyK: { kind: 'button', name: 'BTN_EAST' },
  KeyC: { kind: 'button', name: 'BTN_WEST' },
  KeyL: { kind: 'button', name: 'BTN_WEST' },
  KeyV: { kind: 'button', name: 'BTN_NORTH' },
  KeyI: { kind: 'button', name: 'BTN_NORTH' },
  KeyQ: { kind: 'button', name: 'BTN_TL' },
  KeyE: { kind: 'button', name: 'BTN_TR' },
  KeyU: { kind: 'button', name: 'BTN_TL2' },
  KeyO: { kind: 'button', name: 'BTN_TR2' },
  Enter: { kind: 'button', name: 'BTN_START' },
  Backspace: { kind: 'button', name: 'BTN_SELECT' },
  KeyM: { kind: 'button', name: 'BTN_MODE' },
}

const DIR_KEY_CODES: Record<string, string[]> = {
  up: ['KeyW', 'ArrowUp'],
  down: ['KeyS', 'ArrowDown'],
  left: ['KeyA', 'ArrowLeft'],
  right: ['KeyD', 'ArrowRight'],
}

function statusLabel(status: StreamStatus): string {
  switch (status) {
    case 'connecting':
      return 'Connecting'
    case 'authenticating':
      return 'Authenticating'
    case 'starting':
      return 'Starting'
    case 'streaming':
      return 'Live'
    case 'reconnecting':
      return 'Reconnecting'
    case 'error':
      return 'Error'
    default:
      return 'Idle'
  }
}

function statusBadge(status: StreamStatus): { badge: string; dot: string } {
  if (status === 'error') {
    return {
      badge: 'border-rose-900/60 bg-rose-950/30 text-rose-300',
      dot: 'bg-rose-400',
    }
  }
  if (status === 'streaming') {
    return {
      badge: 'border-neutral-800 bg-neutral-900 text-neutral-300',
      dot: 'bg-emerald-400',
    }
  }
  return {
    badge: 'border-neutral-800 bg-neutral-900 text-neutral-400',
    dot: status === 'idle' ? 'bg-neutral-600' : 'bg-amber-400',
  }
}

export function StreamView({ server, onBack }: StreamViewProps) {
  const stageRef = useRef<HTMLDivElement>(null)
  const videoRef = useRef<HTMLVideoElement>(null)
  const canvasRef = useRef<HTMLCanvasElement>(null)
  const stream = useHandbeam(server, videoRef, canvasRef)
  const send = stream.send
  const [showControls, setShowControls] = useState(true)
  const [touchMode, setTouchMode] = useState(true)
  const [showStats, setShowStats] = useState(true)
  const heldCodes = useRef<Set<string>>(new Set())
  const dpadState = useRef({ up: false, down: false, left: false, right: false })

  const streaming = stream.status === 'streaming' && stream.metadata !== null

  useEffect(() => {
    const emitDpad = () => {
      const state = dpadState.current
      send({ type: 'axis', name: 'ABS_HAT0X', value: (state.right ? 1 : 0) - (state.left ? 1 : 0) })
      send({ type: 'axis', name: 'ABS_HAT0Y', value: (state.down ? 1 : 0) - (state.up ? 1 : 0) })
    }

    const updateDpad = () => {
      const held = heldCodes.current
      for (const dir of ['up', 'down', 'left', 'right'] as const) {
        dpadState.current[dir] = DIR_KEY_CODES[dir].some((code) => held.has(code))
      }
      emitDpad()
    }

    const onKeyDown = (e: KeyboardEvent) => {
      if (e.metaKey || e.ctrlKey || e.altKey) return
      const action = KEY_MAP[e.code]
      if (!action) return
      e.preventDefault()
      if (!streaming || e.repeat || heldCodes.current.has(e.code)) return
      heldCodes.current.add(e.code)
      if (action.kind === 'dpad') {
        updateDpad()
      } else {
        send({ type: 'button', name: action.name, down: true })
      }
    }

    const onKeyUp = (e: KeyboardEvent) => {
      const action = KEY_MAP[e.code]
      if (!action) return
      e.preventDefault()
      if (!heldCodes.current.has(e.code)) return
      heldCodes.current.delete(e.code)
      if (action.kind === 'dpad') {
        updateDpad()
      } else {
        send({ type: 'button', name: action.name, down: false })
      }
    }

    const onBlur = () => {
      if (heldCodes.current.size === 0) return
      heldCodes.current.clear()
      dpadState.current = { up: false, down: false, left: false, right: false }
      send({ type: 'release' })
    }

    window.addEventListener('keydown', onKeyDown)
    window.addEventListener('keyup', onKeyUp)
    window.addEventListener('blur', onBlur)
    return () => {
      window.removeEventListener('keydown', onKeyDown)
      window.removeEventListener('keyup', onKeyUp)
      window.removeEventListener('blur', onBlur)
      if (heldCodes.current.size > 0) {
        heldCodes.current.clear()
        send({ type: 'release' })
      }
    }
  }, [send, streaming])

  const handleBack = () => {
    stream.disconnect()
    onBack()
  }

  const metadata = stream.metadata
  const isBusy =
    stream.status === 'connecting' ||
    stream.status === 'authenticating' ||
    stream.status === 'starting' ||
    stream.status === 'reconnecting'

  const badge = statusBadge(stream.status)

  const iconButton = (active: boolean) =>
    `flex h-9 w-9 items-center justify-center rounded-md transition active:scale-95 ${
      active
        ? 'bg-neutral-800 text-white'
        : 'text-neutral-500 hover:bg-neutral-900 hover:text-neutral-200'
    }`

  return (
    <div className="safe-top flex h-dvh w-full flex-col overflow-hidden bg-neutral-950 text-neutral-100">
      <title>{`${server.name} - Handbeam`}</title>
      <header className="header-x relative z-30 flex h-[53px] shrink-0 items-center gap-2 border-b border-neutral-800 bg-neutral-950/95">
        <button
          type="button"
          aria-label="Back to servers"
          onClick={handleBack}
          className="flex h-9 w-9 shrink-0 items-center justify-center rounded-md text-neutral-400 transition hover:bg-neutral-900 hover:text-white active:scale-95"
        >
          <ArrowLeft size={18} />
        </button>

        <div className="min-w-0 flex-1">
          <div className="flex min-w-0 items-center gap-2">
            <span className="truncate text-sm font-medium leading-5 text-white">
              {server.name}
            </span>
            <span
              className={`inline-flex shrink-0 items-center gap-1.5 rounded-full border px-2 py-0.5 font-mono text-[10px] font-medium uppercase leading-none tracking-[0.1em] ${badge.badge}`}
            >
              <span className={`h-1.5 w-1.5 rounded-full ${badge.dot}`} />
              {statusLabel(stream.status)}
            </span>
          </div>
          {metadata ? (
            <dl className="flex min-w-0 flex-nowrap items-center gap-x-1.5 overflow-hidden text-[10px] leading-4 text-neutral-500 sm:gap-x-3 sm:text-[11px]">
              <div className="flex shrink-0 gap-1 whitespace-nowrap">
                <dt>
                  <span className="hidden sm:inline">Resolution</span>
                  <span className="sm:hidden">Res</span>
                </dt>
                <dd className="text-neutral-300">
                  {metadata.video.width}×{metadata.video.height}
                </dd>
              </div>
              <div className="flex shrink-0 gap-1 whitespace-nowrap">
                <dt>
                  <span className="hidden sm:inline">Frame rate</span>
                  <span className="sm:hidden">Rate</span>
                </dt>
                <dd className="text-neutral-300">{metadata.video.fps} fps</dd>
              </div>
              <div className="flex shrink-0 gap-1 whitespace-nowrap">
                <dt>Audio</dt>
                <dd className="text-neutral-300">{metadata.audio.enabled ? 'On' : 'Off'}</dd>
              </div>
            </dl>
          ) : (
            <div className="flex min-w-0 gap-1 text-[11px] leading-4 text-neutral-500">
              <span className="shrink-0">Address</span>
              <span className="truncate font-mono text-neutral-400">
                {server.url.replace(/^wss?:\/\//, '')}
              </span>
            </div>
          )}
        </div>

        <div className="flex shrink-0 items-center gap-0.5">
          <button
            type="button"
            aria-label={touchMode ? 'Disable touch forwarding' : 'Enable touch forwarding'}
            title="Touch forwarding"
            onClick={() => setTouchMode((value) => !value)}
            className={iconButton(touchMode)}
          >
            <Hand size={17} />
          </button>
          <button
            type="button"
            aria-label={showControls ? 'Hide on-screen gamepad' : 'Show on-screen gamepad'}
            title="On-screen gamepad"
            onClick={() => setShowControls((value) => !value)}
            className={iconButton(showControls)}
          >
            <Gamepad2 size={18} />
          </button>
          <button
            type="button"
            aria-label={showStats ? 'Hide stream stats' : 'Show stream stats'}
            title="Stream stats"
            onClick={() => setShowStats((value) => !value)}
            className={iconButton(showStats)}
          >
            <Activity size={17} />
          </button>
          <button
            type="button"
            aria-label={stream.muted ? 'Enable sound' : 'Mute sound'}
            title={stream.muted ? 'Enable sound' : 'Mute sound'}
            onClick={stream.toggleMute}
            className={iconButton(!stream.muted)}
          >
            {stream.muted ? <VolumeX size={17} /> : <Volume2 size={17} />}
          </button>
        </div>
      </header>

      <main
        ref={stageRef}
        className={`relative min-h-0 flex-1 overflow-hidden bg-black ${
          touchMode ? '' : 'cursor-none'
        }`}
      >
        <video
          ref={videoRef}
          className={`${stream.playerKind === 'webcodecs' ? 'hidden' : ''} h-full w-full bg-black object-contain`}
          playsInline
          muted={stream.muted}
          disablePictureInPicture
        />
        <canvas
          ref={canvasRef}
          className={`${stream.playerKind === 'webcodecs' ? '' : 'hidden'} h-full w-full bg-black object-contain`}
        />

        {streaming && metadata && (
          <TouchLayer
            stageRef={stageRef}
            mediaWidth={metadata.video.width}
            mediaHeight={metadata.video.height}
            enabled={touchMode}
            send={stream.send}
          />
        )}

        {streaming && <GamepadOverlay send={stream.send} visible={showControls} />}

        {streaming && showStats && stream.stats && (
          <StatsOverlay stats={stream.stats} metadata={metadata} muted={stream.muted} />
        )}

        {isBusy && !streaming && (
          <div className="absolute inset-0 z-30 flex flex-col items-center justify-center gap-3 bg-black/75 px-6 text-center">
            <LoaderCircle className="animate-spin text-neutral-400" size={26} />
            <div className="text-sm text-neutral-200">{statusLabel(stream.status)}…</div>
            <div className="max-w-xs text-xs text-neutral-500">
              {stream.status === 'reconnecting'
                ? 'Connection lost. Trying to reconnect.'
                : 'Connecting to the Handbeam agent.'}
            </div>
          </div>
        )}

        {stream.status === 'error' && (
          <div className="absolute inset-0 z-40 flex items-center justify-center bg-black/80 px-5">
            <div className="w-full max-w-sm rounded-lg border border-neutral-800 bg-neutral-950 p-5">
              <div className="mb-2 flex items-center gap-2 text-neutral-100">
                <AlertTriangle size={16} className="text-neutral-400" />
                <span className="text-sm font-medium">Connection problem</span>
              </div>
              <p className="break-words text-xs leading-relaxed text-neutral-400">
                {stream.error || 'The stream stopped unexpectedly.'}
              </p>
              <div className="mt-4 flex gap-2">
                <button
                  type="button"
                  onClick={stream.retry}
                  className="flex flex-1 items-center justify-center gap-1.5 rounded-md bg-white px-3 py-2 text-sm font-medium text-neutral-950 transition hover:bg-neutral-200 active:scale-[0.98]"
                >
                  <RefreshCw size={14} />
                  Retry
                </button>
                <button
                  type="button"
                  onClick={handleBack}
                  className="rounded-md border border-neutral-800 px-3.5 py-2 text-sm text-neutral-300 transition hover:bg-neutral-900 hover:text-white"
                >
                  Servers
                </button>
              </div>
            </div>
          </div>
        )}

        {streaming && stream.needsGesture && (
          <button
            type="button"
            onClick={stream.enableSound}
            className="absolute inset-0 z-40 flex flex-col items-center justify-center gap-3 bg-black/60 text-white"
          >
            <span className="flex h-14 w-14 items-center justify-center rounded-full border border-white/25 bg-white/10">
              <Play size={22} className="ml-0.5" fill="currentColor" />
            </span>
            <span className="text-sm font-medium">Tap to start playback</span>
          </button>
        )}

        {streaming && stream.muted && !stream.needsGesture && (
          <button
            type="button"
            onClick={stream.enableSound}
            className="absolute left-1/2 top-3 z-30 flex -translate-x-1/2 items-center gap-1.5 rounded-full border border-neutral-700 bg-neutral-900/90 px-3.5 py-1.5 text-xs text-neutral-200 backdrop-blur transition hover:bg-neutral-800 active:scale-95"
          >
            <Volume2 size={13} />
            {metadata?.audio.enabled ? 'Tap for sound' : 'Muted'}
          </button>
        )}
      </main>
    </div>
  )
}
