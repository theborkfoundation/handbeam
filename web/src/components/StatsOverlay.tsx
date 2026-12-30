import type { StreamStats } from '../lib/player'
import type { StreamMetadata } from '../lib/types'

interface StatsOverlayProps {
  stats: StreamStats
  metadata: StreamMetadata | null
  muted: boolean
}

function fmtMs(value: number | null): string {
  if (value === null || !Number.isFinite(value)) return 'n/a'
  return `${value < 10 ? value.toFixed(1) : value.toFixed(0)} ms`
}

export function StatsOverlay({ stats, metadata, muted }: StatsOverlayProps) {
  const targetFps = metadata?.video.fps ?? 0
  const drawWarn = targetFps > 0 && stats.uptimeSec > 1.5 && stats.drawnVideoFps < targetFps * 0.75
  const ageWarn = stats.frameAgeMs !== null && stats.frameAgeMs > 800
  const mediaWarn = stats.mediaSpeed !== null && Math.abs(stats.mediaSpeed - 1) > 0.12
  const audioText = !metadata?.audio.enabled
    ? 'off'
    : muted
      ? 'muted'
      : stats.audioLeadMs !== null
        ? `lead ${fmtMs(stats.audioLeadMs)}`
        : 'on'
  const audioDetail =
    metadata?.audio.enabled && !muted
      ? `${stats.audioOutputRate !== null ? ` | out ${stats.audioOutputRate.toFixed(0)}/s` : ''}${stats.audioClockRate !== null ? ` | clk ${stats.audioClockRate.toFixed(2)}x` : ''}`
      : ''

  return (
    <div className="pointer-events-none absolute left-3 top-14 z-30 w-72 rounded-md border border-white/10 bg-black/75 p-2.5 font-mono text-[10px] leading-[1.45] text-neutral-200 shadow-lg backdrop-blur-sm">
      <div className="mb-1 flex items-center justify-between text-[10px] font-semibold uppercase tracking-[0.12em] text-neutral-100">
        <span>WebCodecs</span>
        <span>
          {metadata
            ? `${metadata.video.width}×${metadata.video.height}@${metadata.video.fps}`
            : '—'}
        </span>
      </div>

      <div className="flex justify-between gap-2">
        <span className="text-neutral-500">Net</span>
        <span>
          {stats.kbps.toFixed(0)} kbps | {stats.fragmentsPerSec.toFixed(1)} frag/s
        </span>
      </div>

      <div className="flex justify-between gap-2">
        <span className="text-neutral-500">Video</span>
        <span className={drawWarn ? 'text-amber-300' : ''}>
          {stats.receivedVideoFps.toFixed(1)} in | {stats.drawnVideoFps.toFixed(1)} draw fps
        </span>
      </div>

      <div className="flex justify-between gap-2">
        <span className="text-neutral-500">Decode</span>
        <span>
          {fmtMs(stats.decodeLatencyMs)} | q {stats.decodeQueue ?? '—'} | skip {stats.skippedFrames}
        </span>
      </div>

      <div className="flex justify-between gap-2">
        <span className="text-neutral-500">Frame</span>
        <span className={ageWarn || mediaWarn ? 'text-amber-300' : ''}>
          {fmtMs(stats.frameAgeMs)} ago | speed{' '}
          {stats.mediaSpeed !== null ? `${stats.mediaSpeed.toFixed(2)}x` : 'n/a'}
        </span>
      </div>

      <div className="flex justify-between gap-2">
        <span className="text-neutral-500">Audio</span>
        <span>
          {audioText}
          {audioDetail}
          {stats.audioDropped > 0 ? ` | drop ${stats.audioDropped}` : ''}
        </span>
      </div>

      {stats.audioDropped > 0 && (
        <div className="flex justify-between gap-2 text-amber-300">
          <span className="text-neutral-500">Drops</span>
          <span>
            q {stats.audioQueueDrops} | lead {stats.audioLeadDrops} | err{' '}
            {stats.audioErrorDrops}
          </span>
        </div>
      )}

      <div className="flex justify-between gap-2">
        <span className="text-neutral-500">Session</span>
        <span>{stats.uptimeSec.toFixed(0)} s</span>
      </div>
    </div>
  )
}
