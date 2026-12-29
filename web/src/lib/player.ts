import type { StreamMetadata } from './types'

export type PlayerKind = 'mse' | 'webcodecs'

export interface PlayerStats {
  kind: PlayerKind
  receivedVideoSamples: number
  drawnFrames: number
  skippedFrames: number
  decodeQueue: number | null
  decodeLatencyMs: number | null
  frameAgeMs: number | null
  bufferedLagMs: number | null
  audioLeadMs: number | null
  audioDropped: number
  mediaSpeed: number | null
}

export interface StreamStats extends PlayerStats {
  kbps: number
  fragmentsPerSec: number
  receivedVideoFps: number
  drawnVideoFps: number
  uptimeSec: number
}

export interface StreamPlayer {
  readonly kind: PlayerKind
  start(metadata: StreamMetadata): void
  append(data: ArrayBuffer): void
  reset(): void
  setMuted(muted: boolean): void
  resume(): Promise<void>
  getStats(): PlayerStats
}
