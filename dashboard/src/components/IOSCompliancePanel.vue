<template>
  <section id="app-compliance" class="card space-y-3 p-5">
    <h3 class="font-semibold">{{ $t('compliance.title') }}</h3>
    <p class="text-sm">{{ $t(state?.remediation_enabled ? 'compliance.remediation.enabled' : 'compliance.detection_only') }}</p>
    <p class="text-sm text-slate-500">{{ $t('compliance.explanation') }}</p>
    <p v-if="error" role="alert">{{ $t('compliance.error') }}</p>
    <template v-if="state">
      <p>{{ $t('compliance.states.' + state.freshness) }}</p>
      <p class="text-sm">
        {{ $t('compliance.last_check') }}:
        {{ state.last_successful_at ? new Date(state.last_successful_at).toLocaleString() : $t('compliance.states.never_checked') }}
      </p>
      <ul class="divide-y divide-slate-200 dark:divide-slate-700">
        <li v-for="app in state.apps" :key="app.bundle_id" class="py-2">
          <p class="font-medium">{{ app.display_name }} · {{ $t('compliance.observations.' + app.observation) }}</p>
          <p class="text-xs text-slate-500">{{ app.bundle_id }}</p>
          <p v-if="app.last_detected_at" class="text-sm">{{ $t('compliance.last_detection') }}: {{ new Date(app.last_detected_at).toLocaleString() }}</p>
          <IOSAppRemediationStatus v-if="app.remediation" :remediation="app.remediation" :device-id="deviceId" @retried="load" />
        </li>
      </ul>
      <div v-if="developer" class="space-y-2 border-t pt-3">
        <p class="text-xs">{{ $t('compliance.fingerprint') }}: {{ state.seed_fingerprint || '—' }}</p>
        <div class="flex gap-2">
          <button class="btn-secondary" :disabled="working" @click="secretAction('reveal')">{{ $t('compliance.reveal') }}</button>
          <button class="btn-secondary" :disabled="working" @click="secretAction('rotate')">{{ $t('compliance.rotate') }}</button>
          <button v-if="secret" class="btn-secondary" @click="secret = null">{{ $t('compliance.hide') }}</button>
        </div>
        <div v-if="secret" class="space-y-2 break-all rounded border border-amber-500 p-3">
          <p>{{ $t('compliance.disclosure') }}</p>
          <code>{{ secret.seed }}</code>
          <ul><li v-for="slot in secret.future_slots" :key="slot">{{ new Date(slot).toISOString() }}</li></ul>
        </div>
      </div>
    </template>
    <IOSAppRemediationRollout v-if="developer" :device-id="deviceId" :effective-enabled="error ? undefined : state?.remediation_enabled" :reload-compliance="load" />
  </section>
</template>
<script setup lang="ts">
import IOSAppRemediationStatus from './IOSAppRemediationStatus.vue'
import IOSAppRemediationRollout from './IOSAppRemediationRollout.vue'
import type { IOSAppRemediation } from '../iosAppRemediation'
import { computed, onUnmounted, ref, watch } from 'vue'
import {currentResourceKey, useScopedRefreshResource} from '../composables/useRefreshResource'
import { useI18n } from 'vue-i18n'
import api from '../api'
import { useAuthStore } from '../stores/auth'
import { useWsStore } from '../stores/ws'
const props = defineProps<{ deviceId: string }>()
const auth = useAuthStore(), ws = useWsStore(), { t } = useI18n()
const developer = computed(() => auth.user?.role === 'dev' && !auth.impersonateUser)
interface ComplianceState {
  remediation_enabled: boolean
  freshness: string
  last_successful_at: string | null
  seed_fingerprint?: string
  apps: { bundle_id: string; display_name: string; observation: string; last_detected_at?: string; remediation?: IOSAppRemediation }[]
}
const state = ref<ComplianceState | null>(null), readError = ref(false), mutationError = ref(false), working = ref(false)
const error = computed(() => readError.value || mutationError.value)
const secret = ref<{ seed: string; future_slots: string[] } | null>(null)
watch(developer, () => { secret.value = null })
let hide: ReturnType<typeof setTimeout> | undefined
let disposed = false
const resource = useScopedRefreshResource(() => currentResourceKey('ios-compliance', props.deviceId), key => ({
  async read(signal) {
    const response = await api.get('/teacher/devices/' + key.target + '/ios/compliance', {signal})
    const value = response.data?.data
    if (!value || !Array.isArray(value.apps) || typeof value.freshness !== 'string') throw new Error('Invalid compliance snapshot')
    return value as ComplianceState
  },
  passiveMs: 30_000,
}))
watch(resource.snapshot, value => { state.value = value }, {immediate: true})
watch(resource.error, value => { readError.value = !!value })
async function load() { resource.refresh() }
async function secretAction(action: 'reveal' | 'rotate') {
  if (!developer.value || !window.confirm(t('compliance.confirm_' + action))) return
  const target = props.deviceId
  working.value = true; mutationError.value = false
  secret.value = null
  try {
    // Sensitive material is requested only after explicit confirmation.
    const response = await api.post('/teacher/devices/' + props.deviceId + '/ios/compliance/secret', { action, confirmed: true })
    if (action === 'reveal' && !disposed && developer.value && target === props.deviceId) {
      secret.value = response.data.data
      clearTimeout(hide)
      hide = setTimeout(() => { secret.value = null }, 60000)
    }
    await load()
  } catch { if (!disposed && target === props.deviceId) mutationError.value = true }
  finally { if (!disposed && target === props.deviceId) working.value = false }
}
watch(() => props.deviceId, () => {clearTimeout(hide); secret.value = null; mutationError.value = false; working.value = false}, {flush: 'sync'})
function incidentChanged() { resource.refresh() }
ws.on('reconcile', incidentChanged)
ws.on('resync_required', incidentChanged)
ws.on('incident_updated', incidentChanged)
onUnmounted(() => { disposed = true; clearTimeout(hide); secret.value = null; ws.off('incident_updated', incidentChanged); ws.off('reconcile', incidentChanged); ws.off('resync_required', incidentChanged) })
</script>
