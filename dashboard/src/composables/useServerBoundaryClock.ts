import {onScopeDispose, ref, watch, type Ref} from 'vue'

export interface ServerTimeAnchor {serverTime: number; receivedAt: number}
export function responseTimeAnchor(response: {data?: {meta?: {server_time?: unknown}}; headers?: Record<string, unknown>}): ServerTimeAnchor {
  const value = response.data?.meta?.server_time ?? response.headers?.date
  const serverTime = typeof value === 'string' ? Date.parse(value) : NaN
  if (!Number.isFinite(serverTime)) throw new Error('Missing authenticated server time')
  return {serverTime, receivedAt: performance.now()}
}

/** One timer for the next presentation boundary, independent of network reads.
 * The authenticated response anchors dates; browser wall-clock changes cannot
 * shorten cooldowns or age evidence. Suspension is reconciled on visibility.
 */
export function useServerBoundaryClock(anchor: Ref<ServerTimeAnchor | null>, boundaries: () => number[]) {
  const now = ref(NaN)
  let timer: ReturnType<typeof setTimeout> | undefined
  let disposed = false
  function update() {
    clearTimeout(timer); timer = undefined
    if (disposed) return
    const value = anchor.value
    now.value = value ? value.serverTime + Math.max(0, performance.now() - value.receivedAt) : NaN
    if (!value || document.hidden) return
    const next = Math.min(...boundaries().filter(time => Number.isFinite(time) && time > now.value))
    if (Number.isFinite(next)) timer = setTimeout(update, Math.min(2_147_483_647, Math.max(1, next - now.value)))
  }
  const stop = watch(() => [anchor.value, boundaries()], update, {immediate: true})
  document.addEventListener('visibilitychange', update)
  onScopeDispose(() => { disposed = true; stop(); clearTimeout(timer); document.removeEventListener('visibilitychange', update) })
  return {now, update}
}
