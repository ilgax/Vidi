<template>
  <section
    :id="compact ? undefined : 'dns-retry'"
    :class="compact ? 'inline-block' : 'min-w-0 space-y-3 rounded-md border border-rose-200 bg-white p-4 text-sm shadow-sm dark:border-rose-900/40 dark:bg-slate-900'"
  >
    <template v-if="!compact">
      <h2 class="compact-heading">{{ t('dns_retry.title') }}</h2>
      <p>{{ t('dns_retry.degraded') }}</p>
    </template>
    <button
      v-if="degraded"
      type="button"
      :class="[prominent ? 'btn-primary' : 'btn-secondary', 'px-3 py-1.5 text-xs']"
      :disabled="busy || !canRequestDnsRetry(requests[0], now)"
      @click="retry"
    >
      {{ t('dns_retry.retry') }}
    </button>
    <p v-if="error" role="alert" class="text-xs text-rose-600">{{ error }}</p>
    <p
      v-if="requests[0] && (compact || dnsRetryRequestState(requests[0], now) !== 'recovered')"
      role="status"
      class="mt-2 text-xs"
    >
      {{ t(`dns_retry.states.${dnsRetryRequestState(requests[0], now)}`) }}
    </p>
    <details v-if="!compact && requests.length" class="text-xs">
      <summary>{{ t('dns_retry.activity') }}</summary>
      <ol class="mt-2 space-y-2">
        <li v-for="request in requests" :key="request.id">
          <p>{{ t('dns_retry.requested_at', {time: date(request.requested_at)}) }}</p>
          <p v-if="request.received_at">{{ t('dns_retry.received_at', {time: date(request.received_at)}) }}</p>
          <p>{{ t(`dns_retry.states.${dnsRetryRequestState(request, now)}`) }} · {{ date(request.completed_at ?? request.expires_at) }}</p>
        </li>
      </ol>
    </details>
  </section>
</template>

<script setup lang="ts">
import {computed, ref, watch, onUnmounted} from 'vue'
import {currentResourceKey, useRefreshResource} from '../composables/useRefreshResource'
import {responseTimeAnchor, useServerBoundaryClock, type ServerTimeAnchor} from '../composables/useServerBoundaryClock'
import {useWsStore} from '../stores/ws'
import {useI18n} from 'vue-i18n'
import api from '../api'
import {canRequestDnsRetry, dnsRetryRequestState, type DnsRetryRequest} from '../dnsRetry'

const props = withDefaults(defineProps<{deviceId: string; degraded?: boolean; compact?: boolean; prominent?: boolean}>(), {degraded: false, compact: false})
const {t} = useI18n()
const requests = ref<DnsRetryRequest[]>([])
const timeAnchor = ref<ServerTimeAnchor | null>(null)
const {now, update: updateClock} = useServerBoundaryClock(timeAnchor, () => [
  ...requests.value.flatMap(row => [Date.parse(row.requested_at) + 10_000, Date.parse(row.requested_at) + 60_000, Date.parse(row.expires_at)]),
])
const busy = ref(false)
const mutationError = ref('')
let disposed = false
const date = (value: string | number) => new Date(value).toLocaleString()

const ws = useWsStore()
const resource = useRefreshResource(currentResourceKey('dns-retry', props.deviceId), {
  async read(signal) {
    const response = await api.get(`/teacher/devices/${props.deviceId}/dns-retry`, {signal})
    const rows = response.data?.data
    if (!Array.isArray(rows) || rows.some(row => !row || typeof row.id !== 'string' || typeof row.status !== 'string' || !Number.isFinite(Date.parse(row.expires_at)))) throw new Error('Invalid operation history')
    return {rows: rows as DnsRetryRequest[], ...responseTimeAnchor(response)}
  },
  pending: value => value.rows.some(row => !row.completed_at && !['expired', 'failed'].includes(row.status)),
  passiveMs: 30_000,
})
watch(resource.snapshot, value => {
  if (!value) { requests.value = []; timeAnchor.value = null; return }
  requests.value = value.rows; timeAnchor.value = value
}, {immediate: true})
const error = computed(() => mutationError.value || (resource.error.value ? t('dns_retry.load_failed') : ''))
function refresh() { resource.refresh() }
ws.on('operation_updated', refresh, {device: props.deviceId})
ws.on('reconcile', refresh)
ws.on('resync_required', refresh)

async function retry() {
  updateClock()
  if (busy.value || !canRequestDnsRetry(requests.value[0], now.value)) return
  busy.value = true
  mutationError.value = ''
  try {
    const response = await api.post(`/teacher/devices/${props.deviceId}/dns-retry`)
    if (disposed) return
    timeAnchor.value = responseTimeAnchor(response)
    resource.fenceRead()
    resource.observe(60_000)
    requests.value = [response.data.data, ...requests.value.filter(r => r.id !== response.data.data.id)].slice(0, 20)
  } catch (cause: unknown) {
    if (disposed) return
    const code = (cause as {response?: {status?: number}}).response?.status
    mutationError.value = t(code === 409 ? 'dns_retry.not_degraded' : code === 429 ? 'dns_retry.cooldown' : 'dns_retry.request_failed')
    await refresh()
  } finally {
    if (!disposed) busy.value = false
  }
}

defineExpose({retry})
onUnmounted(() => {
  disposed = true
  ws.off('operation_updated', refresh)
  ws.off('reconcile', refresh)
  ws.off('resync_required', refresh)
})
</script>
