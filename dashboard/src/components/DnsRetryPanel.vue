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
import {ref, onMounted, onUnmounted} from 'vue'
import {useI18n} from 'vue-i18n'
import api from '../api'
import {canRequestDnsRetry, dnsRetryRequestState, type DnsRetryRequest} from '../dnsRetry'
import {VpnRequestReadGuard} from '../vpnRecovery'

const props = withDefaults(defineProps<{deviceId: string; degraded?: boolean; compact?: boolean; prominent?: boolean}>(), {degraded: false, compact: false})
const {t} = useI18n()
const requests = ref<DnsRetryRequest[]>([])
const now = ref(Date.now())
const busy = ref(false)
const error = ref('')
let fetching = false
let timer: ReturnType<typeof setInterval> | undefined
let disposed = false
const readGuard = new VpnRequestReadGuard()
const date = (value: string | number) => new Date(value).toLocaleString()

async function refresh() {
  if (fetching || disposed || props.compact) return
  fetching = true
  const revision = readGuard.beginRead()
  try {
    const response = await api.get(`/teacher/devices/${props.deviceId}/dns-retry`)
    if (!disposed && readGuard.isCurrent(revision)) requests.value = response.data.data
  } catch {
    if (!disposed) error.value = t('dns_retry.load_failed')
  } finally {
    fetching = false
  }
}

async function retry() {
  if (busy.value || !canRequestDnsRetry(requests.value[0], Date.now())) return
  busy.value = true
  error.value = ''
  try {
    const response = await api.post(`/teacher/devices/${props.deviceId}/dns-retry`)
    readGuard.requestSubmitted()
    requests.value = [response.data.data, ...requests.value.filter(r => r.id !== response.data.data.id)].slice(0, 20)
  } catch (cause: unknown) {
    const code = (cause as {response?: {status?: number}}).response?.status
    error.value = t(code === 409 ? 'dns_retry.not_degraded' : code === 429 ? 'dns_retry.cooldown' : 'dns_retry.request_failed')
    await refresh()
  } finally {
    busy.value = false
  }
}

defineExpose({retry})
onMounted(() => {
  if (!props.compact) void refresh()
  timer = setInterval(() => {
    now.value = Date.now()
    if (requests.value[0] && !requests.value[0].completed_at) void refresh()
  }, 5000)
})
onUnmounted(() => {
  disposed = true
  if (timer) clearInterval(timer)
})
</script>
