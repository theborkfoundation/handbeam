interface Mp4Box {
  type: string
  start: number
  end: number
  payloadStart: number
}

function boxType(view: DataView, offset: number): string {
  return String.fromCharCode(
    view.getUint8(offset),
    view.getUint8(offset + 1),
    view.getUint8(offset + 2),
    view.getUint8(offset + 3),
  )
}

function readBox(view: DataView, offset: number, end: number): Mp4Box | null {
  if (offset + 8 > end) return null
  const size32 = view.getUint32(offset)
  const type = boxType(view, offset + 4)
  let headerSize = 8
  let size = size32
  if (size32 === 1) {
    if (offset + 16 > end) return null
    const high = view.getUint32(offset + 8)
    const low = view.getUint32(offset + 12)
    size = high * 0x1_0000_0000 + low
    headerSize = 16
  } else if (size32 === 0) {
    size = end - offset
  }
  if (size < headerSize || offset + size > end) return null
  return { type, start: offset, end: offset + size, payloadStart: offset + headerSize }
}

function boxes(view: DataView, start: number, end: number): Mp4Box[] {
  const result: Mp4Box[] = []
  let offset = start
  while (offset + 8 <= end) {
    const box = readBox(view, offset, end)
    if (!box) break
    result.push(box)
    offset = box.end
  }
  return result
}

function viewOf(data: Uint8Array): DataView {
  return new DataView(data.buffer, data.byteOffset, data.byteLength)
}

export function isInitSegment(data: Uint8Array): boolean {
  const view = viewOf(data)
  for (const box of boxes(view, 0, data.byteLength)) {
    if (box.type === 'ftyp' || box.type === 'moov') return true
    if (box.type === 'moof') return false
  }
  return false
}

export function parseVideoTrackId(init: Uint8Array): number | null {
  const view = viewOf(init)
  for (const top of boxes(view, 0, init.byteLength)) {
    if (top.type !== 'moov') continue
    for (const trak of boxes(view, top.payloadStart, top.end)) {
      if (trak.type !== 'trak') continue
      let trackId: number | null = null
      let handler: string | null = null
      for (const child of boxes(view, trak.payloadStart, trak.end)) {
        if (child.type === 'tkhd' && child.payloadStart + 4 <= child.end) {
          const version = view.getUint8(child.payloadStart)
          const trackIdOffset = child.payloadStart + 4 + (version === 1 ? 16 : 8)
          if (trackIdOffset + 4 <= child.end) trackId = view.getUint32(trackIdOffset)
        } else if (child.type === 'mdia') {
          for (const media of boxes(view, child.payloadStart, child.end)) {
            if (media.type === 'hdlr' && media.payloadStart + 12 <= media.end) {
              handler = boxType(view, media.payloadStart + 8)
            }
          }
        }
      }
      if (handler === 'vide' && trackId !== null) return trackId
    }
  }
  return null
}

export function isKeyframeFragment(data: Uint8Array, videoTrackId: number | null): boolean {
  const view = viewOf(data)
  for (const top of boxes(view, 0, data.byteLength)) {
    if (top.type !== 'moof') continue
    for (const moofChild of boxes(view, top.payloadStart, top.end)) {
      if (moofChild.type !== 'traf') continue
      let trackId: number | null = null
      let defaultSampleFlags: number | null = null
      let firstSampleFlags: number | null = null
      for (const child of boxes(view, moofChild.payloadStart, moofChild.end)) {
        if (child.type === 'tfhd' && child.payloadStart + 8 <= child.end) {
          const flags = view.getUint32(child.payloadStart) & 0xffffff
          trackId = view.getUint32(child.payloadStart + 4)
          let pos = child.payloadStart + 8
          if (flags & 0x01) pos += 8
          if (flags & 0x02) pos += 4
          if (flags & 0x08) pos += 4
          if (flags & 0x10) pos += 4
          if (flags & 0x20 && pos + 4 <= child.end) {
            defaultSampleFlags = view.getUint32(pos)
          }
        } else if (child.type === 'trun' && child.payloadStart + 8 <= child.end) {
          const flags = view.getUint32(child.payloadStart) & 0xffffff
          const sampleCount = view.getUint32(child.payloadStart + 4)
          let pos = child.payloadStart + 8
          if (flags & 0x01) pos += 4
          let flagsValue: number | null = null
          if (flags & 0x04 && pos + 4 <= child.end) {
            flagsValue = view.getUint32(pos)
          } else if (flags & 0x400 && sampleCount > 0) {
            let samplePos = pos
            if (flags & 0x100) samplePos += 4
            if (flags & 0x200) samplePos += 4
            if (samplePos + 4 <= child.end) flagsValue = view.getUint32(samplePos)
          }
          if (flagsValue !== null && firstSampleFlags === null) {
            firstSampleFlags = flagsValue
          }
        }
      }
      if (videoTrackId !== null && trackId !== videoTrackId) continue
      const sampleFlags =
        firstSampleFlags ?? (videoTrackId !== null ? defaultSampleFlags : null)
      if (sampleFlags !== null && (sampleFlags & 0x00010000) === 0) return true
    }
  }
  return false
}
