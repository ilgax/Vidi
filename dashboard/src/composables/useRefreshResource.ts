import {clearRecoveryHints} from './operationRecoveryHints'
import {computed, onScopeDispose, readonly, ref, shallowRef, watch, type Ref} from 'vue'

export interface ResourceKey {
  actor: string
  effective: string
  ownership: number
  resource: string
  target?: string
  filters?: string
}
export interface RefreshOptions<T> {
  read: (signal: AbortSignal) => Promise<T>
  pending?: (snapshot: T) => boolean
  passiveMs?: number
  coalesceMs?: number
  recoverWhen?: () => boolean
  /** After the fast retries are spent, keep retrying a failed read at this interval while visible. */
  retryMs?: number
  observationMs?: (snapshot: T) => number
  observationIDs?: (snapshot: T) => string[]
}
interface Resource<T> {
  snapshot: Ref<T | null>
  error: Ref<unknown>
  stale: Ref<boolean>
  loading: Ref<boolean>
  observing: Ref<boolean>
  settled: Ref<number>
  refresh: () => void
  readNow: (manual?: boolean) => Promise<void>
  fenceRead: () => void
  observe: (durationMs: number) => void
  stopObservation: () => void
  dispose: () => void
  retain: () => void
  invalidate: () => void
}
const resources = new Map<string, Resource<unknown>>()
const hidden = () => typeof document !== 'undefined' && document.hidden
const now = () => performance.now()
let ownership = 0
export function invalidateRefreshScope(preserveRecoveryHints = false) {
  ownership++
  clearRecoveryHints(preserveRecoveryHints)
  for (const resource of resources.values()) resource.invalidate()
  resources.clear()
}
export function currentResourceKey(resource: string, target?: string, filters?: string): ResourceKey {
  // This key only segregates ephemeral caches. The server authorizes every read.
  let actor = localStorage.getItem('token') ?? ''
  try { const claims = JSON.parse(atob(actor.split('.')[1]!.replace(/-/g, '+').replace(/_/g, '/'))); actor = `${claims.sub}:${claims.ver}` } catch { /* Opaque sessions keep their exact identity. */ }
  return {actor, effective: localStorage.getItem('impersonate_id') ?? 'self', ownership, resource, target, filters}
}
export function acquireRefreshResource<T>(key: ResourceKey, options: RefreshOptions<T>) {
  const serialized = JSON.stringify(key)
  let existing = resources.get(serialized) as Resource<T> | undefined
  if (existing) existing.retain()
  else {
    if (resources.size >= 128) throw new Error('Too many active read resources')
    existing = createResource(options, () => resources.delete(serialized))
    resources.set(serialized, existing as Resource<unknown>)
  }
  let released = false
  return {...existing, release() { if (!released) { released = true; existing!.dispose() } }}
}
export function useRefreshResource<T>(key: ResourceKey, options: RefreshOptions<T>) {
  const resource = acquireRefreshResource(key, options)
  onScopeDispose(resource.release)
  return resource
}
/** Rebind a mounted consumer without retaining a previous target's data/work. */
export function useScopedRefreshResource<T>(key: () => ResourceKey, options: (key: ResourceKey) => RefreshOptions<T>) {
  const current = shallowRef(acquireRefreshResource(key(), options(key())))
  watch(key, next => {
    current.value.release()
    current.value = acquireRefreshResource(next, options(next))
  }, {deep: true, flush: 'sync'})
  onScopeDispose(() => current.value.release())
  return {
    snapshot: computed(() => current.value.snapshot.value), error: computed(() => current.value.error.value),
    stale: computed(() => current.value.stale.value), loading: computed(() => current.value.loading.value),
    observing: computed(() => current.value.observing.value), settled: computed(() => current.value.settled.value),
    refresh: () => current.value.refresh(), fenceRead: () => current.value.fenceRead(),
    readNow: (manual = false) => current.value.readNow(manual), observe: (ms: number) => current.value.observe(ms),
    stopObservation: () => current.value.stopObservation(),
  }
}
function createResource<T>(options: RefreshOptions<T>, remove: () => void): Resource<T> {
  const snapshot = shallowRef<T | null>(null)
  const error = shallowRef<unknown>(null)
  const stale = ref(true)
  const loading = ref(false)
  const observing = ref(false)
  const settled = ref(0)
  let consumers = 1
  let disposed = false
  let unauthorized = false
  let dirty = true
  let trailing = false
  let epoch = 0
  let readRevision = 0
  let deadline = 0
  let observed = false
  let observationIDs = new Set<string>()
  let retry = 0
  // Four retries, at 5/10/20/30 seconds, also cover a failed first read.
  // This budget belongs to reads; it never accepts or prolongs device work.
  // Resources with retryMs then keep retrying slowly so an outage longer than
  // the budget does not leave a stale warning up until the next page event.
  let recoveryDeadline = 0
  let notBefore = 0
  let retryAfterUntil = 0
  let inFlight: Promise<void> | null = null
  let controller: AbortController | null = null
  let timer: ReturnType<typeof setTimeout> | undefined
  let scheduledFor = 0
  let expiry: ReturnType<typeof setTimeout> | undefined
  const delays = [5000, 10000, 20000, 30000]
  function recovering() {
    if (!(options.recoverWhen?.() ?? true) || error.value === null) return false
    return options.retryMs !== undefined || retry <= delays.length && now() < recoveryDeadline
  }
  function stopObservation() {
    observing.value = false
    clearTimeout(expiry); expiry = undefined
  }
  function expire() {
    if (observing.value && now() >= deadline) stopObservation()
  }
  function armExpiry() {
    clearTimeout(expiry)
    if (observing.value) expiry = setTimeout(() => { expire(); armExpiry() }, Math.max(1, deadline - now()))
  }
  function observe(durationMs: number) {
    if (disposed || unauthorized || !Number.isFinite(durationMs) || durationMs <= 0) return
    observed = true; deadline = now() + durationMs; observing.value = true; armExpiry(); refresh()
  }
  function schedule(delay: number) {
    if (disposed || unauthorized || hidden()) return
    const due = now() + Math.max(delay, notBefore - now())
    if (timer !== undefined && scheduledFor <= due) return
    clearTimeout(timer); scheduledFor = due
    timer = setTimeout(() => {
      timer = undefined; expire()
      if (!dirty && error.value !== null && !recovering()) return
      if (!dirty && !recovering() && !observing.value && !options.passiveMs) return
      void readNow()
    }, Math.max(delay, notBefore - now()))
  }
  function refresh() {
    if (disposed || unauthorized) return
    dirty = true; stale.value = true
    if (hidden()) return
    if (loading.value) { trailing = true; return }
    schedule(options.coalesceMs ?? 300)
  }
  async function readNow(manual = false) {
    if (manual) notBefore = retryAfterUntil
    if (inFlight) return inFlight
    clearTimeout(timer); timer = undefined
    if (notBefore > now()) { dirty = true; schedule(notBefore - now()); return }
    const promise = read()
    inFlight = promise
    try { await promise } finally { if (inFlight === promise) inFlight = null }
  }
  async function read() {
    if (disposed || unauthorized || hidden()) { dirty = true; return }
    if (loading.value) { trailing = true; return }
    expire(); loading.value = true; dirty = false; trailing = false
    const generation = epoch
    const revision = readRevision
    controller = new AbortController()
    try {
      const value = await options.read(controller.signal)
      if (disposed || generation !== epoch || revision !== readRevision) return
      snapshot.value = value; error.value = null; stale.value = false; retry = 0; notBefore = 0; retryAfterUntil = 0; recoveryDeadline = 0
      if (options.pending) {
        const nextIDs = options.observationIDs?.(value)
        const newOperation = nextIDs?.some(id => !observationIDs.has(id)) ?? false
        if (nextIDs) observationIDs = new Set(nextIDs)
        if (!options.pending(value)) stopObservation()
        else {
          const budget = Math.max(0, Math.min(60_000, options.observationMs?.(value) ?? 60_000))
          if (!observed || newOperation) {observed = true; deadline = now() + budget; observing.value = budget > 0; armExpiry()}
          else if (observing.value && options.observationMs) {deadline = Math.min(deadline, now() + budget); expire(); armExpiry()}
        }
      }
    } catch (cause) {
      if (disposed || generation !== epoch || revision !== readRevision) return
      error.value = cause; stale.value = true
      const response = (cause as {response?: {status?: number; headers?: Record<string, unknown>}})?.response
      if (response?.status === 401 || response?.status === 403 || response?.status === 404) {
        unauthorized = true; snapshot.value = null; stopObservation(); return
      }
      if (retry === 0) recoveryDeadline = now() + 90_000
      let delay = delays[Math.min(retry++, delays.length - 1)]!
      const raw = response?.headers?.['retry-after']
      const seconds = Number(raw)
      if (raw !== undefined && Number.isFinite(seconds) && seconds >= 0) { retryAfterUntil = now() + Math.min(seconds * 1000, 86400000); delay = Math.max(delay, retryAfterUntil - now()) }
      // HTTP-date Retry-After uses the authenticated response Date as its anchor.
      else if (typeof raw === 'string' && typeof response?.headers?.date === 'string') {
        const delta = Date.parse(raw) - Date.parse(response.headers.date)
        if (Number.isFinite(delta) && delta >= 0) { retryAfterUntil = now() + Math.min(delta, 86400000); delay = Math.max(delay, retryAfterUntil - now()) }
      }
      notBefore = now() + delay
    } finally {
      if (!disposed && generation === epoch) {
        loading.value = false; controller = null; settled.value++; expire()
        if (trailing || dirty) refresh()
        else if (error.value !== null && recovering()) {
          if (notBefore < recoveryDeadline) schedule(notBefore - now())
          else if (options.retryMs) schedule(Math.max(options.retryMs, notBefore - now()))
        }
        else if (observing.value) schedule(Math.min(5000, Math.max(1, deadline - now())))
        else if (options.passiveMs && (!options.pending || snapshot.value !== null && options.pending(snapshot.value))) schedule(options.passiveMs)
      }
    }
  }
  function visibility() {
    expire()
    if (hidden()) { dirty = true; clearTimeout(timer); timer = undefined; return }
    // Restore expiry before the returning read; an unresolved GET cannot keep
    // observation alive. Startup, reconnect and events use the same timer.
    armExpiry(); refresh()
  }
  if (typeof document !== 'undefined') document.addEventListener('visibilitychange', visibility)
  refresh()
  function dispose() {
    if (disposed || --consumers > 0) return
    disposed = true; epoch++; clearTimeout(timer); clearTimeout(expiry); controller?.abort()
    if (typeof document !== 'undefined') document.removeEventListener('visibilitychange', visibility)
    snapshot.value = null; error.value = null; loading.value = false; observing.value = false
    remove()
  }
  return {snapshot: readonly(snapshot) as Ref<T | null>, error: readonly(error), stale: readonly(stale), loading: readonly(loading), observing: readonly(observing), settled: readonly(settled), refresh, readNow, fenceRead() { readRevision++; refresh() }, observe, stopObservation, dispose, invalidate() { consumers = 1; dispose() }, retain() { consumers++ }}
}

/** A consumer's observation budget does not extend when another panel starts work. */
export function useObservationWindow() {
  const active = ref(false)
  let deadline = 0
  let timer: ReturnType<typeof setTimeout> | undefined
  function stop() { active.value = false; clearTimeout(timer); timer = undefined }
  function check() {
    clearTimeout(timer)
    if (!active.value) return
    if (now() >= deadline) { stop(); return }
    if (!hidden()) timer = setTimeout(check, Math.max(1, deadline - now()))
  }
  function start(durationMs: number) { deadline = now() + durationMs; active.value = true; check() }
  document.addEventListener('visibilitychange', check)
  onScopeDispose(() => {stop(); document.removeEventListener('visibilitychange', check)})
  return {active: readonly(active), start, stop}
}
