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
import {ref, onMounted, onUnmounted} from 'vue'
import {useI18n} from 'vue-i18n'
import api from '../api'
import {alwaysOnState, canRequestVpnRestart, vpnHealthState, vpnRequestState, VpnRequestReadGuard, type VpnRecoveryHealth, type VpnRecoveryRequest} from '../vpnRecovery'

const props = withDefaults(defineProps<{deviceId: string; health?: VpnRecoveryHealth | null; reportedAt?: string | null; dev?: boolean; compact?: boolean; prominent?: boolean}>(), {reportedAt: null, compact: false, dev: false})
const {t} = useI18n()
const requests = ref<VpnRecoveryRequest[]>([])
const now = ref(Date.now())
const busy = ref(false)
const error = ref('')
let fetching = false
let timer: ReturnType<typeof setInterval> | undefined
let disposed = false
const readGuard = new VpnRequestReadGuard()
const date = (value: string | number) => new Date(value).toLocaleString()

async function refresh() {
  if (fetching || disposed) return
  fetching = true
  const revision = readGuard.beginRead()
  try {
    const response = await api.get(`/teacher/devices/${props.deviceId}/vpn-recovery`)
    if (!disposed && readGuard.isCurrent(revision)) requests.value = response.data.data
  } catch { if (!disposed) error.value = t('vpn_recovery.load_failed') }
  finally { fetching = false }
}

async function restart() {
  if (busy.value || !canRequestVpnRestart(requests.value[0], Date.now())) return
  busy.value = true
  error.value = ''
  try {
    const response = await api.post(`/teacher/devices/${props.deviceId}/vpn-recovery`)
    readGuard.requestSubmitted()
    requests.value = [response.data.data, ...requests.value.filter(r => r.id !== response.data.data.id)].slice(0, 20)
  } catch (cause: unknown) {
    const code = (cause as {response?: {status?: number}}).response?.status
    error.value = t(code === 409 ? 'vpn_recovery.states.upgrade_required' : code === 429 ? 'vpn_recovery.cooldown' : 'vpn_recovery.request_failed')
    await refresh()
  } finally { busy.value = false }
}

defineExpose({restart})
onMounted(() => {
  if (!props.compact) void refresh()
  timer = setInterval(() => {
    now.value = Date.now()
    if (requests.value[0] && !requests.value[0].completed_at) void refresh()
  }, 5000)
})
onUnmounted(() => { disposed = true; if (timer) clearInterval(timer) })
</script>
