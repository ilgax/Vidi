/**
 * Canonical Vidi origin resolution.
 *
 * Vidi infrastructure identity is the canonical Vidi origin, never the
 * personalized teacher hostname. Production builds inject an explicit HTTPS
 * origin via VITE_VIDI_ORIGIN. Local development without that variable keeps
 * the same-origin Vite proxy workflow.
 */

function configuredVidiOriginValue(): string {
  return (import.meta.env.VITE_VIDI_ORIGIN || '').trim()
}

export function configuredVidiOrigin(): string | null {
  const raw = configuredVidiOriginValue()
  if (!raw) return null
  let url: URL
  try {
    url = new URL(raw)
  } catch {
    throw new Error('VITE_VIDI_ORIGIN must be an explicit HTTPS origin')
  }
  if (
    url.protocol !== 'https:' ||
    url.username ||
    url.password ||
    url.search ||
    url.hash ||
    (url.pathname !== '' && url.pathname !== '/')
  ) {
    throw new Error('VITE_VIDI_ORIGIN must be an explicit HTTPS origin')
  }
  return url.origin
}

/** Canonical public origin, falling back to the current origin in local dev. */
export function vidiOrigin(): string {
  return configuredVidiOrigin() ?? window.location.origin
}

/** API base for the normal Vidi dashboard client. */
export function vidiApiBaseUrl(): string {
  const origin = configuredVidiOrigin()
  return origin ? `${origin}/api` : '/api'
}

/** Canonical browser WebSocket endpoint. */
export function vidiWsUrl(): string {
  return `${vidiOrigin().replace(/^http/, 'ws')}/api/ws`
}

/** Canonical public URL for generated links. */
export function vidiPublicUrl(path: string): string {
  const suffix = path.startsWith('/') ? path : `/${path}`
  return `${vidiOrigin()}${suffix}`
}