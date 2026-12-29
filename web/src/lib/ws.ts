export function normalizeServerUrl(raw: string): string {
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
  if (!url.pathname || url.pathname === '/') url.pathname = '/ws'
  return url.toString()
}

export function displayServerUrl(raw: string): string {
  try {
    const url = new URL(raw)
    return `${url.protocol}//${url.host}${url.pathname === '/ws' ? '' : url.pathname}`
  } catch {
    return raw
  }
}
