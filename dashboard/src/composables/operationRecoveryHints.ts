import {storedTeacherImpersonationId} from '../impersonation'

const prefix = 'vidi-operation:'
const receiptLifetime = 24 * 60 * 60 * 1000
const uuid = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i
let epoch = 0
export const recoveryHintEpoch = () => epoch

/** Correlation namespace only. Claims do not authorize a lookup or a resource. */
export function recoveryIdentity(token?: string | null, teacher?: string | null): string | null {
  try {
    const raw = token === undefined ? localStorage.getItem('token') : token
    if (!raw) return null
    const claims = JSON.parse(atob(raw.split('.')[1]!.replace(/-/g, '+').replace(/_/g, '/')))
    if (typeof claims.sub !== 'string' || !uuid.test(claims.sub) || !Number.isSafeInteger(claims.ver) || claims.ver < 0) return null
    const effective = teacher === undefined ? storedTeacherImpersonationId() : teacher
    if (effective !== null && !uuid.test(effective)) return null
    return JSON.stringify([claims.sub, claims.ver, effective ?? 'self'])
  } catch { return null } // Never fall back to persisting a JWT.
}
export function submissionStorageKey(device: string, kind: string): string | null {
  const identity = recoveryIdentity()
  return identity ? `${prefix}v2:${JSON.stringify([identity, device, kind])}` : null
}
export interface RecoveryHint {version: 2; client_request_id: string; created_at: number; expires_at: number; operation_id?: string}
export function clearRecoveryHints(preserve = false) {
  epoch++ // Also fences late responses during in-memory ownership invalidation.
  if (preserve) return
  try {for (const key of Object.keys(sessionStorage)) if (key.startsWith(prefix)) sessionStorage.removeItem(key)} catch { /* Storage is optional. */ }
}
export function retainRecoveryIdentity(token: string, teacher: string | null) {
  const identity = recoveryIdentity(token, teacher)
  try {
    for (const key of Object.keys(sessionStorage)) {
      if (!key.startsWith(prefix)) continue
      let context: unknown
      try {context = key.startsWith(`${prefix}v2:`) ? JSON.parse(key.slice(`${prefix}v2:`.length))[0] : null} catch {context = null}
      if (!identity || context !== identity) sessionStorage.removeItem(key)
    }
  } catch { /* Storage is optional. */ }
}
export function removeRecoveryHint(key: string | null) {
  try {if (key) sessionStorage.removeItem(key)} catch { /* Storage is optional. */ }
}
export function readRecoveryHint(key: string | null): RecoveryHint | null {
  if (!key) return null
  let value: RecoveryHint
  try {const raw = sessionStorage.getItem(key); if (!raw) return null; value = JSON.parse(raw)} catch {removeRecoveryHint(key); return null}
  if (!value || value.version !== 2 || !uuid.test(value.client_request_id) || !Number.isFinite(value.created_at) || !Number.isFinite(value.expires_at) || value.expires_at - value.created_at !== receiptLifetime || (value.operation_id !== undefined && !/^op_[0-9a-f]{32}$/.test(value.operation_id))) {removeRecoveryHint(key); return null}
  if (Date.now() < value.created_at || Date.now() >= value.expires_at) {
    removeRecoveryHint(key)
    // A previously confirmed action is no longer an unresolved intent. Its
    // expired hint must not disable ordinary refresh-on-open.
    if (value.operation_id) return null
    // This visit must not interpret expired correlation as rejected acceptance.
    throw new Error('Acceptance receipt window ended; explicit action required')
  }
  return value
}
export function newRecoveryHint(client_request_id: string): RecoveryHint {
  const created_at = Date.now()
  return {version: 2, client_request_id, created_at, expires_at: created_at + receiptLifetime}
}
export function writeRecoveryHint(key: string | null, value: RecoveryHint) {
  if (!key) return
  try {
    const keys = Object.keys(sessionStorage).filter(key => key.startsWith(prefix))
    for (const old of keys.filter(old => old !== key).slice(0, Math.max(0, keys.length - (keys.includes(key) ? 64 : 63)))) sessionStorage.removeItem(old)
    sessionStorage.setItem(key, JSON.stringify(value))
  } catch { /* Correlation can still be recovered in memory when storage is unavailable. */ }
}
