import { Eye, EyeOff, Pencil, Plus, Play, Trash2, X } from 'lucide-react'
import { useEffect, useMemo, useRef, useState } from 'react'
import {
  Link,
  NavLink,
  Redirect,
  Route,
  Switch,
  useHistory,
  useLocation,
  useRouteMatch,
} from 'react-router-dom'
import { HelpPage } from './components/HelpPage'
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

const inputClass =
  'w-full rounded-md border border-neutral-800 bg-neutral-950 px-3 py-2 text-sm text-neutral-100 outline-none transition placeholder:text-neutral-600 focus:border-neutral-600 focus:ring-1 focus:ring-neutral-700'

const labelClass = 'mb-1.5 block font-mono text-[11px] uppercase tracking-[0.14em] text-neutral-500'

export default function App() {
  const location = useLocation()
  const history = useHistory()
  const serverMatch = useRouteMatch<{ id: string }>({ path: '/servers/:id', exact: true })
  const [servers, setServers] = useState<ServerEntry[]>(() => loadServers())
  const [lastServerId, setLastServerId] = useState<string | null>(() => loadLastServerId())
  const [modalOpen, setModalOpen] = useState(false)
  const [editingId, setEditingId] = useState<string | null>(null)
  const [draft, setDraft] = useState<Draft>({ name: '', url: '', psk: '' })
  const [showKey, setShowKey] = useState(false)
  const [formError, setFormError] = useState('')
  const dialogRef = useRef<HTMLFormElement>(null)

  const sortedServers = useMemo(() => servers, [servers])
  const modalVisible = modalOpen && location.pathname === '/'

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

  useEffect(() => {
    if (!modalVisible) return
    const dialog = dialogRef.current
    if (!dialog) return

    const previousFocus = document.activeElement instanceof HTMLElement ? document.activeElement : null
    const focusableSelector =
      'a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])'
    const getFocusable = () =>
      Array.from(dialog.querySelectorAll<HTMLElement>(focusableSelector)).filter(
        (el) => el.getClientRects().length > 0,
      )

    const initialFocus = dialog.querySelector<HTMLInputElement>('input') ?? getFocusable()[0]
    initialFocus?.focus()

    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        event.preventDefault()
        closeModal()
        return
      }
      if (event.key !== 'Tab') return

      const focusable = getFocusable()
      if (focusable.length === 0) {
        event.preventDefault()
        return
      }
      const first = focusable[0]
      const last = focusable[focusable.length - 1]
      const active = document.activeElement

      if (event.shiftKey) {
        if (active === first || !dialog.contains(active)) {
          event.preventDefault()
          last.focus()
        }
      } else if (active === last || !dialog.contains(active)) {
        event.preventDefault()
        first.focus()
      }
    }

    document.addEventListener('keydown', handleKeyDown)
    return () => {
      document.removeEventListener('keydown', handleKeyDown)
      if (previousFocus && previousFocus.isConnected) previousFocus.focus()
    }
  }, [modalVisible])

  const connect = (server: ServerEntry) => {
    setLastServerId(server.id)
    saveLastServerId(server.id)
    history.push(`/servers/${server.id}`)
  }

  const saveDraft = (connectAfter: boolean) => {
    let normalizedUrl: string
    try {
      normalizedUrl = normalizeServerUrl(draft.url)
    } catch (error) {
      setFormError(error instanceof Error ? error.message : 'Invalid agent address')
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

  if (serverMatch) {
    const server = servers.find((entry) => entry.id === serverMatch.params.id)
    if (!server) return <Redirect to="/" />
    return <StreamView server={server} onBack={() => history.push('/')} />
  }

  return (
    <div className="safe-top flex min-h-dvh flex-col bg-neutral-950 text-neutral-100">
      <title>Handbeam</title>
      <header className="h-[53px] border-b border-neutral-800">
        <div className="page-x mx-auto flex h-full w-full max-w-3xl items-center justify-between">
          <Link to="/" className="text-sm font-semibold tracking-tight text-white">
            Handbeam
          </Link>
          <nav className="flex items-center gap-5 text-sm">
            <NavLink
              to="/help"
              className="text-neutral-400 transition hover:text-white"
              activeClassName="text-white"
            >
              Help
            </NavLink>
          </nav>
        </div>
      </header>

      <main className="page-x mx-auto w-full max-w-3xl flex-1 py-12">
        <Switch>
          <Route exact path="/">
            <div className="space-y-10">
            <section className="space-y-3">
              <h1 className="text-3xl font-semibold tracking-tight sm:text-4xl">Servers</h1>
              <p className="max-w-xl text-neutral-400">
                Saved Handbeam agents, reachable over wss:// through your reverse proxy.
              </p>
            </section>

            {sortedServers.length === 0 ? (
              <section className="rounded-lg border border-neutral-800 px-6 py-12 text-center">
                <h2 className="text-base font-medium text-neutral-100">No servers yet</h2>
                <p className="mx-auto mt-1.5 max-w-sm text-sm text-neutral-400">
                  Add the address of a Handbeam agent to get started.
                </p>
                <button
                  type="button"
                  onClick={openAdd}
                  className="mt-5 inline-flex items-center gap-1.5 rounded-md bg-white px-3.5 py-2 text-sm font-medium text-neutral-950 transition hover:bg-neutral-200 active:scale-[0.98]"
                >
                  <Plus size={15} />
                  Add server
                </button>
              </section>
            ) : (
              <section className="space-y-4">
                <div className="flex items-center justify-between border-b border-neutral-800 pb-3">
                  <h2 className="font-mono text-xs uppercase tracking-[0.18em] text-neutral-500">
                    Saved
                  </h2>
                  <button
                    type="button"
                    onClick={openAdd}
                    className="flex items-center gap-1 text-sm text-neutral-400 transition hover:text-white"
                  >
                    <Plus size={14} />
                    Add server
                  </button>
                </div>

                <ul className="divide-y divide-neutral-800 border-b border-neutral-800">
                  {sortedServers.map((server) => (
                    <li key={server.id} className="flex items-center justify-between gap-4 py-4">
                      <div className="min-w-0">
                        <div className="flex items-center gap-2">
                          <h3 className="truncate text-sm font-medium text-neutral-100">
                            {server.name}
                          </h3>
                          {lastServerId === server.id && (
                            <span className="shrink-0 font-mono text-[10px] uppercase tracking-[0.12em] text-neutral-600">
                              last
                            </span>
                          )}
                        </div>
                        <p className="mt-0.5 truncate font-mono text-xs text-neutral-500">
                          {displayServerUrl(server.url)}
                        </p>
                      </div>

                      <div className="flex shrink-0 items-center gap-1">
                        <button
                          type="button"
                          onClick={() => connect(server)}
                          className="inline-flex items-center gap-1.5 rounded-md border border-neutral-700 px-3 py-1.5 text-xs font-medium text-neutral-200 transition hover:border-neutral-500 hover:text-white active:scale-[0.98]"
                        >
                          <Play size={12} fill="currentColor" />
                          Connect
                        </button>
                        <button
                          type="button"
                          aria-label={`Edit ${server.name}`}
                          title="Edit"
                          onClick={() => openEdit(server)}
                          className="flex h-8 w-8 items-center justify-center rounded-md text-neutral-500 transition hover:bg-neutral-900 hover:text-neutral-200 active:scale-95"
                        >
                          <Pencil size={14} />
                        </button>
                        <button
                          type="button"
                          aria-label={`Delete ${server.name}`}
                          title="Delete"
                          onClick={() => remove(server)}
                          className="flex h-8 w-8 items-center justify-center rounded-md text-neutral-500 transition hover:bg-neutral-900 hover:text-rose-400 active:scale-95"
                        >
                          <Trash2 size={14} />
                        </button>
                      </div>
                    </li>
                  ))}
                </ul>
              </section>
            )}
            </div>
          </Route>
          <Route path="/help">
            <HelpPage />
          </Route>
          <Redirect to="/" />
        </Switch>
      </main>

      {modalVisible && (
        <div
          className="fixed inset-0 z-50 flex items-end justify-center bg-black/70 sm:items-center sm:p-4"
          onMouseDown={(e) => {
            if (e.target === e.currentTarget) closeModal()
          }}
        >
          <form
            ref={dialogRef}
            role="dialog"
            aria-modal="true"
            aria-labelledby="server-form-title"
            className="sheet-bottom w-full max-w-md rounded-t-xl border border-neutral-800 bg-neutral-900 p-5 shadow-2xl sm:rounded-xl sm:p-6"
            onSubmit={(e) => {
              e.preventDefault()
              saveDraft(true)
            }}
          >
            <div className="mb-5 flex items-center justify-between">
              <h2 id="server-form-title" className="text-base font-semibold text-white">
                {editingId ? 'Edit server' : 'Add server'}
              </h2>
              <button
                type="button"
                aria-label="Close"
                onClick={closeModal}
                className="flex h-8 w-8 items-center justify-center rounded-md text-neutral-500 transition hover:bg-neutral-800 hover:text-neutral-200"
              >
                <X size={16} />
              </button>
            </div>

            <div className="space-y-4">
              <label className="block">
                <span className={labelClass}>Name</span>
                <input
                  value={draft.name}
                  onChange={(e) => setDraft({ ...draft, name: e.target.value })}
                  placeholder="My handheld"
                  autoComplete="off"
                  className={inputClass}
                />
              </label>

              <label className="block">
                <span className={labelClass}>Agent address</span>
                <input
                  value={draft.url}
                  onChange={(e) => setDraft({ ...draft, url: e.target.value })}
                  placeholder="wss://handbeam.example.com/ws"
                  autoCapitalize="none"
                  autoCorrect="off"
                  spellCheck={false}
                  inputMode="url"
                  className={`${inputClass} font-mono`}
                />
              </label>

              <label className="block">
                <span className={labelClass}>Pre-shared key</span>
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
                    className={`${inputClass} pr-10 font-mono`}
                  />
                  <button
                    type="button"
                    aria-label={showKey ? 'Hide key' : 'Show key'}
                    onClick={() => setShowKey((value) => !value)}
                    className="absolute right-1 top-1/2 flex h-8 w-8 -translate-y-1/2 items-center justify-center rounded text-neutral-500 transition hover:bg-neutral-800 hover:text-neutral-200"
                  >
                    {showKey ? <EyeOff size={15} /> : <Eye size={15} />}
                  </button>
                </div>
              </label>

              {formError && (
                <p className="rounded-md border border-rose-900/50 bg-rose-950/30 px-3 py-2 text-xs text-rose-300">
                  {formError}
                </p>
              )}
            </div>

            <div className="mt-5 flex flex-col gap-2 sm:flex-row sm:justify-end">
              <button
                type="button"
                onClick={() => saveDraft(false)}
                className="rounded-md border border-neutral-800 px-4 py-2 text-sm text-neutral-300 transition hover:bg-neutral-800 hover:text-white active:scale-[0.98]"
              >
                Save
              </button>
              <button
                type="submit"
                className="inline-flex items-center justify-center gap-1.5 rounded-md bg-white px-4 py-2 text-sm font-medium text-neutral-950 transition hover:bg-neutral-200 active:scale-[0.98]"
              >
                <Play size={13} fill="currentColor" />
                Save &amp; Connect
              </button>
            </div>
          </form>
        </div>
      )}
    </div>
  )
}
