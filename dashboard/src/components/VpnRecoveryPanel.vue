<template>
  <section :id="compact ? undefined : 'vpn-recovery'" :class="compact ? 'inline-block' : 'min-w-0 rounded-md border border-slate-200 bg-white p-4 text-sm shadow-sm dark:border-slate-800 dark:bg-slate-900 space-y-3'">
    <template v-if="!compact">
      <h2 class="compact-heading">{{ t('vpn_recovery.title') }}</h2>
      <p>{{ t(`vpn_recovery.states.${vpnHealthState(health, reportedAt, now)}`) }}</p>
      <p>{{ t('vpn_recovery.always_on') }}: {{ t(`vpn_recovery.always_on_states.${alwaysOnState(health, reportedAt, now)}`) }}</p>
      <p v-if="alwaysOnState(health, reportedAt, now) === 'not_currently_verified' && health?.verified_at_ms" class="text-xs text-slate-500">
        {{ t('vpn_recovery.last_known', {state: t(`vpn_recovery.always_on_states.${health.always_on_last_verified ? 'enabled' : 'disabled'}`), time: date(health.verified_at_ms)}) }}
      </p>
      <details v-if="alwaysOnState(health, reportedAt, now) === 'disabled'" class="text-xs">
        <summary class="cursor-pointer font-medium">{{ t('vpn_recovery.setup_title') }}</summary>
        <p class="mt-2 text-slate-500 dark:text-slate-400">{{ t('vpn_recovery.setup_help') }}</p>
      </details>
    </template>
    <button type="button" :class="[prominent ? 'btn-primary' : 'btn-secondary', 'px-3 py-1.5 text-xs']" :disabled="busy || !canRequestVpnRestart(requests[0], now) || (!compact && (!health || health.capability_version < 2))" @click="restart">
      {{ t('vpn_recovery.restart') }}
    </button>
    <DeviceOperationStatus :device-id="deviceId" kind="vpn_recovery" />
    <p v-if="error" role="alert" class="text-xs text-rose-600">{{ error }}</p>
    <p v-if="requests[0] && (compact || !['already_running', 'recovered'].includes(vpnRequestState(requests[0], now)))" role="status" class="text-xs mt-2">{{ t(`vpn_recovery.states.${vpnRequestState(requests[0], now)}`) }}</p>
    <details v-if="!compact && requests.length" class="text-xs">
      <summary>{{ t('vpn_recovery.activity') }}</summary>
      <ol class="space-y-2 mt-2">
        <li v-for="request in requests" :key="request.id">
          <p>{{ t('vpn_recovery.requested_at', {time: date(request.requested_at)}) }}</p>
          <p v-if="request.received_at">{{ t('vpn_recovery.received_at', {time: date(request.received_at)}) }}</p>
          <p>{{ t(`vpn_recovery.states.${vpnRequestState(request, now)}`) }} · {{ date(request.completed_at ?? request.expires_at) }}</p>
        </li>
      </ol>
    </details>
    <details v-if="!compact && dev && health" class="text-xs">
      <summary>{{ t('vpn_recovery.diagnostics') }}</summary>
      <pre class="whitespace-pre-wrap break-all max-h-96 overflow-auto">{{ JSON.stringify(health, null, 2) }}</pre>
    </details>
  </section>
</template>

<script setup lang="ts">
import {computed, ref, watch, onUnmounted} from 'vue'
import {currentResourceKey, useScopedRefreshResource} from '../composables/useRefreshResource'
import {responseTimeAnchor, useServerBoundaryClock, type ServerTimeAnchor} from '../composables/useServerBoundaryClock'
import {useDeviceOperations, submitDeviceOperation} from '../composables/useDeviceOperations'
import DeviceOperationStatus from './DeviceOperationStatus.vue'
import {useWsStore} from '../stores/ws'
import {useI18n} from 'vue-i18n'
import api from '../api'
import {alwaysOnState, canRequestVpnRestart, vpnHealthState, vpnRequestState, type VpnRecoveryHealth, type VpnRecoveryRequest} from '../vpnRecovery'

