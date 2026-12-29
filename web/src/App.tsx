import {
  Eye,
  EyeOff,
  Pencil,
  Play,
  Plus,
  Radio,
  Server,
  ShieldCheck,
  Trash2,
  X,
} from 'lucide-react'
import { useMemo, useState } from 'react'
import { StreamView } from './components/StreamView'
import {
  loadLastServerId,
  loadServers,
  newServerId,
  saveLastServerId,
  saveServers,
} from './lib/storage'
import type { ServerEntry } from './lib/types'
import { displayServerUrl, normalizeServerUrl } from './lib/ws'

interface Draft {
  name: string
  url: string
  psk: string
}

function BrandMark({ className = '' }: { className?: string }) {
  return (
    <svg viewBox="0 0 64 64" className={className} aria-hidden="true">
      <defs>
        <linearGradient id="hb-grad" x1="0" y1="0" x2="1" y2="1">
          <stop offset="0%" stopColor="#22d3ee" />
          <stop offset="100%" stopColor="#3b82f6" />
        </linearGradient>
      </defs>
      <rect x="4" y="4" width="56" height="56" rx="16" fill="#0f172a" stroke="url(#hb-grad)" strokeWidth="2.5" />
      <rect x="14" y="20" width="36" height="22" rx="5" fill="none" stroke="url(#hb-grad)" strokeWidth="2.5" />
      <circle cx="23" cy="31" r="2.6" fill="#22d3ee" />
      <circle cx="31" cy="27" r="2.6" fill="#7dd3fc" />
      <circle cx="39" cy="31" r="2.6" fill="#3b82f6" />
      <path d="M24 48h16" stroke="url(#hb-grad)" strokeWidth="2.5" strokeLinecap="round" />
    </svg>
  )
}

