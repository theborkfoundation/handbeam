import type { ServerEntry } from './types'

const SERVERS_KEY = 'handbeam.servers.v1'
const LAST_SERVER_KEY = 'handbeam.lastServer.v1'

function isServerEntry(value: unknown): value is ServerEntry {
  if (!value || typeof value !== 'object') return false
  const entry = value as Record<string, unknown>
  return (
    typeof entry.id === 'string' &&
    typeof entry.name === 'string' &&
    typeof entry.url === 'string' &&
    typeof entry.psk === 'string'
  )
}

export function loadServers(): ServerEntry[] {
  try {
    const raw = localStorage.getItem(SERVERS_KEY)
    if (!raw) return []
    const parsed: unknown = JSON.parse(raw)
    if (!Array.isArray(parsed)) return []
    return parsed.filter(isServerEntry)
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

export function loadLastServerId(): string | null {
  try {
    return localStorage.getItem(LAST_SERVER_KEY)
  } catch {
    return null
  }
}

export function saveLastServerId(id: string | null): void {
  try {
    if (id) localStorage.setItem(LAST_SERVER_KEY, id)
    else localStorage.removeItem(LAST_SERVER_KEY)
  } catch {
    // Ignore storage failures.
  }
}

export function newServerId(): string {
  if (typeof crypto !== 'undefined' && 'randomUUID' in crypto) {
    return crypto.randomUUID()
  }
  return `srv-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 8)}`
}
