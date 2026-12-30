function normalize(raw: string, allowWsSuffix: boolean): string {
  let value = raw.trim()
  if (!value) throw new Error('Agent address is required')
  if (value.startsWith('http://')) value = `ws://${value.slice('http://'.length)}`
  else if (value.startsWith('https://')) value = `wss://${value.slice('https://'.length)}`
  else if (!/^wss?:\/\//i.test(value)) value = `ws://${value}`

  let url: URL
  try {
    url = new URL(value)
  } catch {
    throw new Error('Enter a valid ws:// or wss:// address')
  }
  if (url.protocol !== 'ws:' && url.protocol !== 'wss:') {
    throw new Error('Agent address must use ws:// or wss://')
  }
  if (!url.hostname) throw new Error('Agent address needs a hostname')
  if (url.username || url.password) {
    throw new Error('Agent address must not include credentials')
  }
  if (url.search || url.hash) {
    throw new Error('Agent address must not include a query string or fragment')
  }

  let pathname = url.pathname.replace(/\/+$/, '')
  if (/\/ws$/i.test(pathname)) {
    if (!allowWsSuffix) {
      throw new Error('Enter the base address without the /ws suffix')
    }
    pathname = pathname.slice(0, -3)
  }
  return `${url.protocol}//${url.host}${pathname}`
}

export function normalizeServerUrl(raw: string): string {
  return normalize(raw, false)
}

export function migrateServerUrl(raw: string): string {
  try {
    return normalize(raw, true)
  } catch {
    return raw
  }
}

export function wsUrlFor(raw: string): string {
  return `${raw.replace(/\/+$/, '')}/ws`
}

export function healthUrlFor(raw: string): string {
  const url = new URL(raw)
  url.protocol = url.protocol === 'wss:' ? 'https:' : 'http:'
  const pathname = url.pathname.replace(/\/+$/, '')
  url.pathname = `${pathname}/healthz`
  url.search = ''
  url.hash = ''
  return url.toString()
}

export function displayServerUrl(raw: string): string {
  return raw
}
