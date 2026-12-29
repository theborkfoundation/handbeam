import { isInitSegment, isKeyframeFragment, parseVideoTrackId } from './fmp4'
import type { StreamMetadata } from './types'

type ManagedMediaSourceCtor = typeof MediaSource

interface QueuedChunk {
  data: Uint8Array
  isInit: boolean
  isKeyframe: boolean
}

const TARGET_LIVE_LAG = 0.25
const MAX_LIVE_LAG = 0.4
const MAX_QUEUED_CHUNKS = 24
const MAX_BUFFER_AHEAD = 12

function mediaSourceCtor(): ManagedMediaSourceCtor | undefined {
  const w = window as unknown as { ManagedMediaSource?: ManagedMediaSourceCtor }
  return w.ManagedMediaSource ?? window.MediaSource
}

export class MsePlayer {
  private readonly video: HTMLVideoElement
  private readonly onError: (message: string) => void
  private mediaSource: MediaSource | null = null
  private sourceBuffer: SourceBuffer | null = null
  private objectUrl: string | null = null
  private queue: QueuedChunk[] = []
  private videoTrackId: number | null = null
  private liveAligned = false
  private waitingForKeyframe = false
  private destroyed = false
  private started = false

  constructor(video: HTMLVideoElement, onError: (message: string) => void) {
    this.video = video
    this.onError = onError
  }

  start(metadata: StreamMetadata): void {
    this.reset()
    this.destroyed = false
    this.started = true

    const Ctor = mediaSourceCtor()
    if (!Ctor) {
      this.onError('This browser does not support Media Source playback')
      return
    }

    const ms = new Ctor()
    this.mediaSource = ms
    this.objectUrl = URL.createObjectURL(ms)
    const video = this.video
    video.disableRemotePlayback = true
    video.src = this.objectUrl
    video.load()

    const openHandler = () => {
      if (this.destroyed || this.mediaSource !== ms || this.sourceBuffer) return
      try {
        const sb = ms.addSourceBuffer(metadata.mime)
        try {
          sb.mode = 'segments'
        } catch {
          // Some implementations expose mode as read-only.
        }
        this.sourceBuffer = sb
        sb.addEventListener('updateend', () => this.onUpdateEnd())
        sb.addEventListener('error', () => this.onError('Media buffer error'))
        this.flush()
      } catch (error) {
        this.onError(
          `Cannot create video source buffer (${metadata.mime}): ${String(error)}`,
        )
      }
    }
    ms.addEventListener('sourceopen', openHandler, { once: true })
    ms.addEventListener('error', () => {
      if (!this.destroyed) this.onError('Media Source error')
    })
    // ManagedMediaSource on iOS may require remote playback to be disabled and
    // fires startstreaming/endstreaming events in addition to sourceopen.
    ms.addEventListener('startstreaming', openHandler, { once: true })
  }

  append(data: ArrayBuffer): void {
    if (!this.started || this.destroyed) return
    const chunk = new Uint8Array(data)
    const isInit = isInitSegment(chunk)
    if (isInit) this.videoTrackId = parseVideoTrackId(chunk)
    const isKeyframe = !isInit && isKeyframeFragment(chunk, this.videoTrackId)

    if (this.waitingForKeyframe) {
      if (!isInit && !isKeyframe) return
      if (isKeyframe) this.waitingForKeyframe = false
    }

    this.queue.push({ data: chunk, isInit, isKeyframe })
    if (this.queue.length > MAX_QUEUED_CHUNKS) this.discardStaleChunks()
    this.flush()
  }

  private discardStaleChunks(): void {
    const initChunks = this.queue.filter((chunk) => chunk.isInit)
    let keyframeIndex = -1
    for (let i = this.queue.length - 1; i >= 0; i--) {
      if (!this.queue[i].isInit && this.queue[i].isKeyframe) {
        keyframeIndex = i
        break
      }
    }
    if (keyframeIndex >= 0) {
      const kept = this.queue.slice(keyframeIndex).filter((chunk) => !chunk.isInit)
      this.queue = [...initChunks, ...kept]
      this.waitingForKeyframe = false
    } else {
      this.queue = initChunks
      this.waitingForKeyframe = true
    }
  }

  private flush(): void {
    if (this.destroyed) return
    const sb = this.sourceBuffer
    const ms = this.mediaSource
    if (!sb || !ms || ms.readyState !== 'open' || sb.updating) return
    if (this.queue.length === 0) return
    const chunk = this.queue.shift()
    if (!chunk) return
    try {
      sb.appendBuffer(chunk.data as BufferSource)
    } catch (error) {
      if (error instanceof DOMException && error.name === 'QuotaExceededError') {
        this.queue.unshift(chunk)
        this.trim(true)
        window.setTimeout(() => this.flush(), 120)
        return
      }
      this.onError(`Cannot append media data: ${String(error)}`)
    }
  }

  private onUpdateEnd(): void {
    this.trim(false)
    this.syncLiveEdge()
    this.flush()
  }

  private syncLiveEdge(): void {
    if (this.destroyed) return
    const video = this.video
    const buffered = video.buffered
    if (buffered.length === 0) return
    const last = buffered.length - 1
    const start = buffered.start(last)
    const end = buffered.end(last)

    if (!this.liveAligned) {
      if (end - start < TARGET_LIVE_LAG) return
      this.liveAligned = true
      this.seekTo(Math.max(start, end - TARGET_LIVE_LAG))
      return
    }

    if (video.seeking) return
    if (end - video.currentTime > MAX_LIVE_LAG) {
      this.seekTo(Math.max(start, end - TARGET_LIVE_LAG))
    }
  }

  private seekTo(target: number): void {
    const video = this.video
    try {
      if (Number.isFinite(target) && Math.abs(video.currentTime - target) > 0.02) {
        video.currentTime = target
      }
    } catch {
      // Ignore seek failures on a not-yet-seekable stream.
    }
  }

  private trim(force: boolean): void {
    if (this.destroyed) return
    const sb = this.sourceBuffer
    const video = this.video
    if (!sb || sb.updating || video.buffered.length === 0) return
    const start = video.buffered.start(0)
    const end = video.buffered.end(video.buffered.length - 1)
    const keepFrom = Math.max(start, video.currentTime - 2)
    if ((force || end - start > MAX_BUFFER_AHEAD) && keepFrom > start + 1) {
      try {
        sb.remove(start, keepFrom)
      } catch {
        // Buffer update in progress or range already gone.
      }
    }
  }

  reset(): void {
    this.destroyed = true
    this.started = false
    this.queue = []
    this.videoTrackId = null
    this.liveAligned = false
    this.waitingForKeyframe = false
    this.sourceBuffer = null
    const ms = this.mediaSource
    this.mediaSource = null
    if (ms) {
      try {
        if (ms.readyState === 'open') ms.endOfStream()
      } catch {
        // Ignore.
      }
    }
    if (this.objectUrl) {
      URL.revokeObjectURL(this.objectUrl)
      this.objectUrl = null
    }
    if (this.video) {
      try {
        this.video.pause()
        this.video.removeAttribute('src')
        this.video.load()
      } catch {
        // Ignore.
      }
    }
  }
}
