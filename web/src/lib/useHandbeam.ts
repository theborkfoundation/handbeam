import { useCallback, useEffect, useRef, useState } from 'react'
import type { StreamPlayer, StreamStats } from './player'
import { WebCodecsPlayer } from './webcodecs'
import { wsUrlFor } from './ws'
import type {
  InputCapabilities,
  ServerEntry,
  StreamMessage,
  StreamMetadata,
  StreamStatus,
} from './types'

interface AgentTextMessage {
  type: string
  message?: string
  input?: InputCapabilities
  psk?: string
  protocol?: number
  version?: string
}

export interface HandbeamStream {
  status: StreamStatus
  error: string
  metadata: StreamMetadata | null
  input: InputCapabilities
  stats: StreamStats | null
  muted: boolean
  needsGesture: boolean
  send: (message: StreamMessage) => void
  retry: () => void
  disconnect: () => void
  enableSound: () => void
  toggleMute: () => void
  activatePlayback: () => void
}

export function useHandbeam(
  server: ServerEntry,
  canvasRef: React.RefObject<HTMLCanvasElement | null>,
): HandbeamStream {
  const [status, setStatus] = useState<StreamStatus>('connecting')
  const [error, setError] = useState('')
  const [metadata, setMetadata] = useState<StreamMetadata | null>(null)
  const [input, setInput] = useState<InputCapabilities>({ gamepad: false, touch: false })
  const [stats, setStats] = useState<StreamStats | null>(null)
  const [muted, setMuted] = useState(true)
  const [needsGesture, setNeedsGesture] = useState(false)

  const wsRef = useRef<WebSocket | null>(null)
  const playerRef = useRef<StreamPlayer | null>(null)
  const retryTimerRef = useRef<number | null>(null)
  const attemptsRef = useRef(0)
  const intentionalRef = useRef(false)
  const mountedRef = useRef(true)
  const mutedRef = useRef(true)
  const noReconnectRef = useRef(false)
  const metaRef = useRef<StreamMetadata | null>(null)
  const rxMessagesRef = useRef(0)
  const rxBytesRef = useRef(0)
  const metadataAtRef = useRef(0)
  const statsPrevRef = useRef<{
    time: number
    bytes: number
    messages: number
    receivedVideoSamples: number
    drawnFrames: number
  } | null>(null)

  useEffect(() => {
    mutedRef.current = muted
    playerRef.current?.setMuted(muted)
  }, [muted])

  const connect = useCallback(() => {
    if (!mountedRef.current) return
    if (retryTimerRef.current !== null) {
      window.clearTimeout(retryTimerRef.current)
      retryTimerRef.current = null
    }
    const old = wsRef.current
    if (old) {
      old.onclose = null
      old.onmessage = null
      old.onerror = null
      old.onopen = null
      try {
        old.close()
      } catch {
        // Ignore.
      }
    }
    playerRef.current?.reset()
    playerRef.current = null
    metaRef.current = null
    rxMessagesRef.current = 0
    rxBytesRef.current = 0
    metadataAtRef.current = 0
    statsPrevRef.current = null
    setStats(null)
    setMetadata(null)
    setError('')
    setNeedsGesture(false)
    setStatus(attemptsRef.current > 0 ? 'reconnecting' : 'connecting')

    const ws = new WebSocket(wsUrlFor(server.url))
    ws.binaryType = 'arraybuffer'
    wsRef.current = ws

    const failAndClose = (message: string) => {
      noReconnectRef.current = true
      setError(message)
      setStatus('error')
      playerRef.current?.reset()
      setMetadata(null)
      try {
        ws.close()
      } catch {
        // Ignore.
      }
    }

    ws.onopen = () => {
      if (wsRef.current !== ws) return
      setStatus('authenticating')
      ws.send(JSON.stringify({ type: 'auth', psk: server.psk }))
    }

    ws.onmessage = (event: MessageEvent) => {
      if (wsRef.current !== ws) return
      if (typeof event.data === 'string') {
        let msg: AgentTextMessage
        try {
          msg = JSON.parse(event.data) as AgentTextMessage
        } catch {
          return
        }
        switch (msg.type) {
          case 'hello':
            break
          case 'ready':
            if (msg.input) setInput(msg.input)
            setStatus('starting')
            ws.send(JSON.stringify({ type: 'start' }))
            break
          case 'metadata': {
            const meta = msg as unknown as StreamMetadata
            setMetadata(meta)
            setStatus('streaming')
            attemptsRef.current = 0
            metaRef.current = meta
            rxMessagesRef.current = 0
            rxBytesRef.current = 0
            metadataAtRef.current = performance.now()
            statsPrevRef.current = null
            setStats(null)

            const canvas = canvasRef.current
            if (!canvas) {
              failAndClose('No video canvas is available')
              break
            }
            if (!WebCodecsPlayer.supported(meta)) {
              failAndClose('WebCodecs is required but not supported in this browser')
              break
            }

            const player = new WebCodecsPlayer(
              canvas,
              (message) => {
                if (!mountedRef.current) return
                failAndClose(message)
              },
              mutedRef.current,
            )
            playerRef.current?.reset()
            playerRef.current = player
            player.setMuted(mutedRef.current)
            player.start(meta)
            setNeedsGesture(false)
            if (!mutedRef.current) {
              player
                .resume()
                .then(() => setNeedsGesture(false))
                .catch(() => setNeedsGesture(true))
            }
            break
          }
          case 'error':
            failAndClose(msg.message || 'The agent reported an error')
            break
          case 'stream-stopped':
            if (!noReconnectRef.current) {
              setError('The stream stopped')
              setStatus('error')
            }
            break
          case 'pong':
            break
        }
      } else if (event.data instanceof ArrayBuffer) {
        rxMessagesRef.current += 1
        rxBytesRef.current += event.data.byteLength
        playerRef.current?.append(event.data)
      }
    }

    ws.onclose = (event) => {
      if (wsRef.current !== ws) return
      wsRef.current = null
      playerRef.current?.reset()
      playerRef.current = null
      setStats(null)
      setMetadata(null)
      if (intentionalRef.current || !mountedRef.current) {
        return
      }
      if (noReconnectRef.current) {
        if (event.code === 1008) {
          setError((prev) => prev || 'Authentication failed')
        }
        setStatus('error')
        return
      }
      if (event.code === 1008) {
        noReconnectRef.current = true
        setError('Authentication failed')
        setStatus('error')
        return
      }
      const attempt = attemptsRef.current
      attemptsRef.current = attempt + 1
      setStatus('reconnecting')
      const delay = Math.min(5000, 800 * 2 ** Math.min(attempt, 3))
      retryTimerRef.current = window.setTimeout(() => {
        retryTimerRef.current = null
        connect()
      }, delay)
    }

    ws.onerror = () => {
      // onclose handles reconnection and state.
    }
  }, [server.url, server.psk, canvasRef])

  useEffect(() => {
    const timer = window.setInterval(() => {
      if (!mountedRef.current) return
      const player = playerRef.current
      const meta = metaRef.current
      if (!player || !meta) return
      const now = performance.now()
      const playerStats = player.getStats()
      const prev = statsPrevRef.current
      let kbps = 0
      let fragmentsPerSec = 0
      let receivedVideoFps = 0
      let drawnVideoFps = 0
      if (prev && now > prev.time) {
        const dt = (now - prev.time) / 1000
        kbps = ((rxBytesRef.current - prev.bytes) * 8) / 1000 / dt
        fragmentsPerSec = (rxMessagesRef.current - prev.messages) / dt
        receivedVideoFps = (playerStats.receivedVideoSamples - prev.receivedVideoSamples) / dt
        drawnVideoFps = (playerStats.drawnFrames - prev.drawnFrames) / dt
      }
      statsPrevRef.current = {
        time: now,
        bytes: rxBytesRef.current,
        messages: rxMessagesRef.current,
        receivedVideoSamples: playerStats.receivedVideoSamples,
        drawnFrames: playerStats.drawnFrames,
      }
      setStats({
        ...playerStats,
        kbps,
        fragmentsPerSec,
        receivedVideoFps,
        drawnVideoFps,
        uptimeSec: Math.max(0, (now - metadataAtRef.current) / 1000),
      })
    }, 500)
    return () => window.clearInterval(timer)
  }, [])

  useEffect(() => {
    mountedRef.current = true
    intentionalRef.current = false
    noReconnectRef.current = false
    attemptsRef.current = 0
    connect()
    return () => {
      mountedRef.current = false
      intentionalRef.current = true
      setStats(null)
      if (retryTimerRef.current !== null) {
        window.clearTimeout(retryTimerRef.current)
        retryTimerRef.current = null
      }
      const ws = wsRef.current
      wsRef.current = null
      if (ws) {
        try {
          if (ws.readyState === WebSocket.OPEN) {
            ws.send(JSON.stringify({ type: 'release' }))
          }
          ws.close()
        } catch {
          // Ignore.
        }
      }
      playerRef.current?.reset()
      playerRef.current = null
    }
  }, [connect])

  const send = useCallback((message: StreamMessage) => {
    const ws = wsRef.current
    if (ws && ws.readyState === WebSocket.OPEN) {
      try {
        ws.send(JSON.stringify(message))
      } catch {
        // Ignore closed sockets.
      }
    }
  }, [])

  const retry = useCallback(() => {
    attemptsRef.current = 0
    noReconnectRef.current = false
    intentionalRef.current = false
    connect()
  }, [connect])

  const disconnect = useCallback(() => {
    intentionalRef.current = true
    if (retryTimerRef.current !== null) {
      window.clearTimeout(retryTimerRef.current)
      retryTimerRef.current = null
    }
    const ws = wsRef.current
    wsRef.current = null
    if (ws) {
      try {
        if (ws.readyState === WebSocket.OPEN) {
          ws.send(JSON.stringify({ type: 'release' }))
        }
        ws.close()
      } catch {
        // Ignore.
      }
    }
    playerRef.current?.reset()
    playerRef.current = null
    setStats(null)
  }, [])

  const enableSound = useCallback(() => {
    mutedRef.current = false
    setMuted(false)
    const player = playerRef.current
    if (!player) return
    player.setMuted(false)
    player
      .resume()
      .then(() => setNeedsGesture(false))
      .catch(() => setNeedsGesture(true))
  }, [])

  const toggleMute = useCallback(() => {
    if (mutedRef.current) {
      enableSound()
    } else {
      mutedRef.current = true
      setMuted(true)
      playerRef.current?.setMuted(true)
    }
  }, [enableSound])

  const activatePlayback = useCallback(() => {
    const player = playerRef.current
    if (!player) return
    player
      .resume()
      .then(() => setNeedsGesture(false))
      .catch(() => setNeedsGesture(true))
  }, [])

  return {
    status,
    error,
    metadata,
    input,
    stats,
    muted,
    needsGesture,
    send,
    retry,
    disconnect,
    enableSound,
    toggleMute,
    activatePlayback,
  }
}
