export interface Mp4VideoTrack {
  trackId: number
  codec: string
  width: number
  height: number
  timescale: number
  description: Uint8Array
}

export interface Mp4AudioTrack {
  trackId: number
  codec: string
  sampleRate: number
  numberOfChannels: number
  timescale: number
  description: Uint8Array
}

export interface Mp4Defaults {
  duration: number
  size: number
  flags: number
}

export interface Mp4Init {
  video: Mp4VideoTrack | null
  audio: Mp4AudioTrack | null
  defaults: Map<number, Mp4Defaults>
}

export interface Mp4Sample {
  trackId: number
  kind: 'video' | 'audio'
  data: Uint8Array
  timestampUs: number
  durationUs: number
  isKeyframe: boolean
}

interface Box {
  type: string
  start: number
  end: number
  payloadStart: number
}

function readU16(bytes: Uint8Array, offset: number): number {
  return (bytes[offset] << 8) | bytes[offset + 1]
}

function readU32(bytes: Uint8Array, offset: number): number {
  return (
    bytes[offset] * 0x1000000 +
    ((bytes[offset + 1] << 16) | (bytes[offset + 2] << 8) | bytes[offset + 3])
  )
}

function readI32(bytes: Uint8Array, offset: number): number {
  return readU32(bytes, offset) | 0
}

function readU64(bytes: Uint8Array, offset: number): number {
  return readU32(bytes, offset) * 0x100000000 + readU32(bytes, offset + 4)
}

function readType(bytes: Uint8Array, offset: number): string {
  return String.fromCharCode(bytes[offset], bytes[offset + 1], bytes[offset + 2], bytes[offset + 3])
}

function readBoxes(bytes: Uint8Array, start: number, end: number): Box[] {
  const boxes: Box[] = []
  let offset = start
  while (offset + 8 <= end) {
    let size = readU32(bytes, offset)
    const type = readType(bytes, offset + 4)
    let header = 8
    if (size === 1) {
      if (offset + 16 > end) break
      size = readU64(bytes, offset + 8)
      header = 16
    } else if (size === 0) {
      size = end - offset
    }
    if (!Number.isFinite(size) || size < header || offset + size > end) break
    boxes.push({
      type,
      start: offset,
      end: offset + size,
      payloadStart: offset + header,
    })
    offset += size
  }
  return boxes
}

function childBoxes(bytes: Uint8Array, box: Box): Box[] {
  return readBoxes(bytes, box.payloadStart, box.end)
}

function fullBoxFlags(bytes: Uint8Array, box: Box): number {
  return (
    (bytes[box.payloadStart + 1] << 16) |
    (bytes[box.payloadStart + 2] << 8) |
    bytes[box.payloadStart + 3]
  )
}

function parseTkhdTrackId(bytes: Uint8Array, box: Box): number | null {
  const version = bytes[box.payloadStart]
  const offset = box.payloadStart + 4 + (version === 1 ? 16 : 8)
  if (offset + 4 > box.end) return null
  return readU32(bytes, offset)
}

function parseMdhdTimescale(bytes: Uint8Array, box: Box): number | null {
  const version = bytes[box.payloadStart]
  const offset = box.payloadStart + 4 + (version === 1 ? 16 : 8)
  if (offset + 4 > box.end) return null
  const timescale = readU32(bytes, offset)
  return timescale > 0 ? timescale : null
}

function parseHdlrType(bytes: Uint8Array, box: Box): string | null {
  const offset = box.payloadStart + 8
  if (offset + 4 > box.end) return null
  return readType(bytes, offset)
}

function descriptorLength(bytes: Uint8Array, offset: number): { length: number; next: number } | null {
  let length = 0
  let pos = offset
  for (let i = 0; i < 4; i++) {
    if (pos >= bytes.length) return null
    const value = bytes[pos++]
    length = (length << 7) | (value & 0x7f)
    if ((value & 0x80) === 0) return { length, next: pos }
  }
  return null
}

function parseEsds(bytes: Uint8Array, box: Box): Uint8Array | null {
  let pos = box.payloadStart + 4
  const end = box.end
  while (pos + 2 <= end) {
    const tag = bytes[pos++]
    const lengthInfo = descriptorLength(bytes, pos)
    if (!lengthInfo) return null
    const length = lengthInfo.length
    pos = lengthInfo.next
    const bodyStart = pos
    const bodyEnd = Math.min(end, bodyStart + length)
    if (bodyEnd < bodyStart) return null

    if (tag === 0x03) {
      // ES_Descriptor: skip ES_ID and flags and optional fields.
      let inner = bodyStart + 3
      if (inner > bodyEnd) return null
      const flags = bytes[bodyStart + 2]
      if (flags & 0x80) inner += 2
      if (flags & 0x40) {
        if (inner >= bodyEnd) return null
        inner += 1 + bytes[inner]
      }
      if (flags & 0x20) inner += 2
      if (inner > bodyEnd) return null
      pos = inner
      // Re-enter descriptor loop over the ES_Descriptor body.
      continue
    }

    if (tag === 0x04) {
      // DecoderConfigDescriptor: skip objectType, streamType, buffer sizes and bitrates.
      let inner = bodyStart + 13
      if (inner > bodyEnd) return null
      pos = inner
      continue
    }

    if (tag === 0x05) {
      return bytes.slice(bodyStart, bodyEnd)
    }

    pos = bodyEnd
  }
  return null
}

