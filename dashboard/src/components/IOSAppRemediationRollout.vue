<template>
  <div v-if="developer" class="space-y-3 border-t pt-3 dark:border-slate-700" :aria-busy="busy" data-testid="remediation-rollout">
    <div class="flex items-center justify-between gap-2">
      <h4 class="font-semibold">{{ t('compliance.remediation.rollout.title') }}</h4>
      <button type="button" class="btn-secondary text-xs" :disabled="busy" @click="refresh">{{ t('compliance.remediation.rollout.refresh') }}</button>
    </div>
    <p v-if="busy" role="status" class="text-sm">{{ t('compliance.remediation.rollout.busy') }}</p>
    <p v-if="error" role="alert" class="text-sm text-amber-700 dark:text-amber-300">{{ t('compliance.remediation.rollout.' + error) }}</p>
    <div class="grid gap-3 sm:grid-cols-2">
      <form class="space-y-2" @submit.prevent="save('global')">
        <label class="block text-sm">{{ t('compliance.remediation.rollout.global') }}
          <select v-model="globalDraft" class="input mt-1" :disabled="busy || !ready" data-testid="remediation-global">
            <option value="disabled">{{ label('disabled') }}</option>
            <option value="enabled">{{ label('enabled') }}</option>
          </select>
        </label>
        <button type="submit" class="btn-secondary" :disabled="busy || !ready || globalDraft === confirmed?.global" data-testid="save-remediation-global">{{ t('compliance.remediation.rollout.save_global') }}</button>
      </form>
      <form class="space-y-2" @submit.prevent="save('device')">
        <label class="block text-sm">{{ t('compliance.remediation.rollout.override') }}
          <select v-model="deviceDraft" class="input mt-1" :disabled="busy || !ready" data-testid="remediation-device">
            <option value="inherit">{{ label('inherit') }}</option>
            <option value="enabled">{{ label('enabled') }}</option>
            <option value="disabled">{{ label('disabled') }}</option>
          </select>
        </label>
        <button type="submit" class="btn-secondary" :disabled="busy || !ready || deviceDraft === confirmed?.device" data-testid="save-remediation-device">{{ t('compliance.remediation.rollout.save_device') }}</button>
      </form>
    </div>
    <div v-if="confirmed" class="text-sm" data-testid="remediation-confirmed">
      <p class="text-xs text-slate-500">{{ t('compliance.remediation.rollout.confirmed') }}</p>
      <p>{{ t('compliance.remediation.rollout.global') }}: {{ label(confirmed.global) }}</p>
      <p>{{ t('compliance.remediation.rollout.override') }}: {{ label(confirmed.device) }}</p>
      <p data-testid="remediation-effective">{{ t('compliance.remediation.rollout.effective') }}: {{ label(effectiveEnabled === undefined ? 'unknown' : effectiveEnabled ? 'enabled' : 'disabled') }}</p>
    </div>
  </div>
</template>
<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../api'
import { useAuthStore } from '../stores/auth'
import { useConfirm } from '../composables/useConfirm'

const props = defineProps<{ deviceId: string; effectiveEnabled?: boolean; reloadCompliance: () => Promise<void> }>()
const auth = useAuthStore(), { t } = useI18n(), confirm = useConfirm()
const developer = computed(() => auth.user?.role === 'dev' && !auth.impersonateUser)
type Global = 'enabled' | 'disabled'
type Override = Global | 'inherit'
const confirmed = ref<{ global: Global; device: Override } | null>(null)
const globalDraft = ref<Global>('disabled'), deviceDraft = ref<Override>('inherit')
const busy = ref(false), ready = ref(false), error = ref<'' | 'load_error' | 'save_error'>('')
const label = (value: string) => t('compliance.remediation.rollout.' + value)
const globalPath = '/teacher/ios-app-remediation'
const devicePath = (id: string) => `/teacher/devices/${id}/ios/remediation-setting`
let generation = 0
const current = (version: number) => version === generation && developer.value
function resetDrafts() {
  globalDraft.value = confirmed.value?.global ?? 'disabled'
  deviceDraft.value = confirmed.value?.device ?? 'inherit'
}
async function loadSettings(version: number) {
  ready.value = false
  try {
    const [global, device] = await Promise.all([
      api.get(globalPath), api.get(devicePath(props.deviceId)), props.reloadCompliance(),
    ])
    if (!current(version)) return
    const g = global.data.data.value, d = device.data.data.value
    if (!['enabled', 'disabled'].includes(g) || !['inherit', 'enabled', 'disabled'].includes(d)) throw new Error('Invalid rollout setting')
    confirmed.value = { global: g, device: d }
    resetDrafts()
    ready.value = true
  } catch {
    if (current(version)) { resetDrafts(); error.value = 'load_error' }
  }
}
async function refresh() {
  if (!developer.value || busy.value) return
  const version = generation
  busy.value = true; error.value = ''
  try { await loadSettings(version) }
  finally { if (current(version)) busy.value = false }
}
async function save(scope: 'global' | 'device') {
  if (!developer.value || busy.value || !ready.value || !confirmed.value) return
  const value = scope === 'global' ? globalDraft.value : deviceDraft.value
  if (value === confirmed.value[scope]) return
  const version = generation, id = props.deviceId
  busy.value = true; error.value = ''
  try {
    if (value === 'enabled' && !(await confirm.show(t('compliance.remediation.rollout.confirm_' + scope), label('enabled'), t('btn.cancel')))) {
      if (current(version)) resetDrafts()
      return
    }
    // Recheck after the modal; account/device navigation may have changed.
    if (!current(version)) return
    await api.put(scope === 'global' ? globalPath : devicePath(id), { value })
    if (current(version)) await loadSettings(version)
  } catch {
    if (current(version)) { resetDrafts(); error.value = 'save_error' }
  } finally { if (current(version)) busy.value = false }
}
watch(() => [props.deviceId, developer.value], () => {
  generation++
  confirmed.value = null; ready.value = false; busy.value = false; error.value = ''
  resetDrafts()
  if (developer.value) void refresh()
}, { immediate: true })
onUnmounted(() => { generation++ })
</script>
