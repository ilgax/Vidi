<template>
  <section class="rounded-md border border-slate-200 bg-white p-4 space-y-4 shadow-sm dark:border-slate-800 dark:bg-slate-900" data-testid="ios-relay">
    <div class="flex items-center justify-between"><h2 class="font-semibold">{{ text.title }}</h2><button class="btn-secondary text-xs" :disabled="busy" @click="refresh">{{ text.refresh }}</button></div>
    <p v-if="error" role="alert" class="text-sm text-amber-700 dark:text-amber-300">{{ text.error }}</p>
    <p v-if="requested" role="status" class="text-xs text-slate-500">{{ text.requested }}</p>
    <p v-if="requestFailed" role="alert" class="text-xs text-amber-700 dark:text-amber-300">{{ text.requestFailed }}</p>
    <template v-if="status">
      <p class="text-sm">{{ label(status.desired.mode) }} · {{ text.profile }}: {{ label(status.profile_state) }}</p>
      <p v-if="status.health !== status.desired.mode" class="text-sm" role="status">{{ label(status.health) }}</p>
      <p v-if="relayOff" class="text-xs text-slate-500">{{ status.desired.mode === 'disabled_by_fleet' ? text.offByFleet : text.offByDevice }}</p>
      <p v-if="status.authentication !== 'dedicated_pkcs12'" role="alert" class="rounded bg-amber-50 p-3 text-sm text-amber-900 dark:bg-amber-950 dark:text-amber-200">{{ label(status.authentication) }}</p>
      <p class="text-xs text-slate-500">{{ text.last }}: {{ status.last_authenticated_at ? new Date(status.last_authenticated_at).toLocaleString() : text.none }}</p>
      <div class="space-y-2 border-t pt-3 dark:border-slate-700">
        <label class="text-sm">{{ text.override }}<select v-model="override" class="input mt-1" :disabled="busy"><option value="inherit">{{ text.inherit }}</option><option value="enabled">{{ text.enabled }}</option><option value="disabled">{{ text.disabled }}</option></select></label>
        <button class="btn-secondary" :disabled="busy" @click="saveOverride">{{ text.save }}</button>
        <details v-if="config" class="text-sm"><summary class="cursor-pointer">{{ text.fleet }}</summary>
          <form class="space-y-3 pt-3" @submit.prevent="saveConfig">
            <label class="flex gap-2"><input v-model="config.fleet_enabled" type="checkbox" :disabled="busy" />{{ text.fleetEnabled }}</label>
            <label class="block">{{ text.endpoint }}<input :value="config.endpoint" class="input mt-1" readonly /></label>
            <label class="block">{{ text.certificateDays }}<input v-model.number="config.certificate_days" class="input mt-1" type="number" min="7" max="90" required :disabled="busy" /></label>
            <label class="block">{{ text.renewDays }}<input v-model.number="config.renew_before_days" class="input mt-1" type="number" min="1" :max="Math.min(14, (config.certificate_days ?? 30) - 1)" required :disabled="busy" /></label>
            <label class="block">{{ text.exclusions }}<textarea v-model="exclusions" class="input mt-1" rows="3" maxlength="4096" :disabled="busy" /></label>
            <p class="text-xs text-slate-500">{{ text.escape }}</p><button class="btn-secondary" :disabled="busy">{{ text.saveFleet }}</button>
          </form>
        </details>
      </div>
    </template>
    <div class="border-t pt-4 space-y-3 dark:border-slate-700">
      <h3 class="font-semibold">{{ text.activity }}</h3><p class="text-xs text-slate-500">{{ text.privacy }}</p>
      <p v-if="!activity || activity.source !== 'relay'" class="text-sm text-slate-500">{{ text.empty }}</p>
      <template v-else>
        <p class="text-sm">{{ text.upload }}: {{ bytes(totals.uploaded) }} · {{ text.download }}: {{ bytes(totals.downloaded) }}</p>
        <svg v-if="series.length" viewBox="0 0 720 100" class="w-full h-28" role="img" :aria-label="text.chart"><rect v-for="(point, index) in series" :key="point.start" :x="index * 720 / series.length" :y="100 - point.height" :width="Math.max(1, 720 / series.length - 1)" :height="point.height" fill="currentColor" class="text-sky-600"><title>{{ new Date(point.start).toLocaleString() }}: {{ bytes(point.bytes) }}</title></rect></svg>
        <p class="text-xs text-slate-500">{{ text.chart }}</p>
        <!-- Switch on the card's own width: the five-column table needs about 48rem,
             which portrait tablets and phones do not give this card. -->
        <div class="@container">
        <ul class="divide-y divide-slate-100 rounded-md border border-slate-200 @3xl:hidden dark:divide-slate-800 dark:border-slate-800" data-testid="relay-destinations-stacked">
          <li v-for="row in destinations" :key="row.name" class="px-3 py-2 text-sm">
            <p class="break-all font-medium">{{ row.name }}</p>
            <p class="mt-0.5 text-xs tabular-nums text-slate-500">{{ text.upload }} {{ bytes(row.uploaded) }} · {{ text.download }} {{ bytes(row.downloaded) }} · {{ text.allowed }} {{ row.allowed }} · {{ text.blocked }} {{ row.blocked }}</p>
          </li>
        </ul>
        <div class="hidden overflow-x-auto @3xl:block"><table class="w-full text-sm text-left"><thead><tr><th>{{ text.destination }}</th><th>{{ text.upload }}</th><th>{{ text.download }}</th><th>{{ text.allowed }}</th><th>{{ text.blocked }}</th></tr></thead><tbody><tr v-for="row in destinations" :key="row.name" class="border-t dark:border-slate-700"><td class="py-2 break-all">{{ row.name }}</td><td>{{ bytes(row.uploaded) }}</td><td>{{ bytes(row.downloaded) }}</td><td>{{ row.allowed }}</td><td>{{ row.blocked }}</td></tr></tbody></table></div>
        </div>
        <p v-if="activity.truncated" class="text-xs text-amber-700">{{ text.truncated }}</p>
      </template>
      <p class="text-xs text-slate-500">{{ text.dns }}</p>
    </div>
  </section>
