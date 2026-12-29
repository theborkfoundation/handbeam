import {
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
      return 'Starting stream'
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

export function StreamView({ server, onBack }: StreamViewProps) {
  const stageRef = useRef<HTMLDivElement>(null)
  const videoRef = useRef<HTMLVideoElement>(null)
  const stream = useHandbeam(server, videoRef)
  const send = stream.send
  const [showControls, setShowControls] = useState(true)
  const [touchMode, setTouchMode] = useState(true)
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

  const statusColor =
    stream.status === 'streaming'
      ? 'bg-emerald-400'
      : stream.status === 'error'
        ? 'bg-rose-400'
        : 'bg-amber-300'

  return (
    <div className="safe-top flex h-dvh w-full flex-col overflow-hidden bg-[#07090d] text-slate-100">
      <header className="header-x relative z-30 flex shrink-0 items-center gap-2 border-b border-white/10 bg-[#0b0e15]/95 py-2 backdrop-blur">
        <button
          type="button"
          aria-label="Back to servers"
          onClick={handleBack}
          className="flex h-10 w-10 shrink-0 items-center justify-center rounded-xl border border-white/10 bg-white/5 text-slate-200 transition hover:bg-white/10 active:scale-95"
        >
          <ArrowLeft size={20} />
        </button>

        <div className="min-w-0 flex-1">
          <div className="flex items-center gap-2">
            <span className="truncate text-sm font-semibold">{server.name}</span>
            <span className="inline-flex shrink-0 items-center gap-1.5 rounded-full border border-white/10 bg-white/5 px-2 py-0.5 text-[10px] font-medium uppercase tracking-wide text-slate-300">
              <span className={`h-1.5 w-1.5 rounded-full ${statusColor}`} />
              {statusLabel(stream.status)}
            </span>
          </div>
          <div className="truncate text-[11px] text-slate-400">
            {metadata
              ? `${metadata.video.width}×${metadata.video.height} · ${metadata.video.source} · ${metadata.video.fps} fps${metadata.audio.enabled ? ' · audio' : ''}`
              : server.url.replace(/^wss?:\/\//, '')}
          </div>
        </div>

        <div className="flex shrink-0 items-center gap-1.5">
          <button
            type="button"
            aria-label={touchMode ? 'Disable touch forwarding' : 'Enable touch forwarding'}
            title="Touch forwarding"
            onClick={() => setTouchMode((value) => !value)}
            className={`flex h-10 w-10 items-center justify-center rounded-xl border transition active:scale-95 ${
              touchMode
                ? 'border-cyan-300/40 bg-cyan-400/15 text-cyan-200'
                : 'border-white/10 bg-white/5 text-slate-400'
            }`}
          >
            <Hand size={18} />
          </button>
          <button
            type="button"
            aria-label={showControls ? 'Hide on-screen gamepad' : 'Show on-screen gamepad'}
            title="On-screen gamepad"
            onClick={() => setShowControls((value) => !value)}
            className={`flex h-10 w-10 items-center justify-center rounded-xl border transition active:scale-95 ${
              showControls
                ? 'border-cyan-300/40 bg-cyan-400/15 text-cyan-200'
                : 'border-white/10 bg-white/5 text-slate-400'
            }`}
          >
            <Gamepad2 size={19} />
          </button>
          <button
            type="button"
            aria-label={stream.muted ? 'Enable sound' : 'Mute sound'}
            title={stream.muted ? 'Enable sound' : 'Mute sound'}
            onClick={stream.toggleMute}
            className={`flex h-10 w-10 items-center justify-center rounded-xl border transition active:scale-95 ${
              stream.muted
                ? 'border-white/10 bg-white/5 text-slate-300'
                : 'border-emerald-300/40 bg-emerald-400/15 text-emerald-200'
            }`}
          >
            {stream.muted ? <VolumeX size={18} /> : <Volume2 size={18} />}
          </button>
        </div>
      </header>

      <main ref={stageRef} className="relative min-h-0 flex-1 overflow-hidden bg-black">
        <video
          ref={videoRef}
          className="h-full w-full bg-black object-contain"
          playsInline
          muted={stream.muted}
          disablePictureInPicture
        />

        {streaming && (
          <TouchLayer
            stageRef={stageRef}
            videoRef={videoRef}
            enabled={touchMode}
            send={stream.send}
          />
        )}

        {streaming && (
          <GamepadOverlay send={stream.send} visible={showControls} />
        )}

        {isBusy && !streaming && (
          <div className="absolute inset-0 z-30 flex flex-col items-center justify-center gap-3 bg-black/70 px-6 text-center backdrop-blur-sm">
            <LoaderCircle className="animate-spin text-cyan-300" size={30} />
            <div className="text-sm font-medium text-slate-200">{statusLabel(stream.status)}…</div>
            <div className="max-w-xs text-xs text-slate-400">
              {stream.status === 'reconnecting'
                ? 'Connection lost. Trying to reconnect to the agent.'
                : 'Connecting to the Handbeam agent.'}
            </div>
          </div>
        )}

        {stream.status === 'error' && (
          <div className="absolute inset-0 z-40 flex items-center justify-center bg-black/80 px-5 backdrop-blur-sm">
            <div className="w-full max-w-sm rounded-2xl border border-rose-400/25 bg-slate-950/90 p-5 shadow-2xl">
              <div className="mb-2 flex items-center gap-2 text-rose-300">
                <AlertTriangle size={18} />
                <span className="text-sm font-semibold">Connection problem</span>
              </div>
              <p className="break-words text-xs leading-relaxed text-slate-300">
                {stream.error || 'The stream stopped unexpectedly.'}
              </p>
              <div className="mt-4 flex gap-2">
                <button
                  type="button"
                  onClick={stream.retry}
                  className="flex flex-1 items-center justify-center gap-2 rounded-xl bg-cyan-400 px-3 py-2.5 text-sm font-semibold text-slate-950 transition hover:bg-cyan-300 active:scale-[0.98]"
                >
                  <RefreshCw size={16} />
                  Retry
                </button>
                <button
                  type="button"
                  onClick={handleBack}
                  className="rounded-xl border border-white/15 bg-white/5 px-4 py-2.5 text-sm font-medium text-slate-200 transition hover:bg-white/10"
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
            className="absolute inset-0 z-40 flex flex-col items-center justify-center gap-3 bg-black/55 text-white backdrop-blur-[2px]"
          >
            <span className="flex h-16 w-16 items-center justify-center rounded-full border border-white/25 bg-white/10 shadow-xl">
              <Play size={26} className="ml-1" />
            </span>
            <span className="text-shadow text-sm font-medium">Tap to start playback</span>
          </button>
        )}

        {streaming && stream.muted && !stream.needsGesture && (
          <button
            type="button"
            onClick={stream.enableSound}
            className="absolute left-1/2 top-3 z-30 flex -translate-x-1/2 items-center gap-2 rounded-full border border-white/20 bg-slate-950/75 px-4 py-2 text-xs font-medium text-slate-100 shadow-xl backdrop-blur transition hover:bg-slate-900 active:scale-95"
          >
            <Volume2 size={15} className="text-cyan-300" />
            {metadata?.audio.enabled ? 'Tap for sound' : 'Muted'}
          </button>
        )}
      </main>
    </div>
  )
}