export default function App() {
  const [servers, setServers] = useState<ServerEntry[]>(() => loadServers())
  const [activeServer, setActiveServer] = useState<ServerEntry | null>(null)
  const [lastServerId, setLastServerId] = useState<string | null>(() => loadLastServerId())
  const [modalOpen, setModalOpen] = useState(false)
  const [editingId, setEditingId] = useState<string | null>(null)
  const [draft, setDraft] = useState<Draft>({ name: '', url: '', psk: '' })
  const [showKey, setShowKey] = useState(false)
  const [formError, setFormError] = useState('')

  const sortedServers = useMemo(() => servers, [servers])

  const persist = (next: ServerEntry[]) => {
    setServers(next)
    saveServers(next)
  }

  const openAdd = () => {
    setEditingId(null)
    setDraft({ name: '', url: '', psk: '' })
    setShowKey(false)
    setFormError('')
    setModalOpen(true)
  }

  const openEdit = (server: ServerEntry) => {
    setEditingId(server.id)
    setDraft({ name: server.name, url: server.url, psk: server.psk })
    setShowKey(false)
    setFormError('')
    setModalOpen(true)
  }

  const closeModal = () => {
    setModalOpen(false)
    setFormError('')
  }

  const connect = (server: ServerEntry) => {
    setLastServerId(server.id)
    saveLastServerId(server.id)
    setActiveServer(server)
  }

  const saveDraft = (connectAfter: boolean) => {
    let normalizedUrl: string
    try {
      normalizedUrl = normalizeServerUrl(draft.url)
    } catch (error) {
      setFormError(error instanceof Error ? error.message : 'Invalid server URL')
      return
    }
    const psk = draft.psk
    if (!psk) {
      setFormError('A pre-shared key is required')
      return
    }
    let name = draft.name.trim()
    if (!name) {
      try {
        name = new URL(normalizedUrl).hostname
      } catch {
        name = 'Handheld'
      }
    }
    let saved: ServerEntry
    let next: ServerEntry[]
    if (editingId) {
      saved = { id: editingId, name, url: normalizedUrl, psk }
      next = servers.map((entry) => (entry.id === editingId ? saved : entry))
    } else {
      saved = { id: newServerId(), name, url: normalizedUrl, psk }
      next = [...servers, saved]
    }
    persist(next)
    closeModal()
    if (connectAfter) connect(saved)
  }

  const remove = (server: ServerEntry) => {
    if (!window.confirm(`Delete "${server.name}"?`)) return
    const next = servers.filter((entry) => entry.id !== server.id)
    persist(next)
    if (lastServerId === server.id) {
      setLastServerId(null)
      saveLastServerId(null)
    }
  }

  if (activeServer) {
    return <StreamView server={activeServer} onBack={() => setActiveServer(null)} />
  }

  return (
    <div className="bg-grid relative min-h-dvh overflow-x-hidden bg-[#080b11] text-slate-100">
      <div className="pointer-events-none absolute inset-x-0 top-0 h-80 bg-[radial-gradient(ellipse_at_top,rgba(34,211,238,0.14),transparent_65%)]" />

      <div className="safe-top page-x relative mx-auto flex min-h-dvh w-full max-w-3xl flex-col pb-10">
        <header className="flex items-center gap-3 pb-8 pt-7">
          <BrandMark className="h-12 w-12 shrink-0 drop-shadow-[0_0_18px_rgba(34,211,238,0.3)]" />
          <div className="min-w-0">
            <h1 className="text-2xl font-bold tracking-tight text-white">Handbeam</h1>
            <p className="text-sm text-slate-400">Remote screen, audio and controls for Linux handhelds</p>
          </div>
        </header>

        <div className="mb-4 flex items-center justify-between gap-3">
          <div className="min-w-0">
            <h2 className="text-sm font-semibold uppercase tracking-wider text-slate-400">Servers</h2>
            <p className="text-xs text-slate-500">Connect through your reverse proxy with wss://</p>
          </div>
          <button
            type="button"
            onClick={openAdd}
            className="flex shrink-0 items-center gap-1.5 whitespace-nowrap rounded-xl bg-cyan-400 px-3.5 py-2.5 text-sm font-semibold text-slate-950 shadow-[0_8px_24px_rgba(34,211,238,0.25)] transition hover:bg-cyan-300 active:scale-95"
          >
            <Plus size={17} strokeWidth={2.5} />
            Add server
          </button>
        </div>

        {sortedServers.length === 0 ? (
          <div className="flex flex-1 flex-col items-center justify-center rounded-3xl border border-dashed border-white/15 bg-white/[0.025] px-6 py-16 text-center">
            <div className="mb-4 flex h-16 w-16 items-center justify-center rounded-2xl border border-cyan-300/20 bg-cyan-400/10 text-cyan-200">
              <Server size={28} />
            </div>
            <h3 className="text-base font-semibold text-slate-100">No servers configured</h3>
            <p className="mt-1.5 max-w-xs text-sm leading-relaxed text-slate-400">
              Add the WebSocket endpoint of a Handbeam agent. Each server entry stores its own
              pre-shared key.
            </p>
            <button
              type="button"
              onClick={openAdd}
              className="mt-5 flex items-center gap-2 rounded-xl border border-cyan-300/30 bg-cyan-400/10 px-4 py-2.5 text-sm font-medium text-cyan-200 transition hover:bg-cyan-400/20 active:scale-95"
            >
              <Plus size={16} />
              Add your first server
            </button>
          </div>
        ) : (
          <div className="grid gap-3 sm:grid-cols-2">
            {sortedServers.map((server) => (
              <article
                key={server.id}
                className="group relative flex flex-col overflow-hidden rounded-2xl border border-white/10 bg-slate-900/60 p-4 shadow-xl backdrop-blur transition hover:border-cyan-300/30 hover:bg-slate-900/80"
              >
                {lastServerId === server.id && (
                  <span className="absolute right-3 top-3 rounded-full border border-cyan-300/25 bg-cyan-400/10 px-2 py-0.5 text-[10px] font-medium text-cyan-200">
                    Last used
                  </span>
                )}
                <div className="flex items-start gap-3 pr-16">
                  <div className="flex h-11 w-11 shrink-0 items-center justify-center rounded-xl border border-white/10 bg-gradient-to-br from-cyan-400/20 to-blue-500/10 text-cyan-200">
                    <Radio size={20} />
                  </div>
                  <div className="min-w-0">
                    <h3 className="truncate text-base font-semibold text-white">{server.name}</h3>
                    <p className="mt-0.5 truncate font-mono text-xs text-slate-400">
                      {displayServerUrl(server.url)}
                    </p>
                  </div>
                </div>

                <div className="mt-3 flex items-center gap-1.5 text-[11px] text-slate-500">
                  <ShieldCheck size={13} />
                  Pre-shared key saved
                </div>

                <div className="mt-4 flex items-center gap-2">
                  <button
                    type="button"
                    onClick={() => connect(server)}
                    className="flex flex-1 items-center justify-center gap-2 rounded-xl bg-cyan-400 px-3 py-2.5 text-sm font-semibold text-slate-950 transition hover:bg-cyan-300 active:scale-[0.98]"
                  >
                    <Play size={16} fill="currentColor" />
                    Connect
                  </button>
                  <button
                    type="button"
                    aria-label={`Edit ${server.name}`}
                    title="Edit"
                    onClick={() => openEdit(server)}
                    className="flex h-10 w-10 items-center justify-center rounded-xl border border-white/10 bg-white/5 text-slate-300 transition hover:bg-white/10 active:scale-95"
                  >
                    <Pencil size={16} />
                  </button>
                  <button
                    type="button"
                    aria-label={`Delete ${server.name}`}
                    title="Delete"
                    onClick={() => remove(server)}
                    className="flex h-10 w-10 items-center justify-center rounded-xl border border-white/10 bg-white/5 text-slate-400 transition hover:border-rose-400/30 hover:bg-rose-400/10 hover:text-rose-300 active:scale-95"
                  >
                    <Trash2 size={16} />
                  </button>
                </div>
              </article>
            ))}
          </div>
        )}

        <footer className="mt-auto pt-10 text-center text-[11px] leading-relaxed text-slate-600">
          Install Handbeam as a PWA from your browser menu.
          <br />
          Agents sit behind a TLS reverse proxy; all connections use wss://.
        </footer>
      </div>

      {modalOpen && (
        <div
          className="fixed inset-0 z-50 flex items-end justify-center bg-black/70 p-0 backdrop-blur-sm sm:items-center sm:p-4"
          onMouseDown={(e) => {
            if (e.target === e.currentTarget) closeModal()
          }}
        >
          <div className="sheet-bottom w-full max-w-md rounded-t-3xl border border-white/10 bg-[#0d1119] p-5 shadow-2xl sm:rounded-2xl">
            <div className="mb-4 flex items-center justify-between">
              <h2 className="text-lg font-semibold text-white">
                {editingId ? 'Edit server' : 'Add server'}
              </h2>
              <button
                type="button"
                aria-label="Close"
                onClick={closeModal}
                className="flex h-9 w-9 items-center justify-center rounded-xl border border-white/10 bg-white/5 text-slate-300 transition hover:bg-white/10"
              >
                <X size={17} />
              </button>
            </div>

            <div className="space-y-4">
              <label className="block">
                <span className="mb-1.5 block text-xs font-medium uppercase tracking-wide text-slate-400">
                  Name
                </span>
                <input
                  value={draft.name}
                  onChange={(e) => setDraft({ ...draft, name: e.target.value })}
                  placeholder="R36S"
                  autoComplete="off"
                  className="w-full rounded-xl border border-white/10 bg-slate-950/80 px-3.5 py-2.5 text-sm text-slate-100 outline-none transition placeholder:text-slate-600 focus:border-cyan-300/50 focus:ring-2 focus:ring-cyan-400/20"
                />
              </label>

              <label className="block">
                <span className="mb-1.5 block text-xs font-medium uppercase tracking-wide text-slate-400">
                  WebSocket URL
                </span>
                <input
                  value={draft.url}
                  onChange={(e) => setDraft({ ...draft, url: e.target.value })}
                  placeholder="wss://handbeam.example.com/ws"
                  autoCapitalize="none"
                  autoCorrect="off"
                  spellCheck={false}
                  inputMode="url"
                  className="w-full rounded-xl border border-white/10 bg-slate-950/80 px-3.5 py-2.5 font-mono text-sm text-slate-100 outline-none transition placeholder:text-slate-600 focus:border-cyan-300/50 focus:ring-2 focus:ring-cyan-400/20"
                />
                <span className="mt-1 block text-[11px] text-slate-500">
                  https:// and http:// are converted to wss:// and ws://. A bare host gets /ws.
                </span>
              </label>

              <label className="block">
                <span className="mb-1.5 block text-xs font-medium uppercase tracking-wide text-slate-400">
                  Pre-shared key
                </span>
                <div className="relative">
                  <input
                    type={showKey ? 'text' : 'password'}
                    value={draft.psk}
                    onChange={(e) => setDraft({ ...draft, psk: e.target.value })}
                    placeholder="Agent PSK"
                    autoComplete="off"
                    autoCapitalize="none"
                    autoCorrect="off"
                    spellCheck={false}
                    className="w-full rounded-xl border border-white/10 bg-slate-950/80 px-3.5 py-2.5 pr-11 font-mono text-sm text-slate-100 outline-none transition placeholder:text-slate-600 focus:border-cyan-300/50 focus:ring-2 focus:ring-cyan-400/20"
                  />
                  <button
                    type="button"
                    aria-label={showKey ? 'Hide key' : 'Show key'}
                    onClick={() => setShowKey((value) => !value)}
                    className="absolute right-1.5 top-1/2 flex h-8 w-8 -translate-y-1/2 items-center justify-center rounded-lg text-slate-400 transition hover:bg-white/5 hover:text-slate-200"
                  >
                    {showKey ? <EyeOff size={16} /> : <Eye size={16} />}
                  </button>
                </div>
              </label>

              {formError && (
                <p className="rounded-xl border border-rose-400/25 bg-rose-400/10 px-3 py-2 text-xs text-rose-200">
                  {formError}
                </p>
              )}
            </div>

            <div className="mt-5 flex flex-col gap-2 sm:flex-row">
              <button
                type="button"
                onClick={() => saveDraft(true)}
                className="flex flex-1 items-center justify-center gap-2 rounded-xl bg-cyan-400 px-4 py-3 text-sm font-semibold text-slate-950 transition hover:bg-cyan-300 active:scale-[0.98]"
              >
                <Play size={16} fill="currentColor" />
                Save &amp; Connect
              </button>
              <button
                type="button"
                onClick={() => saveDraft(false)}
                className="rounded-xl border border-white/15 bg-white/5 px-4 py-3 text-sm font-medium text-slate-200 transition hover:bg-white/10 active:scale-[0.98]"
              >
                Save
              </button>
            </div>
          </div>
        </div>
      )}
    </div>
  )
}
