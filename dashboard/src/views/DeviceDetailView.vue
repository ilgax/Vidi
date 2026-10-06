<template>
  <div class="space-y-4">
    <RouterLink to="/students" class="back-link"
      >&larr; {{ t('nav.students') }}</RouterLink
    >
    <div v-if="loading" class="skeleton h-40" role="status">
      <span class="sr-only">{{ t('activity.loading') }}</span>
    </div>
    <p v-else-if="!device" class="card" role="alert">
      {{ t('device_detail.script.err_load') }}
      <button class="text-action" @click="load">{{ t('btn.refresh') }}</button>
    </p>
    <template v-else>
      <header
        class="page-header flex flex-wrap items-start justify-between gap-3"
      >
        <div class="min-w-0">
          <h1 class="page-title break-words">
            {{ deviceDisplayName(device) }}
          </h1>
          <RouterLink
            class="text-action text-sm"
            :to="'/students/' + device.student_id"
            >{{ studentName }}</RouterLink
          >
        </div>
        <div class="flex flex-wrap gap-2">
          <span
            :class="
              device.management_status === 'online'
                ? 'badge-green'
                : 'badge-gray'
            "
            >{{ t('app.management.' + device.management_status) }}</span
          ><span
            v-if="device.enrollment_status === 'removed'"
            class="badge-gray"
            >{{ t('app.enrollment.removed') }}</span
          >
        </div>
      </header>
      <UiTabs
        id="device-tabs"
        v-model="activeTab"
        :label="t('device_ia.sections')"
        :tabs="tabs"
        class="device-tabs"
      />
      <div
        id="device-tabs-panel"
        role="tabpanel"
        :aria-labelledby="'device-tabs-' + activeTab"
        tabindex="0"
        class="space-y-4"
      >
        <template v-if="activeTab === 'overview'">
          <div class="grid gap-4 xl:grid-cols-2">
            <section class="card">
              <h2 class="compact-heading">{{ t('device_ia.device') }}</h2>
              <dl class="mt-5 grid grid-cols-2 gap-5 text-base sm:grid-cols-3">
                <div>
                  <dt class="compact-label">
                    {{ t('device_detail.info.platform') }}
                  </dt>
                  <dd class="capitalize">{{ device.platform }}</dd>
                </div>
                <div>
                  <dt class="compact-label">
                    {{ t('device_detail.info.model') }}
                  </dt>
                  <dd>
                    {{
                      device.ios?.model ||
                      device.model ||
                      t('app.not_available')
                    }}
                  </dd>
                </div>
                <div v-if="device.ios?.os_version || device.os_version">
                  <dt class="compact-label">
                    {{ t('device_detail.info.os_version') }}
                  </dt>
                  <dd>
                    {{
                      device.ios?.os_version ||
                      device.os_version ||
                      t('app.not_available')
                    }}
                  </dd>
                </div>
                <div v-if="isDev ? device.app_update && device.app_update.status !== 'unknown' : appIsOutdated(device.app_update)">
                  <dt class="compact-label">
                    {{ t('app_update.app_version') }}
                  </dt>
                  <dd class="flex flex-wrap items-center gap-2">
                    <span v-if="isDev && device.app_update?.version_code">{{ device.app_update.version || '—' }} ({{ device.app_update.version_code }})</span>
                    <span v-else-if="isDev">{{ t('app_update.not_reported') }}</span>
                    <span v-if="device.app_update?.status === 'required' && isDev" class="badge-red">{{ t('app_update.required') }}</span>
                    <span v-else-if="appIsOutdated(device.app_update)" class="badge-yellow">{{ t('app_update.outdated') }}</span>
                    <span v-else-if="device.app_update?.status === 'current'" class="badge-green">{{ t('app_update.current') }}</span>
                    <span v-if="isDev && device.app_update?.restricted_version_code" class="badge-red">{{ t('app_update.restricted') }}</span>
                    <button
                      v-if="isDev && device.enrollment_status === 'enrolled' && (device.app_update?.restricted_version_code || appIsOutdated(device.app_update))"
                      type="button"
                      class="btn-secondary px-2 py-1 text-xs"
                      :disabled="restrictionSaving"
                      @click="toggleUpdateRestriction"
                    >{{ device.app_update?.restricted_version_code ? t('app_update.lift_restriction') : t('app_update.restrict') }}</button>
                  </dd>
                </div>
                <div>
                  <dt class="compact-label">
                    {{ t('device_detail.info.last_checkin') }}
                  </dt>
                  <dd>
                    {{
                      relative(
                        device.last_management_checkin ?? device.last_checkin,
                      )
                    }}
                  </dd>
                </div>
                <div v-if="device.enrolled_at">
                  <dt class="compact-label">
                    {{ t('device_detail.info.enrolled') }}
                  </dt>
                  <dd>{{ formatDeviceDate(device.enrolled_at, locale) }}</dd>
                </div>
                <div v-if="device.ios?.battery_level != null">
                  <dt class="compact-label">
                    {{ t('device_detail.ios.battery') }}
                  </dt>
                  <dd>{{ Math.round(device.ios.battery_level * 100) }}%</dd>
                </div>
              </dl>
            </section>
            <TeacherProtectionPanel
              :device="device"
              :status="protection"
              compact
            />
          </div>
          <section class="card">
            <div class="flex flex-wrap items-center justify-between gap-2">
              <h2 class="compact-heading">{{ t('activity.recent') }}</h2>
              <RouterLink
                class="text-action"
                :to="activityLocation('overview', id)"
                >{{ t('activity.view_all') }} →</RouterLink
              >
            </div>
            <p v-if="activityError" class="py-3 text-sm" role="alert">
              {{ t('activity.error') }}
              <button class="text-action" @click="loadRecent">
                {{ t('btn.refresh') }}
              </button>
            </p>
            <ActivityFeed v-else :items="recent" compact />
          </section>
          <section class="card">
            <div class="flex flex-wrap items-center justify-between gap-2">
              <h2 class="compact-heading">{{ t('device_ia.apps') }}</h2>
              <RouterLink class="text-action" :to="`/devices/${id}/apps`"
                >{{ t('device_ia.view_apps') }} →</RouterLink
              >
            </div>
            <p class="mt-3 text-sm text-slate-500">
              {{
                appsSummary?.count != null
                  ? t('device_ia.app_count', { count: appsSummary.count })
                  : t('device_ia.apps_unknown')
              }}<span v-if="appsSummary?.refreshed_at">
                · {{ relative(appsSummary.refreshed_at) }}</span
              >
            </p>
          </section>
        </template>
        <template v-else-if="activeTab === 'apps'">
          <section class="card space-y-3">
            <div class="flex flex-wrap items-center justify-between gap-2">
              <h2 class="compact-heading">{{ t('device_ia.apps') }}</h2>
              <button
                v-if="device.platform === 'ios'"
                class="btn-secondary"
                :disabled="iosAppsWorking || iosAppsRefreshing"
                @click="refreshIOSApps"
              >
                {{
                  iosAppsWorking
                    ? t('device_detail.ios.working')
                    : iosAppsRefreshing
                      ? t('device_detail.ios.refreshing')
                      : t('device_detail.ios.refresh_apps')
                }}</button
              ><button
                v-else
                class="btn-secondary"
                :disabled="androidRefreshing"
                @click="refreshAndroidApps"
              >
                {{ t('btn.refresh') }}
              </button>
            </div>
            <p
              v-if="device.platform === 'android'"
              class="text-xs text-slate-500"
            >
              {{ t('device_ia.android_apps') }}
            </p>
            <p
              v-if="iosAppsRefreshing && iosApps.length"
              class="text-xs text-slate-500"
              role="status"
            >
              {{ t('device_detail.ios.showing_cached_apps') }}
            </p>
            <p
              v-if="
                device.platform === 'ios' &&
                device.ios?.installed_apps_timestamp &&
                !iosAppsRefreshing
              "
              class="text-xs text-slate-500"
            >
              {{ t('device_detail.ios.states_by_field.success') }} ·
              {{ relative(device.ios.installed_apps_timestamp) }}
            </p>
            <p v-if="appsError" role="alert" class="text-sm">
              {{ t('device_detail.ios.err_apps') }}
            </p>
            <div v-if="iosAppsLoading || appsLoading" class="skeleton h-20" />
            <ul
              v-else-if="appRows.length"
              class="divide-y divide-slate-100 dark:divide-slate-800"
            >
              <li
                v-for="app in appRows"
                :key="app.id"
                class="flex flex-wrap items-center justify-between gap-2 py-3 text-sm"
              >
                <div class="min-w-0">
                  <p class="font-medium break-words">{{ app.name }}</p>
                  <p class="break-all text-xs text-slate-500">{{ app.id }}</p>
                </div>
                <div class="flex flex-wrap items-center gap-2">
                  <span v-if="app.version" class="text-xs text-slate-500">{{
                    app.version
                  }}</span
                  ><span v-if="app.restricted" class="badge-yellow">{{
                    t('device_ia.policy_applies')
                  }}</span
                  ><RouterLink
                    class="text-action"
                    :to="`/devices/${id}/settings`"
                    >{{ t('device_ia.manage') }}</RouterLink
                  >
                </div>
              </li>
            </ul>
            <p
              v-else-if="!iosAppsRefreshing"
              class="py-5 text-center text-sm text-slate-500"
            >
              {{
                t(
                  device.ios?.installed_apps_timestamp
                    ? 'device_detail.ios.apps_empty'
                    : 'device_ia.apps_unknown',
                )
              }}
            </p>
          </section>
          <DeviceAppHistoryPanel
            :key="id"
            :device-id="id"
            :platform="device.platform"
          />
          <IOSCompliancePanel
            v-if="device.platform === 'ios'"
            :device-id="id"
          />
        </template>
        <template v-else-if="activeTab === 'protection'">
          <TeacherProtectionPanel
            :device="device"
            :status="protection"
            :busy="checking"
            @retry="retryProtection"
          />
          <IncidentSummary :device-id="id" />
        </template>
        <template v-else-if="activeTab === 'settings'">
          <section class="card">
            <form
              class="flex flex-wrap items-end gap-3"
              @submit.prevent="rename"
            >
              <label class="min-w-0 flex-1"
                ><span class="field-label">{{
                  t('device_ia.device_name')
                }}</span
                ><input
                  v-model="name"
                  class="input w-full"
                  maxlength="200" /></label
              ><button class="btn-secondary" :disabled="saving">
                {{ t('btn.save') }}
              </button>
            </form>
          </section>
          <DeviceRemoteManagement :device="device" />
          <AppBlockingPanel :key="id" :fixed-device="device" />
        </template>
      </div>
      <template v-if="activeTab === 'apps'">
        <DeviceOperationStatus :device-id="id" :kind="device.platform === 'ios' ? 'ios_inventory' : 'screen_time'" />
        <p v-if="inventoryReadError" role="status">{{ t('device_detail.ios.err_apps') }}</p>
        <p v-if="inventoryUnconfirmed" role="status">{{ t('device_operations.observation_ended') }}</p>
      </template>
      <RouterLink
        v-if="isDev"
        class="text-action text-xs"
        :to="`/operations/devices/${id}`"
        >{{ t('device_ia.internal') }}</RouterLink
      >
    </template>
  </div>
