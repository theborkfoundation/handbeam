import { parseInitSegment, parseMediaFragment } from './fmp4demux'
import type { Mp4Init, Mp4Sample } from './fmp4demux'
import type { PlayerStats, StreamPlayer } from './player'
import type { StreamMetadata } from './types'

const MAX_VIDEO_DECODE_QUEUE = 2
const MAX_AUDIO_DECODE_QUEUE = 8
const MAX_VIDEO_SKIP_US = 150_000
const AUDIO_START_MARGIN = 0.005
const AUDIO_MAX_LEAD = 0.15

export class WebCodecsPlayer implements StreamPlayer {
  readonly kind = 'webcodecs' as const

  static supported(metadata: StreamMetadata): boolean {
    if (
      typeof VideoDecoder === 'undefined' ||
      typeof EncodedVideoChunk === 'undefined' ||
      typeof VideoFrame === 'undefined'
    ) {
      return false
    }
    if (metadata.audio.enabled) {
      if (
        typeof AudioDecoder === 'undefined' ||
        typeof EncodedAudioChunk === 'undefined' ||
        typeof AudioData === 'undefined' ||
        typeof AudioContext === 'undefined'
      ) {
        return false
      }
    }
    return true
  }

  private readonly canvas: HTMLCanvasElement
  private readonly onError: (message: string) => void
  private context: CanvasRenderingContext2D | null = null
  private metadata: StreamMetadata | null = null
  private init: Mp4Init | null = null
  private videoConfig: VideoDecoderConfig | null = null
  private videoDecoder: VideoDecoder | null = null
  private videoAwaitingKeyframe = true
  private newestVideoTimestampUs = 0
  private audioDecoder: AudioDecoder | null = null
  private audioContext: AudioContext | null = null
  private audioGain: GainNode | null = null
  private nextAudioTime = 0
  private muted = true
  private destroyed = false
  private started = false
  private failed = false
  private receivedVideoSamples = 0
  private drawnFrames = 0
  private skippedFrames = 0
  private decodeLatencyMs: number | null = null
  private readonly decodeStarts = new Map<number, number>()
  private lastFrameWallMs = 0
  private audioDropped = 0
  private readonly mediaHistory: Array<{ wall: number; timestampUs: number }> = []

  constructor(
    canvas: HTMLCanvasElement,
    onError: (message: string) => void,
    muted = true,
  ) {
    this.canvas = canvas
    this.onError = onError
    this.muted = muted
  }

  start(metadata: StreamMetadata): void {
    this.reset()
    this.destroyed = false
    this.started = true
    this.failed = false
    this.metadata = metadata

    this.canvas.width = metadata.video.width
    this.canvas.height = metadata.video.height
    this.context = this.canvas.getContext('2d', {
      alpha: false,
      desynchronized: true,
    } as CanvasRenderingContext2DSettings)
    if (this.context) {
      this.context.fillStyle = '#000'
      this.context.fillRect(0, 0, this.canvas.width, this.canvas.height)
    }
  }

  setMuted(muted: boolean): void {
    this.muted = muted
    this.applyAudioGain()
    if (muted) this.nextAudioTime = 0
  }

  resume(): Promise<void> {
    const audio = this.audioContext
    if (!audio) return Promise.resolve()
    if (audio.state === 'running') return Promise.resolve()
    return audio.resume().then(() => {
      this.nextAudioTime = 0
    })
  }

  append(data: ArrayBuffer): void {
    if (!this.started || this.destroyed || this.failed) return
    const bytes = new Uint8Array(data)
    if (!this.init) {
      try {
        const init = parseInitSegment(bytes)
        if (!init) {
          this.fail('First media message was not an MP4 init segment')
          return
        }
        this.init = init
        this.configure(init)
      } catch (error) {
        this.fail(`Cannot parse MP4 init segment: ${String(error)}`)
      }
      return
    }

    let samples: Mp4Sample[]
    try {
      samples = parseMediaFragment(bytes, this.init)
    } catch (error) {
      this.fail(`Cannot parse MP4 fragment: ${String(error)}`)
      return
    }
    for (const sample of samples) {
      if (sample.kind === 'video') {
        this.decodeVideoSample(sample)
      } else {
        this.decodeAudioSample(sample)
      }
    }
  }

