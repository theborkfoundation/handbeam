import type { StreamMetadata } from './types'

export type PlayerKind = 'mse' | 'webcodecs'

export interface StreamPlayer {
  start(metadata: StreamMetadata): void
  append(data: ArrayBuffer): void
  reset(): void
  setMuted(muted: boolean): void
  resume(): Promise<void>
}
