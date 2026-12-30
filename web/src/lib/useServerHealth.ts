import { useEffect, useRef, useState } from 'react'
import { probeServerHealth } from './health'
import type { ServerEntry } from './types'

export type ServerHealthStatus = 'checking' | 'up' | 'down'

export interface ServerHealth {
  status: ServerHealthStatus
  error?: string
}

interface HealthEntry extends ServerHealth {
  url: string
}

const POLL_INTERVAL_MS = 15_000

export function useServerHealth(servers: ServerEntry[]): Record<string, ServerHealth> {
  const [entries, setEntries] = useState<Record<string, HealthEntry>>({})
  const serversRef = useRef(servers)
  serversRef.current = servers
  const signature = servers.map((server) => `${server.id}\u0000${server.url}`).join('\u0001')

  useEffect(() => {
    let disposed = false
    const controllers = new Map<string, AbortController>()

    setEntries((prev) => {
      const next: Record<string, HealthEntry> = {}
      for (const server of serversRef.current) {
        const existing = prev[server.id]
        next[server.id] =
          existing && existing.url === server.url
            ? existing
            : { status: 'checking', url: server.url }
      }
      return next
    })

    const check = (server: ServerEntry) => {
      if (disposed) return
      controllers.get(server.id)?.abort()
      const controller = new AbortController()
      controllers.set(server.id, controller)
      void probeServerHealth(server.url, { signal: controller.signal }).then((result) => {
        if (disposed || controller.signal.aborted) return
        setEntries((prev) => {
          const existing = prev[server.id]
          if (!existing || existing.url !== server.url) return prev
          return {
            ...prev,
            [server.id]: result.up
              ? { status: 'up', url: server.url }
              : { status: 'down', url: server.url, error: result.error },
          }
        })
      })
    }

    const checkAll = () => {
      for (const server of serversRef.current) check(server)
    }

    checkAll()
    const timer = window.setInterval(checkAll, POLL_INTERVAL_MS)
    const onVisibilityChange = () => {
      if (document.visibilityState === 'visible') checkAll()
    }
    document.addEventListener('visibilitychange', onVisibilityChange)
    return () => {
      disposed = true
      window.clearInterval(timer)
      document.removeEventListener('visibilitychange', onVisibilityChange)
      for (const controller of controllers.values()) controller.abort()
    }
  }, [signature])

  return entries
}
