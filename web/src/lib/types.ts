export interface ServerEntry {
  id: string
  name: string
  url: string
  psk: string
  lastUsedAt?: number
}

export interface VideoMetadata {
  source: string
  width: number
  height: number
  fps: number
  codec: string
}

export interface AudioMetadata {
  enabled: boolean
  source?: string
  codec?: string
  sampleRate?: number
  channels?: number
}

export interface StreamMetadata {
  type: 'metadata'
  container: string
  mime: string
  video: VideoMetadata
  audio: AudioMetadata
}

export interface InputCapabilities {
  gamepad: boolean
  touch: boolean
}

export type StreamStatus =
  | 'idle'
  | 'connecting'
  | 'authenticating'
  | 'starting'
  | 'streaming'
  | 'reconnecting'
  | 'error'

export type StreamMessage =
  | { type: 'button'; name: string; down: boolean }
  | { type: 'axis'; name: string; value: number }
  | { type: 'touch'; action: 'down' | 'move' | 'up'; x: number; y: number }
  | { type: 'release' }
  | { type: 'start' }
  | { type: 'stop' }
  | { type: 'ping' }
