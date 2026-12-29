import { isInitSegment, isKeyframeFragment, parseVideoTrackId } from './fmp4'
import { parseInitSegment, parseMediaFragment } from './fmp4demux'
import type { Mp4Init } from './fmp4demux'
import type { PlayerStats, StreamPlayer } from './player'
import type { StreamMetadata } from './types'

type ManagedMediaSourceCtor = typeof MediaSource

interface QueuedChunk {
  data: Uint8Array
  isInit: boolean
  isKeyframe: boolean
}

const MAX_PENDING_FRAGMENTS = 3
const MAX_BUFFER_AHEAD = 4
const MAX_PLAYBACK_LAG = 1

function mediaSourceCtor(): ManagedMediaSourceCtor | undefined {
  const w = window as unknown as { ManagedMediaSource?: ManagedMediaSourceCtor }
  return w.ManagedMediaSource ?? window.MediaSource
}

export class MsePlayer implements StreamPlayer {
  readonly kind = 'mse' as const

  private readonly video: HTMLVideoElement
  private readonly onError: (message: string) => void
  private mediaSource: MediaSource | null = null
  private sourceBuffer: SourceBuffer | null = null
  private objectUrl: string | null = null
  private queue: QueuedChunk[] = []
  private videoTrackId: number | null = null
  private frameDuration = 0.1
  private waitingForKeyframe = false
  private pendingLiveJump = false
  private liveJumpArmed = false
  private destroyed = false
  private started = false
  private receivedVideoSamples = 0
  private drawnFrames = 0
  private skippedFrames = 0
  private lastFrameWallMs = 0
  private demuxInit: Mp4Init | null = null
  private readonly mediaHistory: Array<{ wall: number; timestampUs: number }> = []
  private lastObservedDrawnFrames = 0

  constructor(video: HTMLVideoElement, onError: (message: string) => void) {
    this.video = video
    this.onError = onError
  }

