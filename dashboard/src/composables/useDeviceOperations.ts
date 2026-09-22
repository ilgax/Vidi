import {onScopeDispose, toValue, watch, type MaybeRefOrGetter} from 'vue'
import api from '../api'
import {useWsStore} from '../stores/ws'
import {currentResourceKey, useScopedRefreshResource} from './useRefreshResource'
import {responseTimeAnchor} from './useServerBoundaryClock'

export interface DeviceOperation {
  protocol_version: 1
  operation_id: string
  kind: 'screen_time' | 'vpn_recovery' | 'dns_retry' | 'ios_inventory' | 'ios_status' | 'ios_profile_repair' | 'lock'
  device_id: string
  version: number
  state: string
  terminal: boolean
  evidence: string
  result_code?: string
  accepted_at: string | null
  updated_at: string
  expires_at: string | null
  desired_revision?: number
  snapshot?: {revision: string; captured_at: string}
}
const kinds = new Set(['screen_time', 'vpn_recovery', 'dns_retry', 'ios_inventory', 'ios_status', 'ios_profile_repair', 'lock'])
const states = new Set(['accepted', 'queued', 'waiting_for_device', 'device_received', 'verifying', 'verified', 'failed', 'rejected', 'unsupported', 'expired', 'superseded', 'cancelled', 'partial', 'responded_without_verification'])
const submissionStorageKey = (device: string, kind: DeviceOperation['kind']) => `vidi-operation:${JSON.stringify(currentResourceKey(kind, device))}`

/** A reload must resolve an ambiguous prior acceptance before refresh-on-open. */
export async function recoverDeviceOperationSubmission(device: string, kind: DeviceOperation['kind']) {
  const storageKey = submissionStorageKey(device, kind)
  let hint: {client_request_id?: string; operation_id?: string} | null = null
  try {hint = JSON.parse(sessionStorage.getItem(storageKey) ?? 'null')} catch {return null}
  if (!hint || hint.operation_id || !/^[0-9a-f-]{36}$/.test(hint.client_request_id ?? '')) return null
  if (document.hidden) throw new Error('Acceptance recovery deferred')
  const lookup = await api.get('/teacher/operations/lookup', {params: {client_request_id: hint.client_request_id}})
  if (storageKey !== submissionStorageKey(device, kind) || lookup.data?.data?.confirmed !== true) throw new Error('Operation acceptance remains unconfirmed')
  const operation = validateOperation(lookup.data.data.operation, device)
  if (operation.kind !== kind) throw new Error('Operation scope mismatch')
  try {sessionStorage.setItem(storageKey, JSON.stringify({...hint, operation_id: operation.operation_id}))} catch {}
  return {data: {data: null, meta: {operation, server_time: lookup.data.meta?.server_time}}}
}
export function validateOperation(value: unknown, device: string): DeviceOperation {
  const o = value as DeviceOperation
  if (!o || o.protocol_version !== 1 || !/^op_[0-9a-f]{32}$/.test(o.operation_id) || o.device_id !== device || !kinds.has(o.kind) || !states.has(o.state) || !Number.isSafeInteger(o.version) || o.version < 1 || typeof o.terminal !== 'boolean' || typeof o.evidence !== 'string' || !Number.isFinite(Date.parse(o.updated_at)) || (o.expires_at !== null && !Number.isFinite(Date.parse(o.expires_at))) || (o.snapshot && (typeof o.snapshot.revision !== 'string' || !Number.isFinite(Date.parse(o.snapshot.captured_at))))) throw new Error('Invalid operation status')
  return o
}
export function useDeviceOperations(target: MaybeRefOrGetter<string>) {
  // This closure is used only by the first shared consumer. At most one page
  // of version fences is retained; scope disposal drops the entire resource.
  const resource = useScopedRefreshResource(() => currentResourceKey('device-operations', toValue(target)), key => {
    const device = key.target!
    let previous = new Map<string, DeviceOperation>()
    return {
    async read(signal) {
      const response = await api.get(`/teacher/devices/${encodeURIComponent(device)}/operations`, {signal})
      const page = response.data?.data
      if (!page || !Array.isArray(page.active) || !Array.isArray(page.items) || page.active.length > 128 || page.items.length > 50 || typeof page.next_cursor !== 'string') throw new Error('Invalid operation page')
      const operations = new Map<string, DeviceOperation>()
      for (const raw of [...page.active, ...page.items]) {
        let operation = validateOperation(raw, device)
        const old = previous.get(operation.operation_id)
        if (old && (old.version > operation.version || old.version === operation.version && old.terminal)) operation = old
        operations.set(operation.operation_id, operation)
      }
      previous = operations
      return {operations: [...operations.values()], ...responseTimeAnchor(response)}
    },
    pending: page => page.operations.some(operation => !operation.terminal),
    observationIDs: page => page.operations.filter(operation => !operation.terminal).map(operation => operation.operation_id),
    observationMs: page => Math.max(0, ...page.operations.filter(o => !o.terminal).map(o => o.expires_at ? Date.parse(o.expires_at) - page.serverTime : 60_000)),
    passiveMs: 30_000,
  }})
  const ws = useWsStore()
  const refresh = () => resource.refresh()
  watch(() => toValue(target), device => {
    ws.off('operation_updated', refresh)
    if (device) ws.on('operation_updated', refresh, {device})
  }, {immediate: true, flush: 'sync'})
  ws.on('reconcile', refresh); ws.on('resync_required', refresh)
  onScopeDispose(() => {ws.off('operation_updated', refresh); ws.off('reconcile', refresh); ws.off('resync_required', refresh)})
  return resource
}

