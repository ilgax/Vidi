<template>
  <section class="space-y-3 rounded-md border p-3 dark:border-slate-700" data-testid="profile-integrity">
    <div class="flex items-center justify-between"><h3 class="font-semibold">{{ t('profile_integrity.title') }}</h3>
      <button class="btn-secondary" :disabled="busy" @click="refresh">{{ t('profile_integrity.refresh') }}</button></div>
    <p v-if="error" role="alert">{{ t('profile_integrity.' + error) }}</p>
    <p>{{ t('profile_integrity.' + (data?.repair_enabled ? 'enabled' : 'disabled')) }}</p>
    <div v-for="profile in data?.profiles" :key="profile.identifier" class="space-y-1 border-t pt-2 dark:border-slate-700">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <strong>{{ t('profile_integrity.' + (profile.ownership === 'bootstrap' ? 'bootstrap' : 'relay')) }}</strong>
        <span>{{ t('profile_integrity.' + profile.state) }}</span>
        <button v-if="canRepair(profile)" class="btn-secondary" :disabled="busy || !data?.repair_enabled" @click="repair">{{ t('profile_integrity.repair') }}</button>
      </div>
      <p class="text-xs">{{ t('profile_integrity.desired') }}: {{ t('profile_integrity.desired_' + (profile.desired ?? 'unknown')) }}</p>
      <p class="text-xs text-slate-500">{{ t('profile_integrity.last') }}: {{ profile.last_profile_list_at ? new Date(profile.last_profile_list_at).toLocaleString() : '—' }}</p>
      <p v-if="profile.ownership === 'bootstrap' && profile.state === 'drifted'" class="text-amber-700 dark:text-amber-300">{{ t('profile_integrity.bootstrap_warning') }}</p>
      <details v-if="profile.ownership === 'bootstrap'"><summary>{{ t('profile_integrity.observed') }}</summary>
        <p v-for="(value, key) in profile.dimensions" :key="key">{{ t('profile_integrity.' + key) }}: {{ t('profile_integrity.' + value) }}</p>
        <p class="text-xs text-slate-500">{{ t('profile_integrity.limitation') }}</p>
      </details>
    </div>
    <IOSProfileRepairRollout :device-id="deviceId" :effective-enabled="data?.repair_enabled" :reload-integrity="load" />
  </section>
</template>
<script setup lang="ts">
import { onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../api'
import IOSProfileRepairRollout from './IOSProfileRepairRollout.vue'
const props = defineProps<{ deviceId: string }>()
const { t } = useI18n()
type Profile = { desired?: string; identifier: string; ownership: 'managed' | 'bootstrap'; state: string; repair_needed: boolean; last_profile_list_at?: string; dimensions?: Record<string, string> }
const data = ref<{ profiles: Profile[]; repair_enabled: boolean } | null>(null)
const busy = ref(false), error = ref('')
let version = 0
const path = () => `/teacher/devices/${props.deviceId}/ios`
function canRepair(p: Profile) { return p.ownership === 'managed' && p.repair_needed && ['missing', 'outdated', 'repair_failed'].includes(p.state) }
async function load() {
  const current = version
  try { const response = await api.get(path() + '/profile-integrity'); if (current === version) { data.value = response.data.data; error.value = '' } }
  catch { if (current === version) { data.value = null; error.value = 'load_error' } throw new Error('Profile integrity unavailable') }
}
async function action(suffix: string) {
  if (busy.value) return
  const current = version
  busy.value = true; error.value = ''
  try { await api.post(path() + suffix); if (current === version) await load() }
  catch { if (current === version) error.value = 'repair_error' }
  finally { if (current === version) busy.value = false }
}
const repair = () => action('/profile-repair')
const refresh = () => action('/refresh')
watch(() => props.deviceId, () => { version++; data.value = null; busy.value = false; void load().catch(() => {}) }, { immediate: true })
const poll = setInterval(() => { if (!busy.value) void load().catch(() => {}) }, 30000)
onUnmounted(() => { version++; clearInterval(poll) })
</script>