function samplingRateFromAsc(bytes: Uint8Array): number | null {
  if (bytes.length < 2) return null
  // AudioSpecificConfig: 5-bit audioObjectType, then bits for samplingFrequencyIndex.
  let bitOffset = 5
  const readBits = (count: number): number => {
    let value = 0
    for (let i = 0; i < count; i++) {
      const byte = bytes[bitOffset >> 3]
      if (byte === undefined) return -1
      const bit = (byte >> (7 - (bitOffset & 7))) & 1
      value = (value << 1) | bit
      bitOffset += 1
    }
    return value
  }
  const index = readBits(4)
  if (index < 0) return null
  const table = [
    96000, 88200, 64000, 48000, 44100, 32000, 24000, 22050, 16000, 12000, 11025, 8000, 7350,
  ]
  if (index < table.length) return table[index]
  if (index === 0x0f) {
    const rate = readBits(24)
    return rate > 0 ? rate : null
  }
  return null
}

function parseSampleEntryAudio(
  bytes: Uint8Array,
  entry: Box,
): { sampleRate: number; channels: number; description: Uint8Array | null } | null {
  if (entry.payloadStart + 28 > entry.end) return null
  const channels = readU16(bytes, entry.payloadStart + 16)
  const sampleRate = readU32(bytes, entry.payloadStart + 24) >>> 16
  const nestedStart = entry.payloadStart + 28
  let esds: Box | null = null
  for (const child of readBoxes(bytes, nestedStart, entry.end)) {
    if (child.type === 'esds') {
      esds = child
      break
    }
    if (child.type === 'wave') {
      for (const waveChild of childBoxes(bytes, child)) {
        if (waveChild.type === 'esds') {
          esds = waveChild
          break
        }
      }
    }
  }
  const description = esds ? parseEsds(bytes, esds) : null
  return { sampleRate, channels, description }
}

function parseTrex(bytes: Uint8Array, box: Box, out: Map<number, Mp4Defaults>): void {
  if (box.payloadStart + 24 > box.end) return
  const trackId = readU32(bytes, box.payloadStart + 4)
  out.set(trackId, {
    duration: readU32(bytes, box.payloadStart + 12),
    size: readU32(bytes, box.payloadStart + 16),
    flags: readU32(bytes, box.payloadStart + 20),
  })
}