  start(metadata: StreamMetadata): void {
    this.reset()
    this.destroyed = false
    this.started = true
    this.frameDuration = 1 / Math.max(1, metadata.video.fps || 10)
    this.scheduleVideoFrameCallback()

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

  setMuted(muted: boolean): void {
    this.video.muted = muted
  }

  resume(): Promise<void> {
    return this.video.play()
  }

  private scheduleVideoFrameCallback(): void {
    if (this.destroyed) return
    const video = this.video
    if (typeof video.requestVideoFrameCallback !== 'function') return
    video.requestVideoFrameCallback(() => {
      if (this.destroyed) return
      this.drawnFrames += 1
      this.lastFrameWallMs = performance.now()
      this.scheduleVideoFrameCallback()
    })
  }

  append(data: ArrayBuffer): void {
    if (!this.started || this.destroyed) return
    const chunk = new Uint8Array(data)
    const isInit = isInitSegment(chunk)
    if (isInit) {
      this.videoTrackId = parseVideoTrackId(chunk)
      this.demuxInit = parseInitSegment(chunk)
    } else if (this.demuxInit) {
      try {
        const samples = parseMediaFragment(chunk, this.demuxInit)
        const now = performance.now()
        let newestTimestamp: number | null = null
        for (const sample of samples) {
          if (sample.kind !== 'video') continue
          this.receivedVideoSamples += 1
          if (newestTimestamp === null || sample.timestampUs > newestTimestamp) {
            newestTimestamp = sample.timestampUs
          }
        }
        if (newestTimestamp !== null) {
          this.mediaHistory.push({ wall: now, timestampUs: newestTimestamp })
          while (this.mediaHistory.length > 2 && now - this.mediaHistory[0].wall > 2000) {
            this.mediaHistory.shift()
          }
        }
      } catch {
        this.receivedVideoSamples += 1
      }
    } else {
      this.receivedVideoSamples += 1
    }
    const isKeyframe = !isInit && isKeyframeFragment(chunk, this.videoTrackId)

    if (this.waitingForKeyframe) {
      if (!isInit && !isKeyframe) {
        this.skippedFrames += 1
        return
      }
      if (isKeyframe) this.waitingForKeyframe = false
    }

    this.queue.push({ data: chunk, isInit, isKeyframe })
    if (this.pendingFragmentCount() > MAX_PENDING_FRAGMENTS) {
      this.skipPendingFragments()
    }
    this.flush()
  }

  private pendingFragmentCount(): number {
    let count = 0
    for (const chunk of this.queue) {
      if (!chunk.isInit) count += 1
    }
    return count
  }

  private skipPendingFragments(): void {
    this.pendingLiveJump = true
    this.liveJumpArmed = false
    const beforeCount = this.queue.length

    const initChunks = this.queue.filter((chunk) => chunk.isInit)
    const fragments = this.queue.filter((chunk) => !chunk.isInit)
    let keyframeIndex = -1
    for (let i = fragments.length - 1; i >= 0; i--) {
      if (fragments[i].isKeyframe) {
        keyframeIndex = i
        break
      }
    }

    if (keyframeIndex >= 0 && fragments.length - keyframeIndex <= MAX_PENDING_FRAGMENTS) {
      this.queue = [...initChunks, ...fragments.slice(keyframeIndex)]
      this.waitingForKeyframe = false
    } else {
      this.queue = initChunks
      this.waitingForKeyframe = true
    }
    this.skippedFrames += Math.max(0, beforeCount - this.queue.length)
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
      if (this.pendingLiveJump && !chunk.isInit && chunk.isKeyframe) {
        this.liveJumpArmed = true
      }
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
    if (this.pendingLiveJump && this.liveJumpArmed && this.queue.length === 0) {
      this.pendingLiveJump = false
      this.liveJumpArmed = false
      this.seekToLiveEdge()
    }
    this.trim(false)
    this.catchUpIfBehind()
    this.flush()
  }

  private seekToLiveEdge(): void {
    if (this.destroyed) return
    const buffered = this.video.buffered
    if (buffered.length === 0) return
    const last = buffered.length - 1
    const start = buffered.start(last)
    const end = buffered.end(last)
    const target = Math.max(start, end - this.frameDuration)
    try {
      if (Number.isFinite(target) && Math.abs(this.video.currentTime - target) > 0.01) {
        this.video.currentTime = target
      }
    } catch {
      // Ignore seek failures on a not-yet-seekable stream.
    }
  }

  private catchUpIfBehind(): void {
    if (this.destroyed || this.pendingLiveJump || this.waitingForKeyframe) return
    const video = this.video
    if (video.seeking || video.paused) return
    const buffered = video.buffered
    if (buffered.length === 0) return
    const last = buffered.length - 1
    const end = buffered.end(last)
    if (end - video.currentTime <= MAX_PLAYBACK_LAG) return
    this.seekToLiveEdge()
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

  getStats(): PlayerStats {
    let bufferedLagMs: number | null = null
    const buffered = this.video.buffered
    if (buffered.length > 0) {
      const last = buffered.length - 1
      bufferedLagMs = Math.max(0, (buffered.end(last) - this.video.currentTime) * 1000)
    }
    let drawnFrames = this.drawnFrames
    if (typeof this.video.getVideoPlaybackQuality === 'function') {
      const quality = this.video.getVideoPlaybackQuality()
      if (quality.totalVideoFrames > drawnFrames) drawnFrames = quality.totalVideoFrames
    }
    const webkitVideo = this.video as HTMLVideoElement & {
      webkitDecodedFrameCount?: number
    }
    if (
      typeof webkitVideo.webkitDecodedFrameCount === 'number' &&
      webkitVideo.webkitDecodedFrameCount > drawnFrames
    ) {
      drawnFrames = webkitVideo.webkitDecodedFrameCount
    }
    if (drawnFrames > this.lastObservedDrawnFrames) {
      this.lastObservedDrawnFrames = drawnFrames
      this.lastFrameWallMs = performance.now()
    }
    let mediaSpeed: number | null = null
    if (this.mediaHistory.length >= 2) {
      const first = this.mediaHistory[0]
      const last = this.mediaHistory[this.mediaHistory.length - 1]
      const wallSec = (last.wall - first.wall) / 1000
      if (wallSec >= 0.5) {
        mediaSpeed = ((last.timestampUs - first.timestampUs) / 1_000_000) / wallSec
      }
    }
    return {
      kind: this.kind,
      receivedVideoSamples: this.receivedVideoSamples,
      drawnFrames,
      skippedFrames: this.skippedFrames,
      decodeQueue: null,
      decodeLatencyMs: null,
      frameAgeMs: this.lastFrameWallMs > 0 ? performance.now() - this.lastFrameWallMs : null,
      bufferedLagMs,
      audioLeadMs: null,
      audioDropped: 0,
      mediaSpeed,
    }
  }

  reset(): void {
    this.destroyed = true
    this.started = false
    this.queue = []
    this.videoTrackId = null
    this.frameDuration = 0.1
    this.waitingForKeyframe = false
    this.pendingLiveJump = false
    this.liveJumpArmed = false
    this.receivedVideoSamples = 0
    this.drawnFrames = 0
    this.skippedFrames = 0
    this.lastFrameWallMs = 0
    this.demuxInit = null
    this.mediaHistory.length = 0
    this.lastObservedDrawnFrames = 0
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
