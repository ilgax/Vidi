<template>
  <section class="surface space-y-4 p-4">
    <div class="flex flex-wrap items-start justify-between gap-2">
      <div><h3 class="text-sm font-semibold text-slate-900 dark:text-slate-100">{{ t('dev_controls.title') }}</h3>
        <p class="mt-1 text-sm text-slate-500">{{ t('dev_controls.description') }}</p></div>
      <span v-if="state" :class="status === 'synced' ? 'badge-green' : status === 'error' ? 'badge-red' : 'badge-gray'">{{ t(`dev_controls.${status}`) }}</span>
    </div>
    <p v-if="blocked" role="status" class="text-sm text-rose-600">{{ t('dev_controls.blocked') }}</p>
    <p v-if="error" role="alert" class="text-sm text-rose-600">{{ error }}</p>
    <p v-if="!state" class="text-sm text-slate-500">{{ t('dev_controls.loading') }}</p>
    <template v-else>
      <p class="text-xs text-slate-500">{{ t('dev_controls.revisions', {desired: state.revision, actual: state.applied_revision}) }}</p>
      <p v-if="status === 'pending'" class="text-sm text-slate-500">{{ t('dev_controls.pending_description') }}</p>
      <p v-if="status === 'error'" class="text-sm text-rose-600">{{ t('dev_controls.apply_failed') }}</p>
      <fieldset :disabled="busy || blocked" class="space-y-3 disabled:opacity-60">
        <label v-for="key in toggleKeys" :key="key" class="flex items-center justify-between gap-3 rounded-md border border-slate-200 p-3 dark:border-slate-700">
          <span><strong class="block text-sm">{{ t(`dev_controls.${key}`) }}</strong><span class="text-xs text-slate-500">{{ t(`dev_controls.${key}_description`) }}</span></span>
          <input v-model="draft[key]" type="checkbox" class="h-4 w-4" @change="dirty = true">
        </label>
        <label class="block text-sm font-medium" :for="`hidden-packages-${deviceId}`">{{ t('dev_controls.hidden_apps') }}</label>
        <textarea :id="`hidden-packages-${deviceId}`" v-model="packages" rows="4" class="input w-full font-mono text-xs" :placeholder="$t('dev_controls.packages_hint')" @input="dirty = true" />
        <p class="text-xs text-slate-500">{{ t('dev_controls.packages_hint') }}</p>
        <button class="btn-primary" :disabled="!dirty" @click="save">{{ busy ? t('dev_controls.verifying') : t('dev_controls.save') }}</button>
      </fieldset>
      <p class="text-xs text-slate-500">{{ t('dev_controls.elevation_description') }}</p>
      <details v-if="state.actual" class="text-xs text-slate-500">
        <summary class="cursor-pointer">{{ t('dev_controls.actual') }} · {{ state.reported_at ? new Date(state.reported_at).toLocaleString() : '—' }}</summary>
        <dl class="mt-2 grid grid-cols-2 gap-2">
          <template v-for="key in toggleKeys" :key="key"><dt>{{ t(`dev_controls.${key}`) }}</dt><dd>{{ state.actual[key] ? t('dev_controls.on') : t('dev_controls.off') }}</dd></template>
          <dt>{{ t('dev_controls.hidden_apps') }}</dt><dd class="break-all">{{ state.actual.hidden_packages.join(', ') || '—' }}</dd>
        </dl>
      </details>
    </template>
    <button class="btn-secondary" :disabled="busy" @click="load">{{ t('dev_controls.refresh') }}</button>
  </section>
</template>
<script setup lang="ts">
import {computed, onMounted, onUnmounted, ref} from 'vue'
import {useI18n} from 'vue-i18n'
import api from '../api'
import {devElevation, devStateStatus, type DevSettings, type DevState} from '../devControls'
const props = defineProps<{deviceId: string; blocked: boolean}>()
const {t} = useI18n()
const state = ref<DevState | null>(null)
const draft = ref<DevSettings>({dev_mode: false, bypass_blocking: false, stealth_mode: false, hidden_packages: []})
const toggleKeys = ['dev_mode', 'bypass_blocking', 'stealth_mode'] as const
const packages = ref(''), dirty = ref(false), busy = ref(false), error = ref('')
const elevation = devElevation()
const status = computed(() => state.value ? devStateStatus(state.value) : 'pending')
// Polling never replaces a draft. CAS rejects a save based on an older revision.
let draftRevision = 0, timer: ReturnType<typeof setInterval> | undefined
function accept(value: DevState) {
  state.value = value
  if (!dirty.value) { draft.value = {...value.desired}; packages.value = value.desired.hidden_packages.join('\n'); draftRevision = value.revision }
}
async function load() {
  try { accept((await api.get(`/teacher/devices/${props.deviceId}/dev-controls`)).data.data); error.value = '' }
  catch { error.value = t('dev_controls.load_failed') }
}
async function save() {
  busy.value = true; error.value = ''
  try {
    const token = await elevation.get()
    const settings = {...draft.value, hidden_packages: [...new Set(packages.value.split(/[\s,]+/).filter(Boolean))].sort()}
    const result = await api.patch(`/teacher/devices/${props.deviceId}/dev-controls`, {expected_revision: draftRevision, settings}, {headers: {'X-Dev-Control-Elevation': token}})
    dirty.value = false; accept(result.data.data)
  } catch (failure: any) {
    const code = failure.response?.data?.error
    if (code === 'stale_revision') {
      dirty.value = false
      await load()
      error.value = t('dev_controls.stale_revision')
    } else {
      if (code === 'remote_elevation_expired') elevation.clear()
      error.value = t(code === 'dev_access_blocked' ? 'dev_controls.blocked' : code === 'invalid_hidden_packages' ? 'dev_controls.invalid_packages' : 'dev_controls.save_failed')
    }
  } finally { busy.value = false }
}
onMounted(() => { void load(); timer = setInterval(() => { if (!busy.value) void load() }, 10000) })
onUnmounted(() => { clearInterval(timer); elevation.clear() })
</script>
