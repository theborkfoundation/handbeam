const codeClass = 'rounded bg-neutral-900 px-1 py-0.5 font-mono text-xs text-neutral-300'

export function HelpPage() {
  return (
    <div className="space-y-10">
      <title>Help - Handbeam</title>
      <h1 className="text-3xl font-semibold tracking-tight sm:text-4xl">Help</h1>

      <section className="space-y-3 border-t border-neutral-800 pt-6">
        <h2 className="font-mono text-xs uppercase tracking-[0.18em] text-neutral-500">Connecting</h2>
        <div className="max-w-xl space-y-3 text-sm leading-relaxed text-neutral-400">
          <p>
            Each server entry stores the agent address and pre-shared key. Enter the address of the
            agent&apos;s WebSocket endpoint, for example{' '}
            <code className={codeClass}>wss://handbeam.example.com/ws</code>. A bare host gets{' '}
            <code className={codeClass}>/ws</code>; <code className={codeClass}>https://</code>{' '}
            becomes <code className={codeClass}>wss://</code>.
          </p>
          <p>
            Agents expose <code className={codeClass}>/ws</code> for streaming and{' '}
            <code className={codeClass}>/healthz</code> for status checks. They serve plain{' '}
            <code className={codeClass}>ws://</code> and should sit behind a TLS reverse proxy so
            the viewer connects with <code className={codeClass}>wss://</code>.
          </p>
        </div>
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
