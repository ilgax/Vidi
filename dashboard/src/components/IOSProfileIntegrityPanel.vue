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
    <DeviceOperationStatus :device-id="deviceId" kind="ios_profile_repair" />
    <DeviceOperationStatus :device-id="deviceId" kind="ios_status" />
    <IOSProfileRepairRollout :device-id="deviceId" :effective-enabled="data?.repair_enabled" :reload-integrity="load" />
  </section>
</template>
<script setup lang="ts">
import {computed, effectScope, onUnmounted, ref, watch, type EffectScope} from 'vue'
import {useI18n} from 'vue-i18n'
import api from '../api'
import IOSProfileRepairRollout from './IOSProfileRepairRollout.vue'
import DeviceOperationStatus from './DeviceOperationStatus.vue'
import {currentResourceKey, useRefreshResource} from '../composables/useRefreshResource'
import {useDeviceOperations, submitDeviceOperation} from '../composables/useDeviceOperations'
import {useWsStore} from '../stores/ws'
const props = defineProps<{deviceId: string}>()
const {t} = useI18n()
type Profile = {desired?: string; identifier: string; ownership: 'managed' | 'bootstrap'; state: string; repair_needed: boolean; last_profile_list_at?: string; dimensions?: Record<string, string>}
type Integrity = {profiles: Profile[]; repair_enabled: boolean}
const data = ref<Integrity | null>(null)
const busy = ref(false), mutationError = ref(''), readError = ref(false)
const error = computed(() => mutationError.value || (readError.value ? 'load_error' : ''))
let version = 0, scope: EffectScope | undefined
let resource: ReturnType<typeof useRefreshResource<Integrity>> | undefined
let operations: ReturnType<typeof useDeviceOperations> | undefined
const path = () => `/teacher/devices/${encodeURIComponent(props.deviceId)}/ios`
function canRepair(p: Profile) {return p.ownership === 'managed' && p.repair_needed && ['missing', 'outdated', 'repair_failed'].includes(p.state)}
async function load() {await resource?.readNow()}
async function action(suffix: string) {
  if (busy.value) return
  const current = version
  busy.value = true; mutationError.value = ''
  try {
    await submitDeviceOperation(props.deviceId, suffix === '/refresh' ? 'ios_status' : 'ios_profile_repair', path() + suffix)
    if (current === version) {operations?.fenceRead(); operations?.observe(60_000); resource?.fenceRead()}
  } catch {if (current === version) mutationError.value = 'repair_error'}
  finally {if (current === version) busy.value = false}
}
const repair = () => action('/profile-repair')
const refresh = () => action('/refresh')
watch(() => props.deviceId, id => {
  version++; scope?.stop(); data.value = null; busy.value = false; readError.value = false; mutationError.value = ''
  if (!id) return
  scope = effectScope()
  scope.run(() => {
    resource = useRefreshResource(currentResourceKey('ios-profile-integrity', id), {
      async read(signal) {
        const response = await api.get(`/teacher/devices/${encodeURIComponent(id)}/ios/profile-integrity`, {signal})
        const value = response.data?.data
        if (!value || typeof value.repair_enabled !== 'boolean' || !Array.isArray(value.profiles) || value.profiles.some((p: Profile) => !p || typeof p.identifier !== 'string' || !['bootstrap', 'managed'].includes(p.ownership) || typeof p.state !== 'string' || typeof p.repair_needed !== 'boolean')) throw new Error('Invalid profile integrity')
        return value as Integrity
      }, passiveMs: 30_000,
    })
    operations = useDeviceOperations(id)
    watch(resource.snapshot, value => {data.value = value}, {immediate: true})
    watch(resource.error, value => {readError.value = Boolean(value)}, {immediate: true})
    watch(() => operations?.snapshot.value?.operations.filter(o => o.kind === 'ios_status' || o.kind === 'ios_profile_repair').map(o => `${o.operation_id}:${o.version}:${o.state}`).join(','), value => {if (value) resource?.refresh()})
  })
}, {immediate: true})
const ws = useWsStore()
const reconcile = () => resource?.fenceRead()
ws.on('reconcile', reconcile); ws.on('resync_required', reconcile)
onUnmounted(() => {version++; scope?.stop(); ws.off('reconcile', reconcile); ws.off('resync_required', reconcile)})
</script>
