import { parseInitSegment, parseMediaFragment } from './fmp4demux'
import type { Mp4Init, Mp4Sample } from './fmp4demux'
import type { PlayerStats, StreamPlayer } from './player'
import type { StreamMetadata } from './types'

const MAX_VIDEO_DECODE_QUEUE = 2
const MAX_AUDIO_DECODE_QUEUE = 32
const MAX_VIDEO_SKIP_US = 150_000
const AUDIO_START_MARGIN = 0.005
const AUDIO_MAX_LEAD = 0.12
const MAX_PENDING_AUDIO_BUFFERS = 2

export class WebCodecsPlayer implements StreamPlayer {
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
  private audioConfigured = false
  private audioContext: AudioContext | null = null
  private audioGain: GainNode | null = null
  private nextAudioTime = 0
  private audioPumpTimer: number | null = null
  private readonly pendingAudio: AudioBuffer[] = []
  private readonly scheduledAudio: Array<{ source: AudioBufferSourceNode; start: number }> = []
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
  private audioQueueDrops = 0
  private audioLeadDrops = 0
  private audioErrorDrops = 0
  private audioOutputBuffers = 0
  private audioOutputRate: number | null = null
  private audioClockRate: number | null = null
  private lastAudioStatsWall = 0
  private lastAudioOutputBuffers = 0
  private lastAudioClockValue = 0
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
    if (!muted) this.ensureAudioGraph()
    this.applyAudioGain()
    if (muted) {
      if (this.audioContext) {
        this.cancelScheduledAudio(this.audioContext.currentTime, false)
      } else {
        this.nextAudioTime = 0
      }
    }
  }

  resume(): Promise<void> {
    if (!this.audioContext) this.ensureAudioGraph()
    const audio = this.audioContext
    if (!audio) return Promise.resolve()
    if (audio.state === 'running') return Promise.resolve()
    try {
      // iOS/Safari requires audio to be started from the user gesture that
      // resumes a context created outside a gesture.
      const unlock = audio.createBuffer(1, 1, audio.sampleRate)
      const source = audio.createBufferSource()
      source.buffer = unlock
      source.connect(audio.destination)
      source.start(0)
    } catch {
      // Ignore unlock failures; resume() below handles the normal case.
    }
    return audio.resume().then(() => {
      this.cancelScheduledAudio(audio.currentTime, false)
      this.nextAudioTime = 0
    })
  }

  private ensureAudioGraph(): boolean {
    if (this.audioContext) return true
    if (!this.audioConfigured) return false
    try {
      const context = new AudioContext({ latencyHint: 'interactive' })
      const gain = context.createGain()
      gain.connect(context.destination)
      this.audioContext = context
      this.audioGain = gain
      this.applyAudioGain()
      return true
    } catch {
      this.noteAudioError()
      return false
    }
  }

  private noteAudioError(): void {
    this.audioDropped += 1
    this.audioErrorDrops += 1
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
        this.audioConfigured = true
        if (!this.muted) this.ensureAudioGraph()
      } catch (error) {
        this.fail(`Cannot configure audio decoder: ${String(error)}`)
      }
    }
  }

  private applyAudioGain(): void {
    if (this.audioGain) {
      this.audioGain.gain.value = this.muted ? 0 : 1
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
    if (decoder.decodeQueueSize > MAX_AUDIO_DECODE_QUEUE) {
      this.audioDropped += 1
      this.audioQueueDrops += 1
      return
    }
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

  private pruneScheduledAudio(now: number): void {
    for (let i = this.scheduledAudio.length - 1; i >= 0; i--) {
      if (this.scheduledAudio[i].start < now - 0.2) {
        this.scheduledAudio.splice(i, 1)
      }
    }
  }

  private cancelScheduledAudio(now: number, countDropped: boolean): number {
    this.clearAudioPumpTimer()
    this.pendingAudio.length = 0
    let cancelled = 0
    for (const item of this.scheduledAudio) {
      if (item.start > now) {
        try {
          item.source.stop()
        } catch {
          // Ignore nodes that already ended.
        }
        try {
          item.source.disconnect()
        } catch {
          // Ignore already-disconnected nodes.
        }
        cancelled += 1
      }
    }
    this.scheduledAudio.length = 0
    this.nextAudioTime = 0
    if (countDropped && cancelled > 0) {
      this.audioDropped += cancelled
      this.audioLeadDrops += cancelled
    }
    return cancelled
  }

  private clearAudioPumpTimer(): void {
    if (this.audioPumpTimer !== null) {
      window.clearTimeout(this.audioPumpTimer)
      this.audioPumpTimer = null
    }
  }

  private pumpAudio(): void {
    this.clearAudioPumpTimer()
    const context = this.audioContext
    const gain = this.audioGain
    if (!context || !gain || this.muted || context.state !== 'running') return

    while (this.pendingAudio.length > 0) {
      const now = context.currentTime
      if (!Number.isFinite(this.nextAudioTime) || this.nextAudioTime < now + 0.001) {
        this.nextAudioTime = now + AUDIO_START_MARGIN
      }
      const buffer = this.pendingAudio[0]
      if (this.nextAudioTime + buffer.duration > now + AUDIO_MAX_LEAD) {
        const waitMs = Math.max(
          5,
          Math.ceil((this.nextAudioTime + buffer.duration - (now + AUDIO_MAX_LEAD)) * 1000),
        )
        this.audioPumpTimer = window.setTimeout(() => {
          this.audioPumpTimer = null
          this.pumpAudio()
        }, waitMs)
        return
      }
      const source = context.createBufferSource()
      source.buffer = buffer
      source.connect(gain)
      source.start(this.nextAudioTime)
      this.scheduledAudio.push({ source, start: this.nextAudioTime })
      this.nextAudioTime += buffer.duration
      this.pruneScheduledAudio(now)
      this.pendingAudio.shift()
    }
  }

  private copyAudioChannel(data: AudioData, channel: number, channels: number, output: Float32Array): void {
    const frames = data.numberOfFrames
    const format = data.format
    if (format === 'f32-planar') {
      data.copyTo(output, { planeIndex: channel })
      return
    }
    if (format === 's16-planar') {
      const tmp = new Int16Array(frames)
      data.copyTo(tmp, { planeIndex: channel })
      for (let i = 0; i < frames; i++) output[i] = tmp[i] / 32768
      return
    }
    if (format === 's32-planar') {
      const tmp = new Int32Array(frames)
      data.copyTo(tmp, { planeIndex: channel })
      for (let i = 0; i < frames; i++) output[i] = tmp[i] / 2147483648
      return
    }
    if (format === 'u8-planar') {
      const tmp = new Uint8Array(frames)
      data.copyTo(tmp, { planeIndex: channel })
      for (let i = 0; i < frames; i++) output[i] = (tmp[i] - 128) / 128
      return
    }
    if (format === 'f32') {
      const tmp = new Float32Array(frames * channels)
      data.copyTo(tmp, { planeIndex: 0 })
      for (let i = 0; i < frames; i++) output[i] = tmp[i * channels + channel]
      return
    }
    if (format === 's16') {
      const tmp = new Int16Array(frames * channels)
      data.copyTo(tmp, { planeIndex: 0 })
      for (let i = 0; i < frames; i++) output[i] = tmp[i * channels + channel] / 32768
      return
    }
    if (format === 's32') {
      const tmp = new Int32Array(frames * channels)
      data.copyTo(tmp, { planeIndex: 0 })
      for (let i = 0; i < frames; i++) output[i] = tmp[i * channels + channel] / 2147483648
      return
    }
    if (format === 'u8') {
      const tmp = new Uint8Array(frames * channels)
      data.copyTo(tmp, { planeIndex: 0 })
      for (let i = 0; i < frames; i++) output[i] = (tmp[i * channels + channel] - 128) / 128
      return
    }
    // Last resort: ask the browser to convert the channel to planar float.
    data.copyTo(output, { planeIndex: channel, format: 'f32-planar' })
  }

  private onAudioData(data: AudioData): void {
    try {
      this.audioOutputBuffers += 1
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
        this.copyAudioChannel(data, channel, channels, channelData)
        buffer.copyToChannel(channelData, channel)
      }
      this.pendingAudio.push(buffer)
      if (this.pendingAudio.length > MAX_PENDING_AUDIO_BUFFERS) {
        const target = Math.max(1, MAX_PENDING_AUDIO_BUFFERS - 1)
        while (this.pendingAudio.length > target) {
          this.pendingAudio.shift()
          this.audioDropped += 1
          this.audioLeadDrops += 1
        }
      }
      this.pumpAudio()
    } catch {
      // Ignore an undecodable/malformed audio frame; video continues.
      this.noteAudioError()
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
    const statsWall = performance.now()
    if (this.audioContext) {
      const pending = this.pendingAudio.reduce((sum, buffer) => sum + buffer.duration, 0)
      audioLeadMs = Math.max(
        0,
        (this.nextAudioTime - this.audioContext.currentTime + pending) * 1000,
      )
      if (this.lastAudioStatsWall > 0) {
        const dt = (statsWall - this.lastAudioStatsWall) / 1000
        if (dt >= 0.05) {
          const clockDelta = this.audioContext.currentTime - this.lastAudioClockValue
          this.audioClockRate = clockDelta / dt
        }
      }
      this.lastAudioClockValue = this.audioContext.currentTime
    }
    if (this.lastAudioStatsWall > 0) {
      const dt = (statsWall - this.lastAudioStatsWall) / 1000
      if (dt >= 0.05) {
        this.audioOutputRate = (this.audioOutputBuffers - this.lastAudioOutputBuffers) / dt
      }
    }
    this.lastAudioStatsWall = statsWall
    this.lastAudioOutputBuffers = this.audioOutputBuffers
    return {
      receivedVideoSamples: this.receivedVideoSamples,
      drawnFrames: this.drawnFrames,
      skippedFrames: this.skippedFrames,
      decodeQueue: this.videoDecoder ? this.videoDecoder.decodeQueueSize : null,
      decodeLatencyMs: this.decodeLatencyMs,
      frameAgeMs: this.lastFrameWallMs > 0 ? performance.now() - this.lastFrameWallMs : null,
      audioLeadMs,
      audioOutputRate: this.audioOutputRate,
      audioClockRate: this.audioClockRate,
      audioDropped: this.audioDropped,
      audioQueueDrops: this.audioQueueDrops,
      audioLeadDrops: this.audioLeadDrops,
      audioErrorDrops: this.audioErrorDrops,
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
    this.clearAudioPumpTimer()
    this.pendingAudio.length = 0
    this.metadata = null
    this.receivedVideoSamples = 0
    this.drawnFrames = 0
    this.skippedFrames = 0
    this.decodeLatencyMs = null
    this.decodeStarts.clear()
    this.lastFrameWallMs = 0
    this.audioDropped = 0
    this.audioQueueDrops = 0
    this.audioLeadDrops = 0
    this.audioErrorDrops = 0
    this.audioOutputBuffers = 0
    this.audioOutputRate = null
    this.audioClockRate = null
    this.lastAudioStatsWall = 0
    this.lastAudioOutputBuffers = 0
    this.lastAudioClockValue = 0
    this.audioConfigured = false
    this.mediaHistory.length = 0
    for (const item of this.scheduledAudio) {
      try {
        item.source.stop()
      } catch {
        // Ignore already-ended nodes.
      }
      try {
        item.source.disconnect()
      } catch {
        // Ignore already-disconnected nodes.
      }
    }
    this.scheduledAudio.length = 0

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
