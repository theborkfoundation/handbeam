import { useCallback, useEffect, useRef, useState } from 'react'
import { MsePlayer } from './mse'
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
): HandbeamStream {
  const [status, setStatus] = useState<StreamStatus>('connecting')
  const [error, setError] = useState('')
  const [metadata, setMetadata] = useState<StreamMetadata | null>(null)
  const [input, setInput] = useState<InputCapabilities>({ gamepad: false, touch: false })
  const [muted, setMuted] = useState(true)
  const [needsGesture, setNeedsGesture] = useState(false)

  const wsRef = useRef<WebSocket | null>(null)
  const playerRef = useRef<MsePlayer | null>(null)
  const retryTimerRef = useRef<number | null>(null)
  const attemptsRef = useRef(0)
  const intentionalRef = useRef(false)
  const mountedRef = useRef(true)
  const mutedRef = useRef(true)
  const noReconnectRef = useRef(false)

  useEffect(() => {
    mutedRef.current = muted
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
    setMetadata(null)
    setError('')
    setNeedsGesture(false)
    setStatus(attemptsRef.current > 0 ? 'reconnecting' : 'connecting')

    const video = videoRef.current
    if (video) {
      if (!playerRef.current) {
        playerRef.current = new MsePlayer(video, (message) => {
          if (!mountedRef.current) return
          noReconnectRef.current = true
          setError(message)
          setStatus('error')
        })
      }
    }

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
            if (playerRef.current) {
              playerRef.current.start(meta)
              const v = videoRef.current
              if (v) {
                v.muted = mutedRef.current
                v.play().catch(() => setNeedsGesture(true))
              }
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
        playerRef.current?.append(event.data)
      }
    }

    ws.onclose = (event) => {
      if (wsRef.current !== ws) return
      wsRef.current = null
      playerRef.current?.reset()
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
  }, [server.url, server.psk, videoRef])

  useEffect(() => {
    mountedRef.current = true
    intentionalRef.current = false
    noReconnectRef.current = false
    attemptsRef.current = 0
    connect()
    return () => {
      mountedRef.current = false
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
  }, [])

  const enableSound = useCallback(() => {
    const video = videoRef.current
    if (video) {
      video.muted = false
      setMuted(false)
      video
        .play()
        .then(() => setNeedsGesture(false))
        .catch(() => setNeedsGesture(true))
    }
  }, [videoRef])

  const toggleMute = useCallback(() => {
    const video = videoRef.current
    if (!video) return
    if (mutedRef.current) {
      enableSound()
    } else {
      video.muted = true
      setMuted(true)
    }
  }, [enableSound, videoRef])

  const activatePlayback = useCallback(() => {
    const video = videoRef.current
    if (!video) return
    video
      .play()
      .then(() => setNeedsGesture(false))
      .catch(() => setNeedsGesture(true))
  }, [videoRef])

  return {
    status,
    error,
    metadata,
    input,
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
