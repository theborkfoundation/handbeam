import { useCallback, useEffect, useRef, useState } from 'react'
import { MsePlayer } from './mse'
import type { PlayerKind, StreamPlayer, StreamStats } from './player'
import { WebCodecsPlayer } from './webcodecs'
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
  playerKind: PlayerKind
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
  videoRef: React.RefObject<HTMLVideoElement | null>,
  canvasRef: React.RefObject<HTMLCanvasElement | null>,
): HandbeamStream {
  const [status, setStatus] = useState<StreamStatus>('connecting')
  const [error, setError] = useState('')
  const [metadata, setMetadata] = useState<StreamMetadata | null>(null)
  const [input, setInput] = useState<InputCapabilities>({ gamepad: false, touch: false })
  const [playerKind, setPlayerKind] = useState<PlayerKind>('mse')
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
  const initChunkRef = useRef<ArrayBuffer | null>(null)
  const fallbackAttemptedRef = useRef(false)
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
    if (videoRef.current) videoRef.current.muted = muted
  }, [muted, videoRef])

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
    initChunkRef.current = null
    fallbackAttemptedRef.current = false
    rxMessagesRef.current = 0
    rxBytesRef.current = 0
    metadataAtRef.current = 0
    statsPrevRef.current = null
    setStats(null)
    setMetadata(null)
    setError('')
    setNeedsGesture(false)
    setStatus(attemptsRef.current > 0 ? 'reconnecting' : 'connecting')

    const ws = new WebSocket(server.url)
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
            initChunkRef.current = null
            fallbackAttemptedRef.current = false
            rxMessagesRef.current = 0
            rxBytesRef.current = 0
            metadataAtRef.current = performance.now()
            statsPrevRef.current = null
            setStats(null)

            const video = videoRef.current
            const canvas = canvasRef.current
            let player: StreamPlayer | null = null
            let kind: PlayerKind = 'mse'
            const onPlayerError = (message: string) => {
              if (!mountedRef.current) return
              if (
                kind === 'webcodecs' &&
                video &&
                playerRef.current === player &&
                metaRef.current &&
                initChunkRef.current &&
                !fallbackAttemptedRef.current
              ) {
                fallbackAttemptedRef.current = true
                playerRef.current?.reset()
                const fallback = new MsePlayer(video, (fallbackError) => {
                  if (!mountedRef.current) return
                  failAndClose(fallbackError)
                })
                playerRef.current = fallback
                setPlayerKind('mse')
                statsPrevRef.current = null
                setStats(null)
                fallback.setMuted(mutedRef.current)
                fallback.start(metaRef.current)
                fallback.append(initChunkRef.current)
                video.muted = mutedRef.current
                fallback
                  .resume()
                  .then(() => setNeedsGesture(false))
                  .catch(() => setNeedsGesture(true))
                return
              }
              failAndClose(message)
            }

            if (canvas && WebCodecsPlayer.supported(meta)) {
              player = new WebCodecsPlayer(canvas, onPlayerError, mutedRef.current)
              kind = 'webcodecs'
            } else if (video) {
              player = new MsePlayer(video, onPlayerError)
              kind = 'mse'
            }
            if (!player) {
              failAndClose('No video output is available in this browser')
              break
            }

            playerRef.current?.reset()
            playerRef.current = player
            setPlayerKind(kind)
            player.setMuted(mutedRef.current)
            player.start(meta)
            if (kind === 'webcodecs') {
              setNeedsGesture(false)
              if (!mutedRef.current) {
                player
                  .resume()
                  .then(() => setNeedsGesture(false))
                  .catch(() => setNeedsGesture(true))
              }
            } else if (video) {
              video.muted = mutedRef.current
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
        if (!initChunkRef.current) initChunkRef.current = event.data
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
  }, [server.url, server.psk, videoRef, canvasRef])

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
    const video = videoRef.current
    if (video) video.muted = false
    const player = playerRef.current
    if (!player) return
    player.setMuted(false)
    player
      .resume()
      .then(() => setNeedsGesture(false))
      .catch(() => setNeedsGesture(true))
  }, [videoRef])

  const toggleMute = useCallback(() => {
    if (mutedRef.current) {
      enableSound()
    } else {
      mutedRef.current = true
      setMuted(true)
      playerRef.current?.setMuted(true)
      if (videoRef.current) videoRef.current.muted = true
    }
  }, [enableSound, videoRef])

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
    playerKind,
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