</template>
<script setup lang="ts">
import { computed, ref, onMounted, onUnmounted, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import api from '../api'
import {useDeviceOperations, submitDeviceOperation} from '../composables/useDeviceOperations'
import DeviceOperationStatus from '../components/DeviceOperationStatus.vue'
import type { Device, TeacherProtection } from '../teacherDevice'
import { appIsOutdated } from '../teacherDevice'
import {
  activityLocation,
  deviceSections,
  type ActivityEvent,
} from '../activityNavigation'
import { deviceDisplayName } from '../deviceDisplay'
import { formatDeviceDate, formatRelativeTime } from '../deviceDetailFormatting'
import { useAuthStore } from '../stores/auth'
import { useWsStore } from '../stores/ws'
import { useToast } from '../composables/useToast'
import { useIOSDeviceApps } from '../composables/useIOSDeviceApps'
import { shouldAutoRequestScreenTime } from '../screenTimeRefresh'
import UiTabs from '../components/UiTabs.vue'
import TeacherProtectionPanel from '../components/TeacherProtectionPanel.vue'
import ActivityFeed from '../components/ActivityFeed.vue'
import DeviceRemoteManagement from '../components/DeviceRemoteManagement.vue'
import AppBlockingPanel from '../components/AppBlockingPanel.vue'
import IOSCompliancePanel from '../components/IOSCompliancePanel.vue'
import DeviceAppHistoryPanel from '../components/DeviceAppHistoryPanel.vue'
import IncidentSummary from '../components/IncidentSummary.vue'
const route = useRoute(),
  router = useRouter(),
  { t, locale } = useI18n(),
  auth = useAuthStore(),
  ws = useWsStore(),
  toast = useToast()
const id = route.params.id as string
const operations = useDeviceOperations(id)
const device = ref<Device | null>(null),
  loading = ref(true),
  studentName = ref(''),
  protection = ref<TeacherProtection | null>(null)
const recent = ref<ActivityEvent[]>([]),
  activityError = ref(false),
  checking = ref(false),
  name = ref(''),
  saving = ref(false)
const appsSummary = ref<{
  count: number | null
  refreshed_at: string | null
} | null>(null)
const appsLoading = ref(false),
  appsError = ref(false),
  androidRefreshing = ref(false)
interface AppPolicy {
  package_name: string
  app_label?: string
  observed?: boolean
  rules: Record<string, { effective_mode?: string }>
}
const catalog = ref<AppPolicy[]>([])
const {
  iosApps,
  iosAppsWorking,
  iosAppsRefreshing,
  iosAppsLoading,
  inventoryReadError,
  inventoryUnconfirmed,
  loadIOSApps,
  startIOSAppsRefresh,
  refreshIOSApps,
} = useIOSDeviceApps(id, device)
const isDev = computed(
  () => auth.effectiveRole === 'dev' && !auth.impersonateUser,
)
const activeTab = computed({
  get: () =>
    deviceSections.includes(route.params.section as any)
      ? String(route.params.section)
      : 'overview',
  set: (section) => {
    void router.push(`/devices/${id}/${section}`)
  },
})
const tabs = computed(() =>
  deviceSections.map((section) => ({
    id: section,
    label: t('device_ia.' + section),
  })),
)
const appRows = computed(() =>
  (device.value?.platform === 'ios'
    ? iosApps.value.map((a) => ({
        id: a.bundle_id,
        name: a.name,
        version: a.version,
      }))
    : catalog.value
        .filter((a) => a.observed)
        .map((a) => ({
          id: a.package_name,
          name: a.app_label || a.package_name,
          version: null,
        }))
  ).map((a) => ({
    ...a,
    restricted: Object.values(
      catalog.value.find((c) => c.package_name === a.id)?.rules ?? {},
    ).some((rule) => rule.effective_mode === 'configured'),
  })),
)
const now = ref(Date.now())
let relativeClock: ReturnType<typeof setInterval> | undefined
let disposed = false,
  appsLoaded = false,
  androidPoll: ReturnType<typeof setInterval> | undefined,
  healthTimer: ReturnType<typeof setTimeout> | undefined
const relative = (value: string | null) =>
  formatRelativeTime(value, now.value, {
    justNow: t('device_detail.relative.just_now'),
    minutesAgo: (n) => t('device_detail.relative.minutes', { minutes: n }),
    hoursAgo: (n) => t('device_detail.relative.hours', { hours: n }),
    daysAgo: (n) => t('device_detail.relative.days', { days: n }),
    unavailable: t('device_detail.info.none'),
  })
async function loadRecent() {
  try {
    const r = await api.get('/teacher/activity/recent', {
      params: { device_id: id },
    })
    if (!disposed) {
      recent.value = r.data.data.items.slice(0, 5)
      activityError.value = false
    }
  } catch {
    if (!disposed) activityError.value = true
  }
}
async function loadProtection() {
  try {
    const r = await api.get(`/teacher/devices/${id}/protection`)
    if (!disposed)
      protection.value = ['healthy', 'device', 'vidi', 'offline'].includes(
        r.data.data?.classification,
      )
        ? r.data.data
        : null
  } catch {
    if (!disposed) protection.value = null
  }
}
async function loadSummary() {
  try {
    const r = await api.get(`/teacher/devices/${id}/apps-summary`)
    if (!disposed) appsSummary.value = r.data.data
  } catch {
    if (!disposed) appsSummary.value = null
  }
}
async function loadApps() {
  if (!device.value || disposed) return
  appsLoading.value = true
  appsError.value = false
  // The installed inventory is independent of the app policy catalog. A
  // catalog read failure must not prevent iOS inventory from loading.
  const inventory = device.value.platform === 'ios' ? loadIOSApps() : null
  try {
    const r = await api.get('/teacher/app-blocking', {
      params: {
        platform: device.value.platform,
        device_id: id,
        include_attempts: false,
      },
    })
    if (!disposed) catalog.value = r.data.data.apps ?? []
    await inventory
    appsLoaded = true
  } catch {
    if (!disposed) appsError.value = true
  } finally {
    if (!disposed) appsLoading.value = false
  }
}
function observeAndroidApps() {
  androidRefreshing.value = true
  operations.fenceRead()
  operations.observe(60_000)
}
watch(() => operations.snapshot.value?.operations.filter(o => o.kind === 'screen_time').map(o => `${o.operation_id}:${o.version}:${o.state}`).join(','), value => {
  if (!value || device.value?.platform !== 'android') return
  const pending = operations.snapshot.value?.operations.some(o => o.kind === 'screen_time' && !o.terminal)
  androidRefreshing.value = Boolean(pending)
  if (!pending) {
    appsLoaded = false
    void loadSummary()
    if (activeTab.value === 'apps') void loadApps()
  }
})
watch(operations.observing, active => {if (!active) androidRefreshing.value = false})
async function refreshAndroidApps() {
  if (androidRefreshing.value || document.hidden) return
  androidRefreshing.value = true
  try {
    await submitDeviceOperation(id, 'screen_time', `/teacher/devices/${id}/screen-time/requests`)
    if (!disposed) observeAndroidApps()
  } catch {
    androidRefreshing.value = false
    toast.add(t('device_ia.action_error'))
  }
}
async function autoRefreshAndroid() {
  try {
    const r = await api.get(`/teacher/devices/${id}/screen-time?summary=true`, {signal: new AbortController().signal})
    if (disposed) return
    const data = r.data.data
    if (data.pending_request) observeAndroidApps()
    else if (shouldAutoRequestScreenTime(data.snapshot?.completed_at, false, false)) await refreshAndroidApps()
  } catch { /* Cached state remains available. */ }
}
async function retryProtection() {
  checking.value = true
  try {
    if (
      device.value?.platform === 'ios' &&
      ['healthy', 'device'].includes(protection.value?.classification ?? '')
    )
      await submitDeviceOperation(id, 'ios_status', `/teacher/devices/${id}/ios/refresh`)
    operations.fenceRead(); operations.observe(60_000)
    await loadProtection()
  } catch {
    toast.add(t('device_ia.action_error'))
  } finally {
    checking.value = false
  }
}
const restrictionSaving = ref(false)
async function toggleUpdateRestriction() {
  const update = device.value?.app_update
  if (!update) return
  const restricted = !update.restricted_version_code
  if (restricted && !window.confirm(t('app_update.restrict_confirm'))) return
  restrictionSaving.value = true
  try {
    const r = await api.put(`/teacher/devices/${id}/update-restriction`, { restricted })
    update.restricted_version_code = r.data.data?.restricted_version_code ?? null
  } catch {
    toast.add(t('device_ia.action_error'))
  } finally {
    restrictionSaving.value = false
  }
}
async function rename() {
  saving.value = true
  try {
    await api.put(`/teacher/devices/${id}`, { name: name.value })
    if (device.value) device.value.name = name.value
  } catch {
    toast.add(t('device_ia.action_error'))
  } finally {
    saving.value = false
  }
}
async function load() {
  loading.value = true
  try {
    const r = await api.get(`/teacher/devices/${id}`)
    if (disposed) return
    device.value = r.data.data
    name.value = device.value?.name ?? ''
    const student = await api.get(
      `/teacher/students/${device.value!.student_id}`,
    )
    if (disposed) return
    studentName.value = [student.data.data.name, student.data.data.surname]
      .filter(Boolean)
      .join(' ')
    if (activeTab.value === 'overview') await Promise.all([loadProtection(), loadRecent(), loadSummary()])
    else if (activeTab.value === 'protection') await loadProtection()
    if (device.value?.enrollment_status === 'enrolled') {
      if (device.value.platform === 'ios')
        void startIOSAppsRefresh({ silent: true })
      else void autoRefreshAndroid()
    }
    if (activeTab.value === 'apps') await loadApps()
  } catch {
    if (!disposed) device.value = null
  } finally {
    if (!disposed) loading.value = false
  }
}
function healthChanged(data: unknown) {
  if ((data as { device_id?: string })?.device_id !== id || healthTimer) return
  healthTimer = setTimeout(() => {
    healthTimer = undefined
    if (activeTab.value === 'overview' || activeTab.value === 'protection') void loadProtection()
    if (activeTab.value === 'overview') { void loadSummary(); void loadRecent() }
    if (activeTab.value === 'apps') void loadApps()
    else appsLoaded = false
  }, 500)
}
watch(activeTab, (tab) => {
  if (tab === 'apps' && !appsLoaded) void loadApps()
  if (tab === 'overview') { void loadRecent(); void loadSummary(); void loadProtection() }
  if (tab === 'protection') void loadProtection()
})
watch(iosAppsRefreshing, (next, previous) => {
  if (!next && previous && activeTab.value === 'overview') void loadSummary()
})
onMounted(() => {
  relativeClock = setInterval(() => {
    now.value = Date.now()
  }, 30000)
  void load()
  ws.on('device_health', healthChanged, {device: id})
  ws.on('screen_time_result', healthChanged, {device: id})
})
onUnmounted(() => {
  disposed = true
  clearInterval(relativeClock)
  clearInterval(androidPoll)
  clearTimeout(healthTimer)
  ws.off('device_health', healthChanged)
  ws.off('screen_time_result', healthChanged)
})
</script>
<style scoped>
.device-tabs {
  flex-wrap: wrap;
  overflow: visible;
}
@media (max-width: 480px) {
  .device-tabs {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
  .device-tabs :deep(button) {
    min-width: 0;
    justify-content: center;
  }
}
</style>
