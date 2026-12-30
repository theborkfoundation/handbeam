import type { ServerEntry } from './types'
import { migrateServerUrl } from './ws'

const SERVERS_KEY = 'handbeam.servers.v1'

function isServerEntry(value: unknown): value is ServerEntry {
  if (!value || typeof value !== 'object') return false
  const entry = value as Record<string, unknown>
  return (
    typeof entry.id === 'string' &&
    typeof entry.name === 'string' &&
    typeof entry.url === 'string' &&
    typeof entry.psk === 'string' &&
    (entry.lastUsedAt === undefined ||
      (typeof entry.lastUsedAt === 'number' && Number.isFinite(entry.lastUsedAt)))
  )
}

export function loadServers(): ServerEntry[] {
  try {
    const raw = localStorage.getItem(SERVERS_KEY)
    if (!raw) return []
    const parsed: unknown = JSON.parse(raw)
    if (!Array.isArray(parsed)) return []
    const servers = parsed.filter(isServerEntry)
    let migrated = false
    const next = servers.map((entry) => {
      const url = migrateServerUrl(entry.url)
      if (url === entry.url) return entry
      migrated = true
      return { ...entry, url }
    })
    if (migrated) {
      try {
        localStorage.setItem(SERVERS_KEY, JSON.stringify(next))
      } catch {
        // Ignore storage failures.
      }
    }
    return next
  } catch {
    return []
  }
}

export function saveServers(servers: ServerEntry[]): void {
  try {
    localStorage.setItem(SERVERS_KEY, JSON.stringify(servers))
  } catch {
    // Private browsing or storage full: configuration just won't persist.
  }
}

export function newServerId(): string {
  if (typeof crypto !== 'undefined' && 'randomUUID' in crypto) {
    return crypto.randomUUID()
  }
  return `srv-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 8)}`
}
