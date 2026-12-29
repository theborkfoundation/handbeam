import type { StreamMetadata } from './types'

type ManagedMediaSourceCtor = typeof MediaSource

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
  private queue: Uint8Array[] = []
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
    this.queue.push(new Uint8Array(data))
    this.flush()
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
      sb.appendBuffer(chunk as BufferSource)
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
    this.flush()
  }

  private trim(force: boolean): void {
    if (this.destroyed) return
    const sb = this.sourceBuffer
    const video = this.video
    if (!sb || sb.updating || video.buffered.length === 0) return
    const start = video.buffered.start(0)
    const end = video.buffered.end(video.buffered.length - 1)
    const keepFrom = Math.max(start, video.currentTime - 2)
    if ((force || end - start > 12) && keepFrom > start + 1) {
      try {
        sb.remove(start, keepFrom)
      } catch {
        // Buffer update in progress or range already gone.
      }
      return
    }
    if (end - video.currentTime > 6) {
      try {
        video.currentTime = Math.max(start, end - 0.5)
      } catch {
        // Ignore seek failures on a not-yet-seekable stream.
      }
    }
  }

  reset(): void {
    this.destroyed = true
    this.started = false
    this.queue = []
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