  private configure(init: Mp4Init): void {
    if (!init.video) {
      this.fail('Stream has no video track')
      return
    }
    const videoConfig: VideoDecoderConfig = {
      codec: init.video.codec,
      description: init.video.description,
      codedWidth: init.video.width,
      codedHeight: init.video.height,
      optimizeForLatency: true,
    }
    try {
      this.videoDecoder = new VideoDecoder({
        output: (frame) => this.onVideoFrame(frame),
        error: (error) => this.fail(`Video decoder error: ${error.message}`),
      })
      this.videoDecoder.configure(videoConfig)
      this.videoConfig = videoConfig
      this.videoAwaitingKeyframe = true
    } catch (error) {
      this.fail(`Cannot configure video decoder: ${String(error)}`)
      return
    }

    if (this.metadata?.audio.enabled) {
      if (!init.audio) return
      try {
        this.audioContext = new AudioContext({ latencyHint: 'interactive' })
        this.audioGain = this.audioContext.createGain()
        this.audioGain.connect(this.audioContext.destination)
        this.applyAudioGain()
        if (!this.muted) {
          this.audioContext.resume().catch(() => {})
        }
        this.audioDecoder = new AudioDecoder({
          output: (data) => this.onAudioData(data),
          error: (error) => this.fail(`Audio decoder error: ${error.message}`),
        })
        this.audioDecoder.configure({
          codec: init.audio.codec,
          sampleRate: init.audio.sampleRate,
          numberOfChannels: init.audio.numberOfChannels,
          description: init.audio.description,
        })
      } catch (error) {
        this.fail(`Cannot configure audio decoder: ${String(error)}`)
      }
    }
  }

  private applyAudioGain(): void {
    if (this.audioGain && this.audioContext) {
      this.audioGain.gain.setValueAtTime(this.muted ? 0 : 1, this.audioContext.currentTime)
    }
  }

  private decodeVideoSample(sample: Mp4Sample): void {
    const decoder = this.videoDecoder
    if (!decoder) return
    this.receivedVideoSamples += 1
    const now = performance.now()
    if (sample.timestampUs > this.newestVideoTimestampUs) {
      this.newestVideoTimestampUs = sample.timestampUs
    }
    this.mediaHistory.push({ wall: now, timestampUs: sample.timestampUs })
    while (this.mediaHistory.length > 2 && now - this.mediaHistory[0].wall > 2000) {
      this.mediaHistory.shift()
    }

    if (this.videoAwaitingKeyframe) {
      if (!sample.isKeyframe) {
        this.skippedFrames += 1
        return
      }
      this.videoAwaitingKeyframe = false
    } else if (decoder.decodeQueueSize > MAX_VIDEO_DECODE_QUEUE) {
      const queued = decoder.decodeQueueSize
      this.restartVideoDecoder()
      if (sample.isKeyframe) {
        this.skippedFrames += queued
        this.videoAwaitingKeyframe = false
      } else {
        this.skippedFrames += queued + 1
        return
      }
    }

    try {
      this.decodeStarts.set(sample.timestampUs, performance.now())
      decoder.decode(
        new EncodedVideoChunk({
          type: sample.isKeyframe ? 'key' : 'delta',
          timestamp: sample.timestampUs,
          duration: sample.durationUs,
          data: sample.data,
        }),
      )
    } catch (error) {
      this.skippedFrames += 1
      this.videoAwaitingKeyframe = true
      this.restartVideoDecoder()
      if (sample.isKeyframe) {
        try {
          this.decodeStarts.set(sample.timestampUs, performance.now())
          decoder.decode(
            new EncodedVideoChunk({
              type: 'key',
              timestamp: sample.timestampUs,
              duration: sample.durationUs,
              data: sample.data,
            }),
          )
          this.videoAwaitingKeyframe = false
        } catch (retryError) {
          this.fail(`Video decoder error: ${String(retryError ?? error)}`)
        }
      }
    }
  }

  private restartVideoDecoder(): void {
    const decoder = this.videoDecoder
    const config = this.videoConfig
    if (!decoder || !config) return
    this.videoAwaitingKeyframe = true
    this.decodeStarts.clear()
    try {
      decoder.reset()
      decoder.configure(config)
    } catch (error) {
      this.fail(`Video decoder recovery failed: ${String(error)}`)
    }
  }

  private onVideoFrame(frame: VideoFrame): void {
    try {
      const decodeStart = this.decodeStarts.get(frame.timestamp)
      if (decodeStart !== undefined) {
        const elapsed = performance.now() - decodeStart
        this.decodeStarts.delete(frame.timestamp)
        this.decodeLatencyMs =
          this.decodeLatencyMs === null ? elapsed : this.decodeLatencyMs * 0.85 + elapsed * 0.15
      }
      if (
        this.destroyed ||
        this.newestVideoTimestampUs - frame.timestamp > MAX_VIDEO_SKIP_US
      ) {
        this.skippedFrames += 1
        return
      }
      const context = this.context
      if (!context) {
        this.skippedFrames += 1
        return
      }
      context.drawImage(frame, 0, 0, this.canvas.width, this.canvas.height)
      this.drawnFrames += 1
      this.lastFrameWallMs = performance.now()
    } finally {
      frame.close()
    }
  }

