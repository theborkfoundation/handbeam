import type { StreamMetadata } from './types'

export interface PlayerStats {
  receivedVideoSamples: number
  drawnFrames: number
  skippedFrames: number
  decodeQueue: number | null
  decodeLatencyMs: number | null
  frameAgeMs: number | null
  audioLeadMs: number | null
  audioOutputRate: number | null
  audioClockRate: number | null
  audioDropped: number
  audioQueueDrops: number
  audioLeadDrops: number
  audioErrorDrops: number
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
  start(metadata: StreamMetadata): void
  append(data: ArrayBuffer): void
  reset(): void
  setMuted(muted: boolean): void
  resume(): Promise<void>
  getStats(): PlayerStats
}
