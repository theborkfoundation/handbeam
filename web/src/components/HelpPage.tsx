const codeClass = 'rounded bg-neutral-900 px-1 py-0.5 font-mono text-xs text-neutral-300'

function Kbd({ children }: { children: string }) {
  return (
    <kbd className="rounded border border-neutral-800 bg-neutral-900 px-1.5 py-0.5 font-mono text-[11px] text-neutral-300">
      {children}
    </kbd>
  )
}

const KEY_ROWS: { action: string; keys: string[]; note?: string }[] = [
  { action: 'D-pad', keys: ['W', 'A', 'S', 'D'], note: 'or arrow keys' },
  { action: 'A', keys: ['Z', 'J', 'Space'] },
  { action: 'B', keys: ['X', 'K'] },
  { action: 'X', keys: ['C', 'L'] },
  { action: 'Y', keys: ['V', 'I'] },
  { action: 'L1', keys: ['Q'] },
  { action: 'R1', keys: ['E'] },
  { action: 'L2', keys: ['U'] },
  { action: 'R2', keys: ['O'] },
  { action: 'Start', keys: ['Enter'] },
  { action: 'Select', keys: ['Backspace'] },
  { action: 'Fn', keys: ['M'] },
]

export function HelpPage() {
  return (
    <div className="space-y-10">
      <title>Help - Handbeam</title>
      <h1 className="text-3xl font-semibold tracking-tight sm:text-4xl">Help</h1>

      <section className="space-y-3 border-t border-neutral-800 pt-6">
        <h2 className="font-mono text-xs uppercase tracking-[0.18em] text-neutral-500">Connecting</h2>
        <div className="max-w-xl space-y-3 text-sm leading-relaxed text-neutral-400">
          <p>
            Each server entry stores the agent&apos;s base address and pre-shared key. Enter the
            base address without <code className={codeClass}>/ws</code>, for example{' '}
            <code className={codeClass}>wss://handbeam.example.com</code> or{' '}
            <code className={codeClass}>https://handbeam.example.com</code>.{' '}
            <code className={codeClass}>https://</code> becomes{' '}
            <code className={codeClass}>wss://</code> when stored, and{' '}
            <code className={codeClass}>http://</code> becomes{' '}
            <code className={codeClass}>ws://</code>.
          </p>
          <p>
            The viewer derives <code className={codeClass}>/ws</code> for streaming and{' '}
            <code className={codeClass}>/healthz</code> for health checks. The server list probes{' '}
            <code className={codeClass}>/healthz</code> to show whether each agent is up, and
            saving a server verifies that endpoint is reachable. Agents serve plain{' '}
            <code className={codeClass}>ws://</code> and should sit behind a TLS reverse proxy
            that exposes both paths so the viewer connects with{' '}
            <code className={codeClass}>wss://</code> and <code className={codeClass}>https://</code>
            .
          </p>
        </div>
      </section>

      <section className="space-y-3 border-t border-neutral-800 pt-6">
        <h2 className="font-mono text-xs uppercase tracking-[0.18em] text-neutral-500">Keyboard</h2>
        <p className="max-w-xl text-sm leading-relaxed text-neutral-400">
          When the viewer is focused, these browser key events are forwarded to the virtual
          gamepad.
        </p>
        <dl className="max-w-xl divide-y divide-neutral-800 border-y border-neutral-800 text-sm">
          {KEY_ROWS.map(({ action, keys, note }) => (
            <div key={action} className="flex items-baseline justify-between gap-4 py-2.5">
              <dt className="shrink-0 text-neutral-300">{action}</dt>
              <dd className="flex flex-wrap items-center justify-end gap-1 font-mono text-xs text-neutral-500">
                {keys.map((key) => (
                  <Kbd key={key}>{key}</Kbd>
                ))}
                {note && <span className="ml-1 font-sans text-neutral-500">{note}</span>}
              </dd>
            </div>
          ))}
        </dl>
      </section>

      <section className="space-y-3 border-t border-neutral-800 pt-6">
        <h2 className="font-mono text-xs uppercase tracking-[0.18em] text-neutral-500">
          Install as an app
        </h2>
        <p className="max-w-xl text-sm leading-relaxed text-neutral-400">
          Handbeam is an installable PWA. Use your browser&apos;s Add to Home Screen option to
          launch it as a standalone app.
        </p>
      </section>
    </div>
  )
}
