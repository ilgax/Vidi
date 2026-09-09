import { computed, onScopeDispose, ref, watch, type Ref } from 'vue'
import api from '../api'
import { tokenStatus, type EnrollmentToken } from '../enrollmentToken'

const POLL_INTERVAL = 5000
const MAX_POLLS = 180 // About 15 minutes of automatic checks per visit/retry.

export function useTokenDetail(id: Ref<string>) {
  const token = ref<EnrollmentToken | null>(null)
  const loading = ref(true)
  const error = ref('')
  const paused = ref(false)
  const now = ref(Date.now())
  const status = computed(() => token.value ? tokenStatus(token.value, now.value) : null)
  let timer: ReturnType<typeof setTimeout> | undefined
  let expiryTimer: ReturnType<typeof setTimeout> | undefined
  let controller: AbortController | undefined
  let polls = 0
  let failures = 0
  let disposed = false
  let reconcileOnReturn = false

  function clearTimers() {
    clearTimeout(timer)
    clearTimeout(expiryTimer)
  }

  function stop() {
    clearTimers()
    controller?.abort()
  }

  function schedule() {
    clearTimers()
    if (disposed || !token.value || status.value !== 'active') return
    const remaining = new Date(token.value.expires_at).getTime() - Date.now()
    expiryTimer = setTimeout(() => {
      now.value = Date.now()
      clearTimeout(timer)
      // One final read catches enrollment between the last check and expiry.
      const shouldRead = !paused.value
      paused.value = false
      if (shouldRead && document.hidden) reconcileOnReturn = true
      else if (shouldRead) void fetchToken()
    }, Math.max(0, remaining))
    if (document.hidden || paused.value || remaining <= POLL_INTERVAL) return
    timer = setTimeout(() => {
      polls++
      void fetchToken()
    }, Math.min(POLL_INTERVAL, Math.max(0, remaining)))
  }

  async function fetchToken() {
    controller?.abort()
    const request = new AbortController()
    controller = request
    try {
      const { data } = await api.get<{ data: EnrollmentToken }>(`/teacher/tokens/${id.value}`, {
        signal: request.signal,
        timeout: 10000,
      })
      if (disposed || request.signal.aborted) return
      token.value = data.data
      error.value = ''
      failures = 0
    } catch (e: any) {
      if (disposed || request.signal.aborted) return
      if ([401, 403, 404].includes(e?.response?.status)) {
        token.value = null
        error.value = 'tokens.detail.unavailable'
        paused.value = true
      } else {
        error.value = 'tokens.detail.err_load'
        failures++
        if (failures >= 3) paused.value = true
      }
    } finally {
      if (!disposed && !request.signal.aborted) {
        loading.value = false
        now.value = Date.now()
        if (status.value === 'active' && polls >= MAX_POLLS) paused.value = true
        if (status.value === 'used' || status.value === 'expired') paused.value = false
        schedule()
      }
    }
  }

  function refresh() {
    stop()
    polls = 0
    failures = 0
    paused.value = false
    return fetchToken()
  }

  function visibilityChanged() {
    now.value = Date.now()
    if (document.hidden) {
      stop()
      schedule()
    } else if (!paused.value && (!token.value || status.value === 'active' || reconcileOnReturn)) {
      reconcileOnReturn = false
      void fetchToken()
    }
  }

  watch(id, () => {
    stop()
    token.value = null
    loading.value = true
    error.value = ''
    reconcileOnReturn = false
    void refresh()
  }, { immediate: true })
  document.addEventListener('visibilitychange', visibilityChanged)
  onScopeDispose(() => {
    disposed = true
    stop()
    document.removeEventListener('visibilitychange', visibilityChanged)
  })

  return { token, status, loading, error, paused, refresh, stop }
}
