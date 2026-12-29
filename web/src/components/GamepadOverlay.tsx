import { useRef, useState } from 'react'
import type { CSSProperties, ReactNode } from 'react'
import type { StreamMessage } from '../lib/types'

interface GamepadOverlayProps {
  send: (message: StreamMessage) => void
  visible: boolean
}

interface HoldButtonProps {
  label: string
  ariaLabel: string
  onDown: () => void
  onUp: () => void
  className?: string
  style?: CSSProperties
  children: ReactNode
}

function HoldButton({ label, ariaLabel, onDown, onUp, className = '', style, children }: HoldButtonProps) {
  const activePointer = useRef<number | null>(null)
  const [pressed, setPressed] = useState(false)

  const release = () => {
    if (activePointer.current === null) return
    activePointer.current = null
    setPressed(false)
    onUp()
  }

  return (
    <button
      type="button"
      aria-label={ariaLabel}
      data-pressed={pressed}
      title={label}
      className={`control-btn relative rounded-2xl border border-white/15 bg-slate-900/60 text-white shadow-lg active:bg-cyan-400/30 ${className}`}
      style={style}
      onContextMenu={(e) => e.preventDefault()}
      onPointerDown={(e) => {
        e.preventDefault()
        e.stopPropagation()
        if (activePointer.current !== null) return
        activePointer.current = e.pointerId
        e.currentTarget.setPointerCapture(e.pointerId)
        setPressed(true)
        onDown()
      }}
      onPointerUp={(e) => {
        e.preventDefault()
        e.stopPropagation()
        if (activePointer.current !== e.pointerId) return
        release()
      }}
      onPointerCancel={(e) => {
        e.stopPropagation()
        if (activePointer.current !== e.pointerId) return
        release()
      }}
      onLostPointerCapture={(e) => {
        if (activePointer.current !== e.pointerId) return
        release()
      }}
    >
      {children}
    </button>
  )
}

function Stick({ side, send }: { side: 'left' | 'right'; send: (message: StreamMessage) => void }) {
  const ref = useRef<HTMLDivElement>(null)
  const pointerId = useRef<number | null>(null)
  const [pos, setPos] = useState({ x: 0, y: 0 })
  const axes = side === 'left' ? (['ABS_X', 'ABS_Y'] as const) : (['ABS_RX', 'ABS_RY'] as const)

  const emit = (nx: number, ny: number) => {
    send({ type: 'axis', name: axes[0], value: Math.round(nx * 32767) })
    send({ type: 'axis', name: axes[1], value: Math.round(ny * 32767) })
  }

  const updateFromPointer = (clientX: number, clientY: number) => {
    const el = ref.current
    if (!el) return
    const rect = el.getBoundingClientRect()
    const cx = rect.left + rect.width / 2
    const cy = rect.top + rect.height / 2
    const max = rect.width * 0.31
    let dx = clientX - cx
    let dy = clientY - cy
    const len = Math.hypot(dx, dy)
    if (len > max && len > 0) {
      dx = (dx / len) * max
      dy = (dy / len) * max
    }
    const nx = dx / max
    const ny = dy / max
    setPos({ x: nx, y: ny })
    emit(nx, ny)
  }

  const reset = () => {
    pointerId.current = null
    setPos({ x: 0, y: 0 })
    emit(0, 0)
  }

  return (
    <div
      ref={ref}
      role="slider"
      aria-label={`${side} analog stick`}
      aria-valuemin={-1}
      aria-valuemax={1}
      aria-valuenow={0}
      className="no-touch relative h-20 w-20 rounded-full border border-white/20 bg-slate-900/55 shadow-inner backdrop-blur-sm sm:h-24 sm:w-24"
      onContextMenu={(e) => e.preventDefault()}
      onPointerDown={(e) => {
        e.preventDefault()
        e.stopPropagation()
        if (pointerId.current !== null) return
        pointerId.current = e.pointerId
        e.currentTarget.setPointerCapture(e.pointerId)
        updateFromPointer(e.clientX, e.clientY)
      }}
      onPointerMove={(e) => {
        if (pointerId.current !== e.pointerId) return
        e.preventDefault()
        updateFromPointer(e.clientX, e.clientY)
      }}
      onPointerUp={(e) => {
        if (pointerId.current !== e.pointerId) return
        e.preventDefault()
        e.stopPropagation()
        reset()
      }}
      onPointerCancel={(e) => {
        if (pointerId.current !== e.pointerId) return
        reset()
      }}
      onLostPointerCapture={(e) => {
        if (pointerId.current !== e.pointerId) return
        reset()
      }}
    >
      <div
        className="pointer-events-none absolute h-8 w-8 -translate-x-1/2 -translate-y-1/2 rounded-full border border-cyan-200/40 bg-cyan-300/25 shadow-[0_0_16px_rgba(34,211,238,0.25)] sm:h-10 sm:w-10"
        style={{
          left: `calc(50% + ${pos.x * 31}%)`,
          top: `calc(50% + ${pos.y * 31}%)`,
        }}
      />
    </div>
  )
}