export function parseInitSegment(bytes: Uint8Array): Mp4Init | null {
  const top = readBoxes(bytes, 0, bytes.length)
  let moov: Box | null = null
  for (const box of top) {
    if (box.type === 'moov') {
      moov = box
      break
    }
  }
  if (!moov) return null

  const init: Mp4Init = { video: null, audio: null, defaults: new Map() }
  for (const child of childBoxes(bytes, moov)) {
    if (child.type === 'mvex') {
      for (const mvexChild of childBoxes(bytes, child)) {
        if (mvexChild.type === 'trex') parseTrex(bytes, mvexChild, init.defaults)
      }
      continue
    }
    if (child.type !== 'trak') continue

    const trakChildren = childBoxes(bytes, child)
    const tkhd = trakChildren.find((b) => b.type === 'tkhd') ?? null
    const mdia = trakChildren.find((b) => b.type === 'mdia') ?? null
    if (!tkhd || !mdia) continue
    const trackId = parseTkhdTrackId(bytes, tkhd)
    if (trackId === null) continue

    const mdiaChildren = childBoxes(bytes, mdia)
    const mdhd = mdiaChildren.find((b) => b.type === 'mdhd') ?? null
    const hdlr = mdiaChildren.find((b) => b.type === 'hdlr') ?? null
    const minf = mdiaChildren.find((b) => b.type === 'minf') ?? null
    if (!mdhd || !hdlr || !minf) continue
    const timescale = parseMdhdTimescale(bytes, mdhd)
    const handler = parseHdlrType(bytes, hdlr)
    if (!timescale || !handler) continue

    const minfChildren = childBoxes(bytes, minf)
    const stbl = minfChildren.find((b) => b.type === 'stbl') ?? null
    if (!stbl) continue
    const stsd = childBoxes(bytes, stbl).find((b) => b.type === 'stsd') ?? null
    if (!stsd || stsd.payloadStart + 8 > stsd.end) continue
    const entries = readBoxes(bytes, stsd.payloadStart + 8, stsd.end)
    if (entries.length === 0) continue
    const entry = entries[0]

    if (handler === 'vide') {
      const width = readU16(bytes, entry.payloadStart + 24)
      const height = readU16(bytes, entry.payloadStart + 26)
      const nestedOffset = entry.payloadStart + 78
      if (nestedOffset > entry.end) continue
      let avcC: Box | null = null
      for (const nested of readBoxes(bytes, nestedOffset, entry.end)) {
        if (nested.type === 'avcC') {
          avcC = nested
          break
        }
      }
      if (!avcC || avcC.payloadStart + 4 > avcC.end) continue
      const description = bytes.slice(avcC.payloadStart, avcC.end)
      const hex = (value: number) => value.toString(16).padStart(2, '0')
      const codec = `avc1.${hex(description[1])}${hex(description[2])}${hex(description[3])}`
      init.video = { trackId, codec, width, height, timescale, description }
    } else if (handler === 'soun' && entry.type === 'mp4a') {
      const audio = parseSampleEntryAudio(bytes, entry)
      if (!audio) continue
      let description = audio.description
      let sampleRate = audio.sampleRate
      if (description) {
        const ascRate = samplingRateFromAsc(description)
        if (ascRate) sampleRate = ascRate
      } else {
        // Fallback AudioSpecificConfig for AAC-LC, used only if esds was absent.
        const rateTable = [96000, 88200, 64000, 48000, 44100, 32000, 24000, 22050, 16000, 12000, 11025, 8000, 7350]
        const rateIndex = rateTable.indexOf(sampleRate)
        if (rateIndex >= 0 && audio.channels > 0 && audio.channels <= 6) {
          const value = (2 << 11) | (rateIndex << 7) | (audio.channels << 3)
          description = new Uint8Array([(value >> 8) & 0xff, value & 0xff])
        }
      }
      if (!description) continue
      init.audio = {
        trackId,
        codec: 'mp4a.40.2',
        sampleRate: sampleRate || 48000,
        numberOfChannels: audio.channels || 2,
        timescale,
        description,
      }
    }
  }

  if (!init.video && !init.audio) return null
  return init
}

interface TfhdInfo {
  trackId: number
  baseDataOffset: number | null
  defaultBaseIsMoof: boolean
  defaultDuration: number
  defaultSize: number
  defaultFlags: number
}

function parseTfhd(bytes: Uint8Array, box: Box): TfhdInfo | null {
  if (box.payloadStart + 8 > box.end) return null
  const flags = fullBoxFlags(bytes, box)
  const trackId = readU32(bytes, box.payloadStart + 4)
  let pos = box.payloadStart + 8
  let baseDataOffset: number | null = null
  let defaultDuration = 0
  let defaultSize = 0
  let defaultFlags = 0
  if (flags & 0x000001) {
    if (pos + 8 > box.end) return null
    baseDataOffset = readU64(bytes, pos)
    pos += 8
  }
  if (flags & 0x000002) pos += 4
  if (flags & 0x000008) {
    if (pos + 4 > box.end) return null
    defaultDuration = readU32(bytes, pos)
    pos += 4
  }
  if (flags & 0x000010) {
    if (pos + 4 > box.end) return null
    defaultSize = readU32(bytes, pos)
    pos += 4
  }
  if (flags & 0x000020) {
    if (pos + 4 > box.end) return null
    defaultFlags = readU32(bytes, pos)
    pos += 4
  }
  return {
    trackId,
    baseDataOffset,
    defaultBaseIsMoof: (flags & 0x020000) !== 0,
    defaultDuration,
    defaultSize,
    defaultFlags,
  }
}

function parseTfdt(bytes: Uint8Array, box: Box): number | null {
  if (box.payloadStart + 8 > box.end) return null
  const version = bytes[box.payloadStart]
  if (version === 1) {
    if (box.payloadStart + 12 > box.end) return null
    return readU64(bytes, box.payloadStart + 4)
  }
  return readU32(bytes, box.payloadStart + 4)
}

