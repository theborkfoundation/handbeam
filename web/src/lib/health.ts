import { healthUrlFor } from './ws'

export interface HealthInfo {
  ok: boolean
  agent?: string
  version?: string
  protocol?: number
}

export interface HealthProbeResult {
  up: boolean
  info?: HealthInfo
  error?: string
}

const DEFAULT_TIMEOUT_MS = 4000

export async function probeServerHealth(
  serverUrl: string,
  options: { timeoutMs?: number; signal?: AbortSignal } = {},
): Promise<HealthProbeResult> {
  let url: string
  try {
    url = healthUrlFor(serverUrl)
  } catch {
    return { up: false, error: 'Invalid agent address' }
  }
  const controller = new AbortController()
  let timedOut = false
  const timeout = window.setTimeout(() => {
    timedOut = true
    controller.abort()
  }, options.timeoutMs ?? DEFAULT_TIMEOUT_MS)
  const onAbort = () => controller.abort()
  options.signal?.addEventListener('abort', onAbort, { once: true })

  try {
    const response = await fetch(url, {
      method: 'GET',
      cache: 'no-store',
      headers: { Accept: 'application/json' },
      signal: controller.signal,
    })
    if (!response.ok) {
      return { up: false, error: `Health check failed with HTTP ${response.status}` }
    }
    let payload: unknown
    try {
      payload = await response.json()
    } catch {
      return { up: false, error: 'Health endpoint returned invalid JSON' }
    }
    if (
      !payload ||
      typeof payload !== 'object' ||
      (payload as { ok?: unknown }).ok !== true
    ) {
      return { up: false, error: 'Health endpoint returned an unexpected response' }
    }
    const info = payload as HealthInfo
    if (info.agent !== undefined && info.agent !== 'handbeam') {
      return { up: false, error: 'Endpoint is not a Handbeam agent' }
    }
    return { up: true, info }
  } catch (error) {
    if (timedOut) {
      return { up: false, error: 'Health check timed out' }
    }
    if (options.signal?.aborted) {
      return { up: false, error: 'Health check cancelled' }
    }
    const detail = error instanceof Error ? error.message : String(error)
    return { up: false, error: `Could not reach ${url}${detail ? ` (${detail})` : ''}` }
  } finally {
    window.clearTimeout(timeout)
    options.signal?.removeEventListener('abort', onAbort)
  }
}