const dpadDirections = [
  { dir: 'up', label: 'D-pad up', className: 'col-start-2 row-start-1', glyph: '▲' },
  { dir: 'left', label: 'D-pad left', className: 'col-start-1 row-start-2', glyph: '◀' },
  { dir: 'right', label: 'D-pad right', className: 'col-start-3 row-start-2', glyph: '▶' },
  { dir: 'down', label: 'D-pad down', className: 'col-start-2 row-start-3', glyph: '▼' },
] as const

function DPad({ send }: { send: (message: StreamMessage) => void }) {
  const held = useRef<Set<string>>(new Set())
  const [, setTick] = useState(0)

  const emit = () => {
    const dirs = held.current
    const x = (dirs.has('right') ? 1 : 0) - (dirs.has('left') ? 1 : 0)
    const y = (dirs.has('down') ? 1 : 0) - (dirs.has('up') ? 1 : 0)
    send({ type: 'axis', name: 'ABS_HAT0X', value: x })
    send({ type: 'axis', name: 'ABS_HAT0Y', value: y })
  }

  const press = (dir: string, down: boolean) => {
    if (down) held.current.add(dir)
    else held.current.delete(dir)
    setTick((n) => n + 1)
    emit()
  }

  return (
    <div className="grid h-28 w-28 grid-cols-3 grid-rows-3 gap-1 rounded-3xl bg-slate-900/35 p-1 backdrop-blur-sm">
      {dpadDirections.map(({ dir, label, className, glyph }) => (
        <HoldButton
          key={dir}
          label={label}
          ariaLabel={label}
          className={`${className} rounded-xl text-sm font-bold text-white/85`}
          onDown={() => press(dir, true)}
          onUp={() => press(dir, false)}
        >
          {glyph}
        </HoldButton>
      ))}
      <div className="col-start-2 row-start-2 rounded-full bg-white/10" />
    </div>
  )
}

const faceButtons = [
  { name: 'BTN_NORTH', label: 'Y', pos: 'col-start-2 row-start-1', color: 'border-amber-300/50 bg-amber-400/20 text-amber-100' },
  { name: 'BTN_WEST', label: 'X', pos: 'col-start-1 row-start-2', color: 'border-sky-300/50 bg-sky-400/20 text-sky-100' },
  { name: 'BTN_EAST', label: 'B', pos: 'col-start-3 row-start-2', color: 'border-rose-300/50 bg-rose-400/20 text-rose-100' },
  { name: 'BTN_SOUTH', label: 'A', pos: 'col-start-2 row-start-3', color: 'border-emerald-300/50 bg-emerald-400/20 text-emerald-100' },
] as const

function FaceButtons({ send }: { send: (message: StreamMessage) => void }) {
  return (
    <div className="grid h-28 w-28 grid-cols-3 grid-rows-3 gap-1 sm:h-32 sm:w-32 sm:gap-1.5">
      {faceButtons.map(({ name, label, pos, color }) => (
        <HoldButton
          key={name}
          label={label}
          ariaLabel={`${label} button`}
          className={`${pos} rounded-full border text-base font-bold ${color}`}
          onDown={() => send({ type: 'button', name, down: true })}
          onUp={() => send({ type: 'button', name, down: false })}
        >
          {label}
        </HoldButton>
      ))}
    </div>
  )
}

