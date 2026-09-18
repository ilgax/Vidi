/**
 * WebAuthn relying-party origin resolution.
 *
 * Passkeys are domain-bound: the configured RP origin is where existing
 * credentials can be used. Production builds inject VITE_PASSKEY_ORIGIN; when
 * it is absent (local development) ceremonies remain same-origin.
 */

export function configuredPasskeyOrigin(): string | null {
  const raw = (import.meta.env.VITE_PASSKEY_ORIGIN || '').trim()
  if (!raw) return null
  let url: URL
  try {
    url = new URL(raw)
  } catch {
    throw new Error('VITE_PASSKEY_ORIGIN must be an explicit origin')
  }
  if (
    (url.protocol !== 'https:' && url.protocol !== 'http:') ||
    url.username ||
    url.password ||
    url.search ||
    url.hash ||
    (url.pathname !== '' && url.pathname !== '/')
  ) {
    throw new Error('VITE_PASSKEY_ORIGIN must be an explicit origin')
  }
  return url.origin
}

/** Configured passkey origin, or the current origin in local development. */
export function passkeyOrigin(): string {
  return configuredPasskeyOrigin() ?? window.location.origin
}

export function passkeyHost(): string {
  try {
    return new URL(passkeyOrigin()).hostname
  } catch {
    return window.location.hostname
  }
}

/** True when the configured passkey ceremony can run on this page origin. */
export function isPasskeyOriginCurrent(): boolean {
  const origin = configuredPasskeyOrigin()
  return origin === null || origin === window.location.origin
}

/** Equivalent login page on the configured passkey origin ('' when unset). */
export function passkeyLoginUrl(): string {
  const origin = configuredPasskeyOrigin()
  return origin ? `${origin}/login` : ''
}

/** Account page on the configured passkey origin ('' when unset). */
export function passkeyAccountUrl(): string {
  const origin = configuredPasskeyOrigin()
  return origin ? `${origin}/account` : ''
}