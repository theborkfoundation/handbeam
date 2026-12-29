import { useRef, useState } from 'react'
import type { RefObject } from 'react'
import type { StreamMessage } from '../lib/types'

interface TouchLayerProps {
  stageRef: RefObject<HTMLElement | null>
  mediaWidth: number
  mediaHeight: number
  enabled: boolean
  send: (message: StreamMessage) => void
}

interface Point {
  x: number
  y: number
  px: number
  py: number
}

function mapPoint(
  stage: HTMLElement | null,
  mediaWidth: number,
  mediaHeight: number,
  clientX: number,
  clientY: number,
  clamp: boolean,
): Point | null {
  if (!stage) return null
  const vw = mediaWidth
  const vh = mediaHeight
  if (!vw || !vh) return null
  const sr = stage.getBoundingClientRect()
  const scale = Math.min(sr.width / vw, sr.height / vh)
  const width = vw * scale
  const height = vh * scale
  const left = sr.left + (sr.width - width) / 2
  const top = sr.top + (sr.height - height) / 2
  let x = (clientX - left) / width
  let y = (clientY - top) / height
  if (clamp) {
    x = Math.min(1, Math.max(0, x))
    y = Math.min(1, Math.max(0, y))
  } else if (x < 0 || x > 1 || y < 0 || y > 1) {
    return null
  }
  return {
    x,
    y,
    px: Math.min(sr.width, Math.max(0, clientX - sr.left)),
    py: Math.min(sr.height, Math.max(0, clientY - sr.top)),
  }
}

export function TouchLayer({
  stageRef,
  mediaWidth,
  mediaHeight,
  enabled,
  send,
}: TouchLayerProps) {
  const pointerIdRef = useRef<number | null>(null)
  const [indicator, setIndicator] = useState<{ x: number; y: number; px: number; py: number } | null>(
    null,
  )

  const finish = (action: 'up', point: Point | null) => {
    if (point) {
      send({ type: 'touch', action, x: point.x, y: point.y })
    } else {
      send({ type: 'touch', action, x: 0, y: 0 })
    }
    pointerIdRef.current = null
    setIndicator(null)
  }

  const onPointerDown = (e: React.PointerEvent<HTMLDivElement>) => {
    if (!enabled || pointerIdRef.current !== null) return
    if (e.pointerType === 'mouse' && e.button !== 0) return
    const point = mapPoint(
      stageRef.current,
      mediaWidth,
      mediaHeight,
      e.clientX,
      e.clientY,
      false,
    )
    if (!point) return
    e.preventDefault()
    e.currentTarget.setPointerCapture(e.pointerId)
    pointerIdRef.current = e.pointerId
    setIndicator(point)
    send({ type: 'touch', action: 'down', x: point.x, y: point.y })
  }

  const onPointerMove = (e: React.PointerEvent<HTMLDivElement>) => {
    if (pointerIdRef.current !== e.pointerId) return
    const point = mapPoint(
      stageRef.current,
      mediaWidth,
      mediaHeight,
      e.clientX,
      e.clientY,
      true,
    )
    if (!point) return
    setIndicator(point)
    send({ type: 'touch', action: 'move', x: point.x, y: point.y })
  }

  const onPointerUp = (e: React.PointerEvent<HTMLDivElement>) => {
    if (pointerIdRef.current !== e.pointerId) return
    const point = mapPoint(
      stageRef.current,
      mediaWidth,
      mediaHeight,
      e.clientX,
      e.clientY,
      true,
    )
    finish('up', point)
  }

  const onLostPointerCapture = (e: React.PointerEvent<HTMLDivElement>) => {
    if (pointerIdRef.current !== e.pointerId) return
    finish('up', null)
  }

  return (
    <div
      className={`no-touch absolute inset-0 z-10 ${enabled ? 'pointer-events-auto' : 'pointer-events-none'}`}
      onPointerDown={onPointerDown}
      onPointerMove={onPointerMove}
      onPointerUp={onPointerUp}
      onPointerCancel={onPointerUp}
      onLostPointerCapture={onLostPointerCapture}
      aria-hidden="true"
    >
      {indicator && (
        <div
          className="pointer-events-none absolute z-30 h-10 w-10 -translate-x-1/2 -translate-y-1/2 rounded-full border border-neutral-200/70 bg-neutral-100/10"
          style={{ left: indicator.px, top: indicator.py }}
        >
          <div className="absolute left-1/2 top-1/2 h-1.5 w-1.5 -translate-x-1/2 -translate-y-1/2 rounded-full bg-neutral-100" />
        </div>
      )}
    </div>
  )
}