export function parseMediaFragment(bytes: Uint8Array, init: Mp4Init): Mp4Sample[] {
  const boxes = readBoxes(bytes, 0, bytes.length)
  const samples: Mp4Sample[] = []

  for (let i = 0; i < boxes.length; i++) {
    const moof = boxes[i]
    if (moof.type !== 'moof') continue

    let mdatPayloadStart = -1
    for (let j = i + 1; j < boxes.length; j++) {
      if (boxes[j].type === 'mdat') {
        mdatPayloadStart = boxes[j].payloadStart
        break
      }
      if (boxes[j].type === 'moof') break
    }

    for (const traf of childBoxes(bytes, moof)) {
      if (traf.type !== 'traf') continue
      const trafChildren = childBoxes(bytes, traf)
      const tfhdBox = trafChildren.find((b) => b.type === 'tfhd') ?? null
      if (!tfhdBox) continue
      const tfhd = parseTfhd(bytes, tfhdBox)
      if (!tfhd) continue

      const track = init.video?.trackId === tfhd.trackId
        ? { kind: 'video' as const, timescale: init.video.timescale }
        : init.audio?.trackId === tfhd.trackId
          ? { kind: 'audio' as const, timescale: init.audio.timescale }
          : null
      if (!track) continue

      const defaults = init.defaults.get(tfhd.trackId)
      let defaultDuration = tfhd.defaultDuration || defaults?.duration || 0
      let defaultSize = tfhd.defaultSize || defaults?.size || 0
      let defaultFlags = tfhd.defaultFlags || defaults?.flags || 0

      const tfdtBox = trafChildren.find((b) => b.type === 'tfdt') ?? null
      let decodeTime = tfdtBox ? parseTfdt(bytes, tfdtBox) : 0
      if (decodeTime === null) decodeTime = 0

      const baseOffset =
        tfhd.baseDataOffset !== null
          ? tfhd.baseDataOffset
          : tfhd.defaultBaseIsMoof || moof.start >= 0
            ? moof.start
            : 0
      let cursor = mdatPayloadStart >= 0 ? mdatPayloadStart : baseOffset

      for (const trun of trafChildren) {
        if (trun.type !== 'trun') continue
        if (trun.payloadStart + 8 > trun.end) continue
        const flags = fullBoxFlags(bytes, trun)
        const version = bytes[trun.payloadStart]
        const sampleCount = readU32(bytes, trun.payloadStart + 4)
        let pos = trun.payloadStart + 8

        const dataOffsetPresent = (flags & 0x000001) !== 0
        const firstSampleFlagsPresent = (flags & 0x000004) !== 0
        const durationPresent = (flags & 0x000100) !== 0
        const sizePresent = (flags & 0x000200) !== 0
        const flagsPresent = (flags & 0x000400) !== 0
        const ctoPresent = (flags & 0x000800) !== 0

        let sampleOffset = cursor
        if (dataOffsetPresent) {
          if (pos + 4 > trun.end) break
          const dataOffset = readI32(bytes, pos)
          pos += 4
          sampleOffset = baseOffset + dataOffset
        }
        let firstSampleFlags: number | null = null
        if (firstSampleFlagsPresent) {
          if (pos + 4 > trun.end) break
          firstSampleFlags = readU32(bytes, pos)
          pos += 4
        }

        for (let s = 0; s < sampleCount; s++) {
          let duration = defaultDuration
          let size = defaultSize
          let sampleFlags = s === 0 && firstSampleFlags !== null ? firstSampleFlags : defaultFlags
          let cto = 0
          if (durationPresent) {
            if (pos + 4 > trun.end) break
            duration = readU32(bytes, pos)
            pos += 4
          }
          if (sizePresent) {
            if (pos + 4 > trun.end) break
            size = readU32(bytes, pos)
            pos += 4
          }
          if (flagsPresent) {
            if (pos + 4 > trun.end) break
            sampleFlags = readU32(bytes, pos)
            pos += 4
          }
          if (ctoPresent) {
            if (pos + 4 > trun.end) break
            cto = version === 0 ? readU32(bytes, pos) : readI32(bytes, pos)
            pos += 4
          }
          if (defaultDuration === 0 && duration > 0) defaultDuration = duration
          if (defaultSize === 0 && size > 0) defaultSize = size

          if (sampleOffset < 0 || size <= 0 || sampleOffset + size > bytes.length) {
            sampleOffset += size
            decodeTime += duration
            continue
          }
          const timestampUs = Math.round(((decodeTime + cto) * 1_000_000) / track.timescale)
          const durationUs =
            duration > 0 ? Math.round((duration * 1_000_000) / track.timescale) : 0
          const isKeyframe =
            track.kind === 'audio' ? true : (sampleFlags & 0x00010000) === 0
          samples.push({
            trackId: tfhd.trackId,
            kind: track.kind,
            data: bytes.subarray(sampleOffset, sampleOffset + size),
            timestampUs,
            durationUs,
            isKeyframe,
          })
          sampleOffset += size
          cursor = sampleOffset
          decodeTime += duration
        }
        cursor = sampleOffset
      }
    }
  }

  return samples
}

