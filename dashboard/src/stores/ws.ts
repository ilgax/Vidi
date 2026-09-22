import {defineStore} from 'pinia'
import {onScopeDispose, ref} from 'vue'
import {vidiWsUrl} from '../vidiOrigin'
import {invalidateRefreshScope} from '../composables/useRefreshResource'
import {retainRecoveryIdentity} from '../composables/operationRecoveryHints'
import {storedTeacherImpersonationId} from '../impersonation'

type MessageHandler = (data: unknown) => void
export type SubscriptionTopic = 'dns_log' | 'dns_statistics' | 'screen_time_result' | 'device_health' | 'android_user_switch' | 'operation_updated' | 'browsing_activity'
export type ResourceScope = {authorized: true} | {device: string} | {student: string}
export interface SubscriptionDescriptor {topic: SubscriptionTopic; scope: ResourceScope}
const topics = new Set<string>(['dns_log', 'dns_statistics', 'screen_time_result', 'device_health', 'android_user_switch', 'operation_updated', 'browsing_activity'])
export function normalizeDnsEvents(data: unknown, batch = false): Record<string, unknown>[] {
  const rows = batch ? data : [data]
  if (!Array.isArray(rows) || rows.length > 50) return []
  return rows.filter((row): row is Record<string, unknown> => !!row && typeof row === 'object' && Number.isSafeInteger(row.id) && typeof row.device_id === 'string' && typeof row.domain === 'string' && typeof row.queried_at === 'string' && Number.isFinite(Date.parse(row.queried_at)) && typeof row.blocked === 'boolean')
}
export const useWsStore = defineStore('ws', () => {
  const status = ref<'disconnected' | 'connecting' | 'connected'>('disconnected')
  const pendingCount = ref(0)
  const protocolVersion = ref<1 | 2>(1)
  const subscriptionState = ref<'pending' | 'active' | 'degraded'>('pending')
  let ws: WebSocket | null = null
  let reconnectTimer: ReturnType<typeof setTimeout> | null = null
  let subscriptionTimer: ReturnType<typeof setTimeout> | null = null
  let currentToken: string | null = null
  let currentTeacher: string | null = null
  let epoch = 0
  let generation = 0
  let acknowledged = 0
  let pending: {generation: number; descriptors: SubscriptionDescriptor[]} | null = null
  let accepted: SubscriptionDescriptor[] = []
  let acknowledgementTimer: ReturnType<typeof setTimeout> | null = null
  let recoveryAttempts = 0
  let reconnectDelay = 3000
  const handlers = new Map<string, Set<MessageHandler>>()
  const references = new Map<string, {descriptor: SubscriptionDescriptor; count: number}>()
  const listeners = new Map<string, Map<MessageHandler, () => void>>()
  const hidden = () => typeof document !== 'undefined' && document.hidden
  function emit(type: string, data: unknown): void { handlers.get(type)?.forEach(fn => fn(data)) }
  function clearTimers() {
    if (reconnectTimer !== null) clearTimeout(reconnectTimer)
    if (subscriptionTimer !== null) clearTimeout(subscriptionTimer)
    if (acknowledgementTimer !== null) clearTimeout(acknowledgementTimer)
    acknowledgementTimer = null
    reconnectTimer = subscriptionTimer = null
  }
  function sendSubscriptions() {
    subscriptionTimer = null
    if (status.value !== 'connected' || protocolVersion.value !== 2 || !ws) return
    if (acknowledgementTimer !== null) clearTimeout(acknowledgementTimer)
    pending = {generation: ++generation, descriptors: hidden() ? [] : [...references.values()].map(v => v.descriptor)}
    subscriptionState.value = 'pending'
    ws.send(JSON.stringify({type: 'subscriptions_set', generation: pending.generation, subscriptions: pending.descriptors}))
    const sentGeneration = pending.generation
    acknowledgementTimer = setTimeout(() => {
      acknowledgementTimer = null
      if (pending?.generation === sentGeneration) recoverSubscriptions()
    }, 5000)
  }
  function recoverSubscriptions() {
    if (acknowledgementTimer !== null) clearTimeout(acknowledgementTimer)
    acknowledgementTimer = null
    pending = null; subscriptionState.value = 'degraded'
    emit('resync_required', {reason: 'subscription_unconfirmed'})
    // Reuse the desired set without probing rejected resources or partially
    // installing it. A fresh connection reauthorizes after bounded retries.
    if (subscriptionTimer !== null) clearTimeout(subscriptionTimer)
    subscriptionTimer = null
    if (++recoveryAttempts > 3) { ws?.close(); return }
    subscriptionTimer = setTimeout(sendSubscriptions, 1000 * 2 ** (recoveryAttempts - 1))
  }
  function acceptedStreamIsDesired() {
    return !hidden() && accepted.every(descriptor => references.has(JSON.stringify(descriptor)))
  }
  function scheduleSubscriptions() {
    if (subscriptionTimer === null) subscriptionTimer = setTimeout(sendSubscriptions, 250)
  }
  function subscribe(descriptor: SubscriptionDescriptor): () => void {
    const key = JSON.stringify(descriptor)
    const previous = references.get(key)
    const subscription = previous ?? {descriptor, count: 1}
    if (previous) previous.count++
    else {
      if (references.size >= 32) throw new Error('Too many realtime resource scopes')
      references.set(key, subscription); scheduleSubscriptions()
    }
    let disposed = false
    return () => {
      if (disposed) return
      disposed = true
      const entry = references.get(key)
      if (entry === subscription && --entry.count === 0) { references.delete(key); scheduleSubscriptions() }
    }
  }
  function openSocket(token: string, teacher: string | null) {
    const localEpoch = ++epoch
    status.value = 'connecting'
    const socket = new WebSocket(vidiWsUrl())
    ws = socket
    const current = () => epoch === localEpoch && ws === socket
    socket.onopen = () => {
      if (current()) socket.send(JSON.stringify({type: 'auth', token, protocol_version: 2, ...(teacher ? {impersonate_id: teacher} : {})}))
    }
    socket.onmessage = event => {
      if (!current()) return
      try {
        const msg = JSON.parse(event.data)
        if (msg.type === 'auth_ok') {
          protocolVersion.value = msg.protocol_version === 2 ? 2 : 1
          status.value = 'connected'; reconnectDelay = 3000; generation = acknowledged = 0
          accepted = []; pending = null; recoveryAttempts = 0
          if (protocolVersion.value === 2) sendSubscriptions()
          else { subscriptionState.value = 'active'; emit('reconcile', {reason: 'legacy_reconnect'}) }
          return
        }
        if (msg.type === 'subscriptions_ack') {
          if (!pending) return
          if (msg.data?.generation === pending.generation && msg.data?.accepted === true) {
            acknowledged = pending.generation; accepted = pending.descriptors; pending = null
            if (acknowledgementTimer !== null) clearTimeout(acknowledgementTimer)
            acknowledgementTimer = null; recoveryAttempts = 0; subscriptionState.value = 'active'
            if (!hidden()) emit('reconcile', {reason: 'subscriptions'})
          } else if (msg.data?.accepted === false && (msg.data?.generation === pending.generation || msg.data?.generation === 0)) recoverSubscriptions()
          return
        }
        if (msg.generation !== undefined && (msg.generation !== acknowledged || !acceptedStreamIsDesired())) return
        if (msg.type === 'dns_log' || msg.type === 'dns_logs_batch') {
          if (hidden()) return
          for (const row of normalizeDnsEvents(msg.data, msg.type === 'dns_logs_batch')) {
            pendingCount.value = Math.min(99, pendingCount.value + 1); emit('dns_log', row)
          }
        } else if (msg.type === 'resource_invalidated' && topics.has(msg.data?.resource)) emit(msg.data.resource, msg.data)
        else if (typeof msg.type === 'string' && msg.data !== undefined) emit(msg.type, msg.data)
      } catch { /* Invalid frames cannot update consumers. */ }
    }
    socket.onclose = () => {
      if (!current()) return
      clearTimers(); pending = null; accepted = []; subscriptionState.value = 'degraded'
      status.value = 'disconnected'; acknowledged = 0
      const delay = reconnectDelay; reconnectDelay = Math.min(reconnectDelay * 2, 60000)
      reconnectTimer = setTimeout(() => { reconnectTimer = null; if (current() && currentToken) openSocket(currentToken, currentTeacher) }, delay)
    }
    socket.onerror = () => { if (current()) socket.close() }
  }
  function disconnect() {
    ++epoch; currentToken = null; currentTeacher = null; clearTimers()
    references.clear()
    ws?.close(); ws = null; status.value = 'disconnected'; acknowledged = 0; pendingCount.value = 0
    accepted = []; pending = null; subscriptionState.value = 'pending'
    invalidateRefreshScope(); emit('scope_changed', {})
  }
  function sessionIdentity(token: string | null): string | null {
    if (!token) return null
    try { const claims = JSON.parse(atob(token.split('.')[1]!.replace(/-/g, '+').replace(/_/g, '/'))); return `${claims.sub}:${claims.ver}` } catch { return token }
  }
  function connect(token: string) {
    const teacher = storedTeacherImpersonationId()
    if (currentToken === token && currentTeacher === teacher && ws && ws.readyState < 2) return
    const coldStart = currentToken === null
    const changed = currentTeacher !== teacher || sessionIdentity(currentToken) !== sessionIdentity(token)
    if (changed && currentToken !== null) references.clear()
    ++epoch; clearTimers(); ws?.close(); ws = null
    currentToken = token; currentTeacher = teacher; reconnectDelay = 3000
    if (changed) {
      // A new document has no in-memory resources, but may have an unresolved
      // same-session acceptance. Its stable context is checked before recovery.
      invalidateRefreshScope(coldStart)
      retainRecoveryIdentity(token, teacher)
      pendingCount.value = 0; emit('scope_changed', {})
    }
    openSocket(token, teacher)
  }
  function on(type: string, handler: MessageHandler, scope: ResourceScope = {authorized: true}): void {
    if (!handlers.has(type)) handlers.set(type, new Set())
    if (handlers.get(type)!.has(handler)) return
    handlers.get(type)!.add(handler)
    if (topics.has(type)) {
      if (!listeners.has(type)) listeners.set(type, new Map())
      listeners.get(type)!.set(handler, subscribe({topic: type as SubscriptionTopic, scope}))
    }
  }
  function off(type: string, handler: MessageHandler): void {
    handlers.get(type)?.delete(handler); listeners.get(type)?.get(handler)?.(); listeners.get(type)?.delete(handler)
  }
  function visibilityChanged() {
    if (protocolVersion.value === 2) sendSubscriptions()
    else if (!hidden()) emit('reconcile', {reason: 'visibility'})
  }
  if (typeof document !== 'undefined') document.addEventListener('visibilitychange', visibilityChanged)
  onScopeDispose(() => { disconnect(); if (typeof document !== 'undefined') document.removeEventListener('visibilitychange', visibilityChanged) })
  function resetPendingCount() { pendingCount.value = 0 }
  return {status, pendingCount, protocolVersion, subscriptionState, connect, disconnect, on, off, subscribe, resetPendingCount}
})