/** A new key belongs to one explicit action. Recovery only performs GETs. */
export async function submitDeviceOperation(device: string, kind: DeviceOperation['kind'], path: string, body?: unknown) {
  const key = crypto.randomUUID()
  const storageKey = submissionStorageKey(device, kind)
  const sameIdentity = () => storageKey === submissionStorageKey(device, kind)
  const remember = (id?: string) => {
    if (!sameIdentity()) return
    try {
      const keys = Object.keys(sessionStorage).filter(key => key.startsWith('vidi-operation:'))
      for (const old of keys.slice(0, Math.max(0, keys.length - 63))) sessionStorage.removeItem(old)
      sessionStorage.setItem(storageKey, JSON.stringify({client_request_id: key, ...(id ? {operation_id: id} : {})}))
    } catch { /* In-memory status recovery still works when browser storage is unavailable. */ }
  }
  remember()
  try {
    const response = await api.post(path, body, {headers: {'Idempotency-Key': key}})
    if (!sameIdentity()) throw new Error('Operation identity changed')
    const id = response.data?.meta?.operation?.operation_id
    if (typeof id !== 'string' || !/^op_[0-9a-f]{32}$/.test(id)) throw new Error('Operation acceptance unconfirmed')
    remember(id)
    return response
  } catch (cause) {
    if (!sameIdentity()) throw cause
    // A successful status read must not erase uncertainty about this POST.
    const lookup = await api.get('/teacher/operations/lookup', {params: {client_request_id: key}}).catch(() => null)
    if (sameIdentity() && lookup?.data?.data?.confirmed === true) {
      if (lookup.data.data.operation === null && lookup.data.data.kind === kind && lookup.data.data.result_code === 'no_change') {
        try {sessionStorage.removeItem(storageKey)} catch {}
        return {data: {data: null, meta: {operation: null, server_time: lookup.data.meta?.server_time}}}
      }
      const operation = validateOperation(lookup.data.data.operation, device)
      if (operation.kind !== kind) throw cause
      remember(operation.operation_id)
      return {data: {data: null, meta: {operation, server_time: lookup.data.meta?.server_time}}}
    }
    throw cause
  }
}