const props = withDefaults(defineProps<{deviceId: string; health?: VpnRecoveryHealth | null; reportedAt?: string | null; dev?: boolean; compact?: boolean; prominent?: boolean}>(), {reportedAt: null, compact: false, dev: false})
const {t} = useI18n()
const requests = ref<VpnRecoveryRequest[]>([])
const timeAnchor = ref<ServerTimeAnchor | null>(null)
const {now, update: updateClock} = useServerBoundaryClock(timeAnchor, () => [
  ...requests.value.flatMap(row => [Date.parse(row.requested_at) + 10_000, Date.parse(row.requested_at) + 60_000, Date.parse(row.expires_at)]),
  Date.parse(props.reportedAt ?? '') + 300_001,
])
const busy = ref(false)
const mutationError = ref('')
let disposed = false
const date = (value: string | number) => new Date(value).toLocaleString()

const ws = useWsStore()
const operations = useDeviceOperations(() => props.deviceId)
const resource = useScopedRefreshResource(() => currentResourceKey('vpn-recovery', props.deviceId), key => ({
  async read(signal) {
    const response = await api.get(`/teacher/devices/${key.target}/vpn-recovery`, {signal})
    const rows = response.data?.data
    if (!Array.isArray(rows) || rows.some(row => !row || typeof row.id !== 'string' || typeof row.status !== 'string' || !Number.isFinite(Date.parse(row.expires_at)))) throw new Error('Invalid operation history')
    return {rows: rows as VpnRecoveryRequest[], ...responseTimeAnchor(response)}
  },
}))
watch(resource.snapshot, value => {
  if (!value) { requests.value = []; timeAnchor.value = null; return }
  requests.value = value.rows; timeAnchor.value = value
}, {immediate: true})
const error = computed(() => mutationError.value || (resource.error.value ? t('vpn_recovery.load_failed') : ''))
function refresh() { resource.refresh() }
watch(() => operations.snapshot.value?.operations.filter(o => o.kind === 'vpn_recovery').map(o => `${o.operation_id}:${o.version}:${o.state}`).join(','), value => { if (value) resource.refresh() })
watch(() => props.deviceId, device => {
  mutationError.value = ''; busy.value = false
  ws.off('operation_updated', refresh)
  if (device) ws.on('operation_updated', refresh, {device})
}, {immediate: true, flush: 'sync'})
ws.on('reconcile', refresh)
ws.on('resync_required', refresh)

async function restart() {
  updateClock()
  if (busy.value || !canRequestVpnRestart(requests.value[0], now.value)) return
  const requestedDevice = props.deviceId
  busy.value = true
  mutationError.value = ''
  try {
    const response = await submitDeviceOperation(props.deviceId, 'vpn_recovery', `/teacher/devices/${props.deviceId}/vpn-recovery`)
    if (disposed || props.deviceId !== requestedDevice) return
    if (response.data.data) timeAnchor.value = responseTimeAnchor(response)
    resource.fenceRead()
    operations.fenceRead(); operations.observe(60_000)
    if (response.data.data) requests.value = [response.data.data, ...requests.value.filter(r => r.id !== response.data.data.id)].slice(0, 20)
  } catch (cause: unknown) {
    if (disposed || props.deviceId !== requestedDevice) return
    const code = (cause as {response?: {status?: number}}).response?.status
    mutationError.value = t(code === 409 ? 'vpn_recovery.states.upgrade_required' : code === 429 ? 'vpn_recovery.cooldown' : 'vpn_recovery.request_failed')
    await refresh()
  } finally { if (!disposed && props.deviceId === requestedDevice) busy.value = false }
}

defineExpose({restart})
onUnmounted(() => {
  disposed = true
  ws.off('operation_updated', refresh)
  ws.off('reconcile', refresh)
  ws.off('resync_required', refresh)
})
</script>
