import {onScopeDispose, shallowRef, watch} from 'vue'
import api from '../api'
import {useAuthStore} from '../stores/auth'
import {useWsStore} from '../stores/ws'
import {acquireRefreshResource, currentResourceKey} from './useRefreshResource'
interface Counts {teacher: number; dev: number}
export function useIncidentCounts() {
  const auth = useAuthStore(), ws = useWsStore()
  const counts = shallowRef<Counts | null>(null)
  const error = shallowRef<unknown>(null)
  let resource: ReturnType<typeof acquireRefreshResource<Counts>> | undefined
  let stopSnapshot: (() => void) | undefined, stopError: (() => void) | undefined
  function bind() {
    stopSnapshot?.(); stopError?.(); resource?.release(); counts.value = null; error.value = null
    resource = acquireRefreshResource(currentResourceKey('incident-counts'), {
      async read(signal) {
        const response = await api.get('/teacher/incidents/counts', {signal})
        const value = response.data?.data
        if (!value || !Number.isSafeInteger(value.teacher) || !Number.isSafeInteger(value.dev) || value.teacher < 0 || value.dev < 0) throw new Error('Invalid incident counts')
        return {teacher: value.teacher, dev: value.dev}
      },
      retryMs: 60_000,
    })
    stopSnapshot = watch(resource.snapshot, value => { counts.value = value }, {immediate: true})
    stopError = watch(resource.error, value => { error.value = value }, {immediate: true})
  }
  const refresh = () => resource?.refresh()
  const stopScope = watch(() => [auth.user?.id, auth.impersonateUser?.id, auth.effectiveRole], bind, {immediate: true})
  ws.on('incident_updated', refresh); ws.on('reconcile', refresh); ws.on('resync_required', refresh)
  ws.on('student_transferred', bind)
  onScopeDispose(() => {
    stopScope(); stopSnapshot?.(); stopError?.(); resource?.release()
    ws.off('incident_updated', refresh); ws.off('reconcile', refresh); ws.off('resync_required', refresh); ws.off('student_transferred', bind)
  })
  return {counts, error, refresh}
}