</template>
<script setup lang="ts">
import {computed, onUnmounted, ref, watch} from 'vue'
import {useI18n} from 'vue-i18n'
import api from '../api'
import {submitDeviceOperation} from '../composables/useDeviceOperations'
import {relayCopy, relayStateLabel, type RelayStatus, type RelayConfig, type RelayActivity, activitySummary} from '../iosRelay'
const props = defineProps<{deviceId: string}>()
const {locale} = useI18n()
const text = computed(() => relayCopy(locale.value))
const label = (value: string) => relayStateLabel(locale.value, value)
const status = ref<RelayStatus | null>(null), config = ref<RelayConfig | null>(null), activity = ref<RelayActivity | null>(null)
const override = ref('inherit'), exclusions = ref(''), busy = ref(false), error = ref(false), requested = ref(false), requestFailed = ref(false)
const relayOff = computed(() => status.value?.desired.mode === 'disabled_by_fleet' || status.value?.desired.mode === 'disabled_by_override')
const summary = computed(() => activitySummary(activity.value?.buckets ?? []))
const totals = computed(() => summary.value.totals), destinations = computed(() => summary.value.destinations), series = computed(() => summary.value.series)
const bytes = (n: number) => n < 1024 ? `${n} B` : n < 1048576 ? `${(n / 1024).toFixed(1)} KB` : `${(n / 1048576).toFixed(1)} MB`
let generation = 0
async function load() {
  const current = ++generation
  busy.value = true; error.value = false
  try {
    // Each source renders independently: an activity or configuration outage
    // must not hide the device status and override controls.
    const [s, a, c] = await Promise.allSettled([api.get(`/teacher/devices/${props.deviceId}/relay`), api.get(`/teacher/devices/${props.deviceId}/network-activity`), api.get('/teacher/relay/config')])
    if (current !== generation) return
    // Core wraps every JSON response in {data: ...}.
    const payload = <T,>(result: PromiseSettledResult<{data: {data?: T}}>) => result.status === 'fulfilled' ? result.value.data?.data ?? null : null
    const nextStatus = payload<RelayStatus>(s), nextActivity = payload<RelayActivity>(a), nextConfig = payload<RelayConfig>(c)
    if (nextStatus?.desired) { status.value = nextStatus; override.value = nextStatus.desired.override }
    if (nextActivity) activity.value = nextActivity
    if (nextConfig) { config.value = {...nextConfig, certificate_days: nextConfig.certificate_days || 30, renew_before_days: nextConfig.renew_before_days || 7}; exclusions.value = (nextConfig.additional_excluded_domains ?? []).join('\n') }
    error.value = !nextStatus?.desired || !nextActivity || !nextConfig
  } catch { if (current === generation) error.value = true
  } finally { if (current === generation) busy.value = false }
}
async function saveOverride() { busy.value = true; error.value = false; try { await api.put(`/teacher/devices/${props.deviceId}/relay`, {override: override.value}); await load() } catch { error.value = true } finally { busy.value = false } }
async function saveConfig() { if (!config.value) return; busy.value = true; error.value = false; try { await api.put('/teacher/relay/config', {...config.value, additional_excluded_domains: exclusions.value.split(/[\n,]/).map(s => s.trim()).filter(Boolean)}); await load() } catch { error.value = true } finally { busy.value = false } }
// The iPad answers asynchronously, so re-read a few times after asking it.
const FOLLOW_UPS = [10_000, 30_000, 60_000]
let followUps: ReturnType<typeof setTimeout>[] = []
function clearFollowUps() { followUps.forEach(clearTimeout); followUps = [] }
async function refresh() {
  const device = props.deviceId
  clearFollowUps(); requested.value = false; requestFailed.value = false
  try {
    // Same request as the iOS Management refresh: a fresh ProfileList and, if stale, DeviceInformation.
    await submitDeviceOperation(device, 'ios_status', `/teacher/devices/${encodeURIComponent(device)}/ios/refresh`)
    if (device !== props.deviceId) return
    requested.value = true
    followUps = FOLLOW_UPS.map(delay => setTimeout(() => { if (device === props.deviceId) void load() }, delay))
  } catch { if (device === props.deviceId) requestFailed.value = true }
  await load()
}
watch(() => props.deviceId, () => { clearFollowUps(); status.value = null; activity.value = null; config.value = null; requested.value = false; requestFailed.value = false; void load() }, {immediate: true})
onUnmounted(clearFollowUps)
</script>