export function GamepadOverlay({ send, visible }: GamepadOverlayProps) {
  if (!visible) return null
  const shoulderClass =
    'h-8 min-w-10 px-2.5 rounded-xl text-[10px] font-semibold tracking-wide text-white/80 sm:h-9 sm:min-w-12 sm:px-3 sm:text-[11px]'

  return (
    <div
      className="pointer-events-none absolute inset-0 z-20 flex flex-col justify-between"
      style={{
        paddingLeft: 'max(env(safe-area-inset-left), 12px)',
        paddingRight: 'max(env(safe-area-inset-right), 12px)',
        paddingTop: 10,
        paddingBottom: 'max(env(safe-area-inset-bottom), 10px)',
      }}
      onContextMenu={(e) => e.preventDefault()}
    >
      <div className="flex items-start justify-between gap-4">
        <div className="pointer-events-auto flex gap-1.5">
          <HoldButton
            label="L1"
            ariaLabel="L1 shoulder button"
            className={shoulderClass}
            onDown={() => send({ type: 'button', name: 'BTN_TL', down: true })}
            onUp={() => send({ type: 'button', name: 'BTN_TL', down: false })}
          >
            L1
          </HoldButton>
          <HoldButton
            label="L2"
            ariaLabel="L2 trigger"
            className={shoulderClass}
            onDown={() => send({ type: 'button', name: 'BTN_TL2', down: true })}
            onUp={() => send({ type: 'button', name: 'BTN_TL2', down: false })}
          >
            L2
          </HoldButton>
        </div>
        <div className="pointer-events-auto flex gap-1.5">
          <HoldButton
            label="R2"
            ariaLabel="R2 trigger"
            className={shoulderClass}
            onDown={() => send({ type: 'button', name: 'BTN_TR2', down: true })}
            onUp={() => send({ type: 'button', name: 'BTN_TR2', down: false })}
          >
            R2
          </HoldButton>
          <HoldButton
            label="R1"
            ariaLabel="R1 shoulder button"
            className={shoulderClass}
            onDown={() => send({ type: 'button', name: 'BTN_TR', down: true })}
            onUp={() => send({ type: 'button', name: 'BTN_TR', down: false })}
          >
            R1
          </HoldButton>
        </div>
      </div>

      <div className="flex items-end justify-between gap-2">
        <div className="pointer-events-auto flex flex-col items-center gap-2 sm:gap-3">
          <DPad send={send} />
          <Stick side="left" send={send} />
        </div>

        <div className="pointer-events-auto flex flex-col items-center gap-1.5 pb-1">
          <div className="flex items-center gap-1.5">
            <HoldButton
              label="Select"
              ariaLabel="Select button"
              className="h-8 rounded-full px-2.5 text-[9px] font-semibold text-white/80 sm:h-9 sm:px-3 sm:text-[10px]"
              onDown={() => send({ type: 'button', name: 'BTN_SELECT', down: true })}
              onUp={() => send({ type: 'button', name: 'BTN_SELECT', down: false })}
            >
              SELECT
            </HoldButton>
            <HoldButton
              label="Start"
              ariaLabel="Start button"
              className="h-8 rounded-full px-2.5 text-[9px] font-semibold text-white/80 sm:h-9 sm:px-3 sm:text-[10px]"
              onDown={() => send({ type: 'button', name: 'BTN_START', down: true })}
              onUp={() => send({ type: 'button', name: 'BTN_START', down: false })}
            >
              START
            </HoldButton>
          </div>
          <HoldButton
            label="Fn"
            ariaLabel="Guide button"
            className="h-7 rounded-full px-3 text-[9px] font-semibold text-white/70 sm:h-8 sm:px-4 sm:text-[10px]"
            onDown={() => send({ type: 'button', name: 'BTN_MODE', down: true })}
            onUp={() => send({ type: 'button', name: 'BTN_MODE', down: false })}
          >
            FN
          </HoldButton>
        </div>

        <div className="pointer-events-auto flex flex-col items-center gap-2 sm:gap-3">
          <Stick side="right" send={send} />
          <FaceButtons send={send} />
        </div>
      </div>
    </div>
  )
}