  private decodeAudioSample(sample: Mp4Sample): void {
    const decoder = this.audioDecoder
    if (!decoder) return
    if (decoder.decodeQueueSize > MAX_AUDIO_DECODE_QUEUE) return
    try {
      decoder.decode(
        new EncodedAudioChunk({
          type: 'key',
          timestamp: sample.timestampUs,
          duration: sample.durationUs,
          data: sample.data,
        }),
      )
    } catch (error) {
      this.fail(`Audio decode failed: ${String(error)}`)
    }
  }

  private onAudioData(data: AudioData): void {
    try {
      const context = this.audioContext
      const gain = this.audioGain
      if (!context || !gain || this.muted || context.state !== 'running') return
      const channels = data.numberOfChannels
      const frames = data.numberOfFrames
      const sampleRate = data.sampleRate
      if (channels <= 0 || frames <= 0 || sampleRate <= 0) return

      const buffer = context.createBuffer(channels, frames, sampleRate)
      for (let channel = 0; channel < channels; channel++) {
        const channelData = new Float32Array(frames)
        data.copyTo(channelData, { planeIndex: channel, format: 'f32-planar' })
        buffer.copyToChannel(channelData, channel)
      }
      const source = context.createBufferSource()
      source.buffer = buffer
      source.connect(gain)
      const now = context.currentTime
      let when = this.nextAudioTime
      if (!Number.isFinite(when) || when < now) {
        when = now + AUDIO_START_MARGIN
      }
      if (when > now + AUDIO_MAX_LEAD) {
        this.audioDropped += 1
        return
      }
      source.start(when)
      this.nextAudioTime = when + frames / sampleRate
    } catch {
      // Ignore an undecodable/malformed audio frame; video continues.
    } finally {
      data.close()
    }
  }

  getStats(): PlayerStats {
    let mediaSpeed: number | null = null
    if (this.mediaHistory.length >= 2) {
      const first = this.mediaHistory[0]
      const last = this.mediaHistory[this.mediaHistory.length - 1]
      const wallSec = (last.wall - first.wall) / 1000
      if (wallSec >= 0.5) {
        mediaSpeed = ((last.timestampUs - first.timestampUs) / 1_000_000) / wallSec
      }
    }
    let audioLeadMs: number | null = null
    if (this.audioContext) {
      audioLeadMs = Math.max(0, (this.nextAudioTime - this.audioContext.currentTime) * 1000)
    }
    return {
      kind: this.kind,
      receivedVideoSamples: this.receivedVideoSamples,
      drawnFrames: this.drawnFrames,
      skippedFrames: this.skippedFrames,
      decodeQueue: this.videoDecoder ? this.videoDecoder.decodeQueueSize : null,
      decodeLatencyMs: this.decodeLatencyMs,
      frameAgeMs: this.lastFrameWallMs > 0 ? performance.now() - this.lastFrameWallMs : null,
      bufferedLagMs: null,
      audioLeadMs,
      audioDropped: this.audioDropped,
      mediaSpeed,
    }
  }

  private fail(message: string): void {
    if (this.failed || this.destroyed) return
    this.failed = true
    this.onError(message)
  }

  reset(): void {
    this.destroyed = true
    this.started = false
    this.failed = false
    this.init = null
    this.videoConfig = null
    this.videoAwaitingKeyframe = true
    this.newestVideoTimestampUs = 0
    this.nextAudioTime = 0
    this.metadata = null
    this.receivedVideoSamples = 0
    this.drawnFrames = 0
    this.skippedFrames = 0
    this.decodeLatencyMs = null
    this.decodeStarts.clear()
    this.lastFrameWallMs = 0
    this.audioDropped = 0
    this.mediaHistory.length = 0

    if (this.videoDecoder) {
      try {
        if (this.videoDecoder.state !== 'closed') this.videoDecoder.close()
      } catch {
        // Ignore decoder cleanup errors.
      }
      this.videoDecoder = null
    }
    if (this.audioDecoder) {
      try {
        if (this.audioDecoder.state !== 'closed') this.audioDecoder.close()
      } catch {
        // Ignore decoder cleanup errors.
      }
      this.audioDecoder = null
    }
    if (this.audioGain) {
      try {
        this.audioGain.disconnect()
      } catch {
        // Ignore audio cleanup errors.
      }
      this.audioGain = null
    }
    if (this.audioContext) {
      const context = this.audioContext
      this.audioContext = null
      context.close().catch(() => {})
    }
    this.context = null
  }
}
