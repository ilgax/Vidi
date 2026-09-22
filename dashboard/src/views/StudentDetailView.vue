<template>
  <div class="student-detail-page space-y-6">
    <p v-if="detailsResource.error.value || feedResource.error.value || feedResource.snapshot.value && feedResource.stale.value" role="status" class="text-xs text-amber-700">{{ $t('app.data_stale') }}</p>
    <p v-if="statsResource.error.value || statsResource.snapshot.value && statsResource.stale.value" role="status" class="text-xs text-amber-700">{{ $t('home.analytics.incomplete') }}</p>
    <RouterLink to="/students" class="back-link">&larr; {{ $t('student_detail.breadcrumbs.students') }}</RouterLink>
    <div v-if="loading" role="status" class="space-y-4"><span class="sr-only">{{ $t('incidents.loading') }}</span><div class="skeleton h-16" /><div class="skeleton h-64" /></div>
    <template v-else-if="student">
      <header class="student-identity page-header">
        <span class="student-avatar identity-avatar">{{ studentName.split(' ').map(part => part[0]).slice(0, 2).join('') }}</span>
        <div class="identity-copy"><h1 class="page-title">{{ studentName }}</h1><p class="page-description">{{ $t('refinement.device_count', { count: devices.filter(d => d.enrollment_status === 'enrolled').length }) }}<span v-if="lastActivity"> · {{ $t('refinement.last_activity', { time: fmtDate(lastActivity) }) }}</span></p></div>
        <div class="identity-actions"><button class="btn-primary" @click="showIssue = true"><UiIcon name="plus" />{{ $t('console.enroll_device') }}</button><OverflowMenu :label="$t('refinement.actions_for', { name: studentName })" :items="[{ id: 'policies', label: $t('student_detail.schedules.title') }, { id: 'alerts', label: $t('incidents.title') }]" @select="activeTab = $event" /></div>
      </header>
      <StudentTransfer v-if="auth.user?.role === 'dev' && !auth.impersonateUser" :student-id="id" :student-name="studentName" @transferred="load" />
      <UiTabs id="student-tabs" v-model="activeTab" :label="$t('refinement.student_sections')" :tabs="studentTabs" />
      <div id="student-tabs-panel" role="tabpanel" :aria-labelledby="'student-tabs-' + activeTab" tabindex="0" class="student-tab-panel">
        <template v-if="activeTab === 'overview'">
          <div class="student-overview-grid">
            <section class="surface"><div class="surface-heading"><h2>{{ $t('refinement.protection_devices') }}</h2><button class="text-action" @click="activeTab = 'devices'">{{ $t('refinement.view_devices') }}</button></div>
              <div v-for="d in devices" :key="d.id" class="device-summary-row"><div><UiIcon name="device" /><RouterLink :to="'/devices/' + d.id">{{ deviceDisplayName(d) }}</RouterLink></div><div><span :class="d.management_status === 'online' ? 'badge-green' : 'badge-gray'">{{ $t('app.management.' + d.management_status) }}</span><span :class="dnsStatusBadge(d.dns_status)">{{ dnsStatusLabel(d.dns_status) }}</span><span v-if="d.enrollment_status === 'removed'" class="badge-gray">{{ $t('app.enrollment.removed') }}</span><span v-if="d.vpn_suspected" class="badge-red">{{ $t('app.risk.vpn_suspected') }}</span></div></div>
              <p v-if="!devices.length" class="empty-state">{{ $t('student_detail.devices.no_enrollment') }}</p>
            </section>
            <section class="surface"><div class="surface-heading"><h2>{{ $t('home.analytics.range_today') }}</h2><UiIcon name="pulse" /></div><div v-if="stats" class="student-stats"><div><span>{{ $t('student_detail.stats.queries') }}</span><strong>{{ stats.total.toLocaleString() }}</strong></div><div><span>{{ $t('student_detail.stats.blocked') }}</span><strong>{{ stats.blocked.toLocaleString() }}</strong></div><p>{{ $t('student_detail.stats.block_rate', { rate: blockRate(stats) }) }}</p></div><p v-else class="empty-state">{{ $t('student_detail.stats.empty') }}</p></section>
          </div>
          <section class="surface schedule-summary"><div><h2>{{ $t('student_detail.schedules.title') }}</h2><p v-if="!schedules.length">{{ $t('student_detail.schedules.empty') }}</p><p v-for="schedule in schedules" :key="schedule.id">{{ fmtDays(schedule.days_of_week) }} · {{ schedule.start_time.slice(0, 5) }}–{{ schedule.end_time.slice(0, 5) }}</p></div><button class="text-action" @click="activeTab = 'policies'">{{ $t('refinement.manage_schedule') }}</button></section>
          <IncidentSummary :student-id="id" dense />
        </template>
        <!-- Devices -->
        <section v-if="activeTab === 'devices'" class="space-y-3">
          <div class="flex flex-wrap items-center justify-between gap-3">
            <h2 class="text-xs font-semibold text-slate-500 dark:text-slate-400 uppercase tracking-wider">{{ $t('student_detail.devices.title') }}</h2>
          </div>
          <div v-if="!devices.some(device => device.enrollment_status === 'enrolled')" class="bg-white dark:bg-slate-900 p-6 rounded-md border border-slate-200 dark:border-slate-800 shadow-sm text-center space-y-3">
            <h3 class="font-semibold text-slate-900 dark:text-white">{{ $t('student_detail.devices.no_enrollment') }}</h3>
            <p class="text-sm text-slate-500 dark:text-slate-400">{{ $t('student_detail.devices.enrollment_help') }}</p>
            <button class="btn-primary" @click="showIssue = true">{{ $t('tokens.modal.issue.title') }}</button>
          </div>
          <div v-if="devices.length" class="student-device-grid">
            <div
              v-for="d in devices"
              :key="d.id"
              class="bg-white dark:bg-slate-900 border border-slate-200 dark:border-slate-800 shadow-sm rounded-md p-5 space-y-4 transition-colors hover:border-slate-300 dark:hover:border-slate-700"
            >
              <div class="flex flex-wrap gap-3 items-center justify-between border-b border-slate-100 dark:border-slate-800 pb-3">
                <RouterLink
                  :to="`/devices/${d.id}`"
                  class="font-semibold text-blue-600 dark:text-blue-400 hover:text-blue-700 dark:hover:text-blue-300 transition-colors"
                >
                  {{ deviceDisplayName(d) }}
                </RouterLink>
                <div class="flex flex-wrap items-center gap-2">
                  <span v-if="d.management_status === 'offline'" class="badge-gray">{{ $t('app.management.offline') }}</span>
                  <span v-else class="badge-green">{{ $t('app.management.online') }}</span>
                  <span :class="dnsStatusBadge(d.dns_status)">{{ dnsStatusLabel(d.dns_status) }}</span>
                  <span v-if="d.vpn_suspected" class="badge-red">{{ $t('app.risk.vpn_suspected') }}</span>
                  <span v-if="d.enrollment_status === 'removed'" class="badge-gray">{{ $t('app.enrollment.removed') }}</span>
                </div>
              </div>
              <div class="grid grid-cols-2 gap-y-3 gap-x-2 text-xs">
                <div class="text-slate-500 dark:text-slate-400">{{ $t('student_detail.devices.platform') }} <span class="font-medium text-slate-900 dark:text-slate-100 capitalize">{{ d.platform }}</span></div>
                <div class="text-slate-500 dark:text-slate-400">{{ $t('student_detail.devices.last_checkin') }} <span class="font-medium text-slate-900 dark:text-slate-100">{{ (d.last_management_checkin ?? d.last_checkin) ? fmtDate(d.last_management_checkin ?? d.last_checkin!) : $t('student_detail.devices.never') }}</span></div>
              <div class="text-slate-500 dark:text-slate-400">{{ $t('student_detail.devices.asn') }} <span class="font-medium text-slate-900 dark:text-slate-100">{{ d.last_asn ?? $t('app.not_available') }}</span></div>
              <div class="text-slate-500 dark:text-slate-400">{{ $t('student_detail.devices.ip_type') }} <span class="font-medium text-slate-900 dark:text-slate-100">{{ ipTypeLabel(d.last_ip_type) }}</span></div>
              </div>
              <div class="flex items-center gap-3 pt-1">
                <span v-if="d.blocked_count > 0" class="badge-red">{{ d.blocked_count }} {{ $t('student_detail.devices.blocked') }}</span>
                <OverflowMenu class="ml-auto" :label="$t('refinement.actions_for', { name: deviceDisplayName(d) })" :items="[{ id: 'unenroll', label: $t('student_detail.devices.unenroll'), destructive: true, disabled: actingId === d.id }]" @select="unenroll(d.id)" />
              </div>
            </div>
          </div>
        </section>

        <!-- Schedules -->
        <section v-if="activeTab === 'policies'" class="space-y-3">
          <div class="flex items-center justify-between">
            <h2 class="text-xs font-semibold text-slate-500 dark:text-slate-400 uppercase tracking-wider">{{ $t('student_detail.schedules.title') }}</h2>
            <button @click="showAddSchedule = true" class="text-xs font-medium text-blue-600 dark:text-blue-400 hover:text-blue-700 dark:hover:text-blue-300 transition-colors">{{ $t('student_detail.schedules.add') }}</button>
          </div>
          <div v-if="schedules.length === 0" class="text-sm text-slate-500 dark:text-slate-400 italic bg-white dark:bg-slate-900 p-6 rounded-md border border-slate-200 dark:border-slate-800 shadow-sm text-center">{{ $t('student_detail.schedules.empty') }}</div>
          <div v-else class="space-y-3">
            <div
              v-for="s in schedules"
              :key="s.id"
              class="bg-white dark:bg-slate-900 border border-slate-200 dark:border-slate-800 shadow-sm rounded-md p-4 flex items-center justify-between hover:border-slate-300 dark:hover:border-slate-700 transition-colors"
            >
              <div class="text-sm">
                <div class="font-semibold text-slate-900 dark:text-slate-100 mb-1">
                  {{ s.start_time.slice(0, 5) }} &mdash; {{ s.end_time.slice(0, 5) }}
                </div>
                <div class="text-xs font-medium text-slate-500 dark:text-slate-400">{{ fmtDays(s.days_of_week) }}</div>
              </div>
              <OverflowMenu :label="$t('refinement.actions_for', { name: $t('student_detail.schedules.title') })" :items="[{ id: 'delete', label: $t('student_detail.schedules.delete'), destructive: true }]" @select="deleteSchedule(s.id)" />
            </div>
          </div>
        </section>
        <section v-if="activeTab === 'activity'" class="space-y-4">
        <div class="flex flex-wrap items-center justify-between gap-3">
          <div class="flex rounded-lg border border-slate-200 p-0.5 dark:border-slate-700" role="group" :aria-label="$t('student_detail.activity.categories')">
            <button
              v-for="option in activityCategories"
              :key="option.value"
              type="button"
              :class="activityCategory === option.value ? 'rounded-md bg-slate-900 px-2.5 py-1 text-xs font-semibold text-white dark:bg-slate-100 dark:text-slate-900' : 'rounded-md px-2.5 py-1 text-xs font-medium text-slate-500 hover:text-slate-800 dark:text-slate-400 dark:hover:text-slate-200'"
              :aria-pressed="activityCategory === option.value"
              @click="activityCategory = option.value"
            >
              {{ $t(option.labelKey) }}
            </button>
          </div>
          <div class="flex rounded-lg border border-slate-200 p-0.5 dark:border-slate-700" role="group" :aria-label="$t('student_detail.activity.range')">
            <button
              v-for="option in activityRanges"
              :key="option.value"
              type="button"
              :class="activityRange === option.value ? 'rounded-md bg-slate-900 px-2.5 py-1 text-xs font-semibold text-white dark:bg-slate-100 dark:text-slate-900' : 'rounded-md px-2.5 py-1 text-xs font-medium text-slate-500 hover:text-slate-800 dark:text-slate-400 dark:hover:text-slate-200'"
              :aria-pressed="activityRange === option.value"
              @click="activityRange = option.value"
            >
              {{ $t(option.labelKey) }}
            </button>
          </div>
        </div>

        <template v-if="activityCategory !== 'media'">
        <BrowsingActivityPanel
          v-if="androidDeviceIds.length"
          :student-id="id"
          :device-ids="androidDeviceIds"
          :since="activitySince"
          :until="activityUntil"
        />

        <!-- DNS Logs -->
        <div class="space-y-3 pt-2">
          <div class="flex items-center justify-between">
            <h3 class="text-xs font-semibold text-slate-500 dark:text-slate-400 uppercase tracking-wider">{{ $t('student_detail.live.title') }}</h3>
            <span class="inline-flex items-center gap-1.5" :class="wsStore.status === 'connected' ? 'badge-green' : 'badge-gray'"><span class="w-1.5 h-1.5 rounded-full" :class="wsStore.status === 'connected' ? 'bg-emerald-500' : 'bg-slate-400'"></span> {{ $t('app.' + wsStore.status) }}</span>
          </div>
          <div class="bg-white dark:bg-slate-900 border border-slate-200 dark:border-slate-800 shadow-sm rounded-md overflow-x-auto">
            <table class="w-full min-w-[640px] text-sm text-left">
              <thead class="bg-slate-50 dark:bg-slate-800/50 text-slate-500 dark:text-slate-400 text-xs uppercase tracking-wider font-semibold border-b border-slate-200 dark:border-slate-700/50">
                <tr>
                  <th class="px-5 py-3 w-24">{{ $t('student_detail.live.columns.time') }}</th>
                  <th class="px-5 py-3">{{ $t('student_detail.live.columns.domain') }}</th>
                  <th class="px-5 py-3">{{ $t('student_detail.live.columns.device') }}</th>
                  <th class="px-5 py-3 text-right">{{ $t('student_detail.live.columns.status') }}</th>
                </tr>
              </thead>
              <tbody class="divide-y divide-slate-100 dark:divide-slate-800/50">
                <tr v-for="l in dnsLogs" :key="l.id" class="even:bg-slate-50/50 dark:even:bg-slate-800/20 hover:bg-slate-50 dark:hover:bg-slate-800/40 transition-colors">
                  <td class="px-5 py-2.5 text-slate-400 dark:text-slate-500 text-xs whitespace-nowrap">{{ fmtDate(l.queried_at).split(', ')[1] }}</td>
                  <td class="px-5 py-2.5 text-slate-700 dark:text-slate-300 font-medium break-all">{{ l.domain }}</td>
                  <td class="px-5 py-2.5 text-slate-500 dark:text-slate-400 whitespace-nowrap">{{ deviceDisplayName(devices.find(d => d.id === l.device_id) ?? {}) || $t('student_detail.stats.device_fallback') }}</td>
                  <td class="px-5 py-2.5 text-right whitespace-nowrap">
                  <div v-if="l.blocked" class="flex justify-end items-center gap-2">
                      <span
                        v-if="l.block_categories?.length"
                        class="badge-yellow"
                        :title="l.block_categories.map(category => $t(`blocks.categories.names.${category}`)).join(', ')"
                      >{{ $t(`blocks.categories.names.${l.block_categories[0]}`) }}</span>
                      <span class="badge-red">{{ $t('student_detail.live.status_blocked') }}</span>
                    </div>
                  </td>
                </tr>
                <tr v-if="dnsLogs.length === 0">
                  <td colspan="4" class="px-5 py-12 text-center text-slate-400 dark:text-slate-500 italic">{{ $t('student_detail.live.waiting') }}</td>
                </tr>
              </tbody>
            </table>
          </div>
        </div>
        </template>

        <MediaActivityPanel
          v-if="activityCategory !== 'web' && androidDeviceIds.length"
          :student-id="id"
          :device-ids="androidDeviceIds"
          :since="activitySince"
          :until="activityUntil"
        />
        </section>
        <IncidentSummary v-if="activeTab === 'alerts'" :student-id="id" dense />
      </div>
      <IssueTokenDialog :developer="auth.effectiveRole === 'dev'" v-if="showIssue" :student-id="id" :student-name="studentName" @close="showIssue = false" />
      <!-- Add schedule modal -->
      <UiDialog v-if="showAddSchedule" :label="$t('student_detail.schedules.modal.title')" @close="showAddSchedule = false; scheduleError = ''">
        <div class="space-y-5">
          <h3 class="font-semibold text-lg text-slate-900 dark:text-white tracking-tight">{{ $t('student_detail.schedules.modal.title') }}</h3>
          <div class="grid grid-cols-2 gap-5">
            <div>
              <label class="block text-xs font-semibold text-slate-500 dark:text-slate-400 uppercase tracking-wider mb-2">{{ $t('student_detail.schedules.modal.start_time') }}</label>
              <input :aria-label="$t('student_detail.schedules.modal.start_time')" v-model="newStart" type="time" class="input shadow-sm" />
            </div>
            <div>
              <label class="block text-xs font-semibold text-slate-500 dark:text-slate-400 uppercase tracking-wider mb-2">{{ $t('student_detail.schedules.modal.end_time') }}</label>
              <input :aria-label="$t('student_detail.schedules.modal.end_time')" v-model="newEnd" type="time" class="input shadow-sm" />
            </div>
          </div>
          <div>
            <label class="block text-xs font-semibold text-slate-500 dark:text-slate-400 uppercase tracking-wider mb-3">{{ $t('student_detail.schedules.modal.days') }}</label>
            <div class="schedule-days">
              <button
                v-for="val in DAY_ORDER"
                :key="val"
                @click="toggleDay(val)"
                :aria-label="fullDayLabel(val)" :aria-pressed="newDays.includes(val)"
                class="schedule-day"
              >
                {{ dayLabel(val) }}
              </button>
            </div>
          </div>
          <p v-if="scheduleError" class="text-sm font-medium text-rose-600 dark:text-rose-400">{{ scheduleError }}</p>
          <div class="flex justify-end gap-3 pt-2">
            <button @click="showAddSchedule = false; scheduleError = ''" class="btn-secondary">{{ $t('btn.cancel') }}</button>
            <button @click="saveSchedule" :disabled="addingSchedule" class="btn-primary">
              {{ addingSchedule ? $t('student_detail.schedules.modal.btn_saving') : $t('student_detail.schedules.modal.btn_save') }}
            </button>
          </div>
        </div>
      </UiDialog>
    </template>
  </div>
</template>
<script setup lang="ts">
import OverflowMenu from '../components/OverflowMenu.vue'
import UiTabs from '../components/UiTabs.vue'
import UiDialog from '../components/UiDialog.vue'
import UiIcon from '../components/UiIcon.vue'
import IncidentSummary from '../components/IncidentSummary.vue'
import IssueTokenDialog from '../components/IssueTokenDialog.vue'
import StudentTransfer from '../components/StudentTransfer.vue'
import { useAuthStore } from '../stores/auth'
import { ref, computed, onMounted, onUnmounted, watch, toRaw } from 'vue'
import {useRefreshResource, acquireRefreshResource, currentResourceKey} from '../composables/useRefreshResource'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import api from '../api'
import BrowsingActivityPanel from '../components/BrowsingActivityPanel.vue'
import MediaActivityPanel from '../components/MediaActivityPanel.vue'
import { deviceDisplayName } from '../deviceDisplay'
import { useWsStore } from '../stores/ws'
import { useToast } from '../composables/useToast'
import { useConfirm } from '../composables/useConfirm'

interface Student {
  id: string
  name: string | null
  surname: string | null
}

interface Device {
  id: string
  udid: string
  name: string | null
  model: string | null
  platform: string
  enrollment_status: 'enrolled' | 'removed'
  management_status: 'online' | 'offline'
  dns_status: 'active' | 'silent' | 'degraded' | 'unknown'
  vpn_suspected: boolean
  last_checkin: string | null
  last_management_checkin: string | null
  last_dns_at: string | null
  last_ip_type: string | null
  last_asn: string | null
  blocked_count: number
  student_id: string
}

interface Schedule {
  id: string
  student_id: string
  days_of_week: number[]
  start_time: string
  end_time: string
}

interface DNSStats {
  total: number
  blocked: number
}

interface DNSLog {
  id: string
  domain: string
  blocked: boolean
  queried_at: string
  device_id: string
  block_reason?: 'manual' | 'category'
  block_categories?: string[]
}

interface Alert {
  id: string
  device_id: string
  type: string
  score: number
  triggered_at: string
}

const DAY_ORDER = [1, 2, 3, 4, 5, 6, 0] as const
const DAY_KEYS: Record<number, string> = {0: 'sun', 1: 'mon', 2: 'tue', 3: 'wed', 4: 'thu', 5: 'fri', 6: 'sat'}

const route = useRoute()
const auth = useAuthStore()
const id = route.params.id as string
const router = useRouter()
const tabIds = ['overview', 'devices', 'activity', 'policies', 'alerts']
const activeTab = computed({
  get: () => typeof route.query.tab === 'string' && tabIds.includes(route.query.tab) ? route.query.tab : 'overview',
  set: (tab: string) => { void router.replace({ query: { ...route.query, tab: tab === 'overview' ? undefined : tab } }) },
})
const studentTabs = computed(() => tabIds.map(id => ({ id, label: t('refinement.tabs.' + id) })))
const toast = useToast()
const confirm = useConfirm()
const { t } = useI18n()

const loading = ref(true)
const showIssue = ref(false)
const student = ref<Student | null>(null)
const devices = ref<Device[]>([])
const schedules = ref<Schedule[]>([])
const stats = ref<DNSStats | null>(null)
const dnsLogs = ref<DNSLog[]>([])
const alerts = ref<Alert[]>([])
const actingId = ref<string | null>(null)
const lastActivity = computed(() => devices.value.flatMap(d => [d.last_dns_at, d.last_management_checkin ?? d.last_checkin]).filter((v): v is string => !!v && Number.isFinite(Date.parse(v))).sort((a, b) => Date.parse(b) - Date.parse(a))[0])
const androidDeviceIds = computed(() => devices.value.filter((device) => device.platform === 'android').map((device) => device.id))

const activityCategories = [
  { value: 'all' as const, labelKey: 'student_detail.activity.filter_all' },
  { value: 'web' as const, labelKey: 'student_detail.activity.filter_web' },
  { value: 'media' as const, labelKey: 'student_detail.activity.filter_media' },
]
const activityRanges = [
  { value: 'today' as const, labelKey: 'student_detail.activity.range_today' },
  { value: '7d' as const, labelKey: 'student_detail.activity.range_7d' },
  { value: '30d' as const, labelKey: 'student_detail.activity.range_30d' },
]
const activityCategory = ref<'all' | 'web' | 'media'>('all')
const activityRange = ref<'today' | '7d' | '30d'>('today')
const activityBounds = computed(() => {
  const end = new Date()
  const start = new Date()
  start.setHours(0, 0, 0, 0)
  if (activityRange.value === '7d') start.setDate(start.getDate() - 6)
  if (activityRange.value === '30d') start.setDate(start.getDate() - 29)
  return { since: start.toISOString(), until: end.toISOString() }
})
const activitySince = computed(() => activityBounds.value.since)
const activityUntil = computed(() => activityBounds.value.until)

const wsStore = useWsStore()

let dnsRaf: number | null = null
let lastFlush = performance.now()
const dnsBuffer: (DNSLog & { device_id: string })[] = []

function flushDns() {
  if (dnsBuffer.length === 0) {
    dnsRaf = null
    return
  }
  const seen = new Set<string>()
  dnsLogs.value = [...dnsBuffer, ...dnsLogs.value].filter(row => {const key = String(row.id); if (seen.has(key)) return false; seen.add(key); return true})
  if (dnsLogs.value.length > 20) dnsLogs.value = dnsLogs.value.slice(0, 20)
  wsStore.pendingCount = Math.max(0, wsStore.pendingCount - dnsBuffer.length)
  dnsBuffer.length = 0
  dnsRaf = null
}

// Subscribe to this student's device events from the shared WebSocket store.
function handleWsDns(data: unknown) {
  const log = data as DNSLog & { device_id: string }
  if (devices.value.some(d => d.id === log.device_id)) {
    dnsBuffer.unshift(log)
    if (dnsBuffer.length > 20) dnsBuffer.length = 20
    
    if (!dnsRaf) {
      const loop = (time: number) => {
        if (time - lastFlush >= 500) {
          flushDns()
          lastFlush = time
        } else {
          dnsRaf = requestAnimationFrame(loop)
        }
      }
      dnsRaf = requestAnimationFrame(loop)
    }
  }
}

function handleWsAlert(data: unknown) {
  const a = data as Alert
  if (devices.value.some(d => d.id === a.device_id) && !alerts.value.find(x => x.id === a.id)) {
    alerts.value.unshift(a)
  }
}

wsStore.on('dns_log', handleWsDns, {student: id})
wsStore.on('alert', handleWsAlert)
onUnmounted(() => {
  wsStore.off('dns_log', handleWsDns)
  wsStore.off('alert', handleWsAlert)
  if (dnsRaf !== null) {
    cancelAnimationFrame(dnsRaf)
    dnsRaf = null
  }
})

const studentName = computed(() => {
  if (!student.value) return id
  const { name, surname } = student.value
  if (name && surname) return `${name} ${surname}`
  return name ?? surname ?? id
})

const detailsResource = useRefreshResource(currentResourceKey('student-details', id), {
  async read(signal) {
    const [sRes, dRes, schRes] = await Promise.all([
      api.get(`/teacher/students/${id}`, {signal}), api.get('/teacher/devices', {signal}), api.get('/teacher/schedules', {signal}),
    ])
    if (sRes.data?.data?.id !== id || !Array.isArray(dRes.data?.data) || !Array.isArray(schRes.data?.data)) throw new Error('Invalid student snapshot')
    return {student: sRes.data.data as Student, devices: (dRes.data.data as Device[]).filter(d => d.student_id === id), schedules: (schRes.data.data as Schedule[]).filter(s => s.student_id === id)}
  },
})
watch(detailsResource.snapshot, value => {
  student.value = value?.student ?? null; devices.value = structuredClone(toRaw(value?.devices ?? [])); schedules.value = value?.schedules ?? []
})
watch(detailsResource.loading, value => {loading.value = value}, {immediate: true})
const feedResource = useRefreshResource(currentResourceKey('student-dns-feed', id), {
  async read(signal) {
    const response = await api.get('/teacher/dns-logs', {params: {student_id: id, limit: 20}, signal})
    const rows = response.data?.data?.items
    if (!Array.isArray(rows) || rows.some(row => !row || typeof row.domain !== 'string' || !Number.isFinite(Date.parse(row.queried_at)))) throw new Error('Invalid DNS feed')
    return rows as DNSLog[]
  },
})
watch(feedResource.snapshot, rows => {if (rows) {dnsBuffer.length = 0; dnsLogs.value = rows}})
function createStatsResource() {
  const window = activityRange.value
  return acquireRefreshResource(currentResourceKey('student-dns-statistics', id, window), {
    async read(signal) {
      const response = await api.get('/teacher/dns-stats', {params: {student_id: id, window}, signal})
      const value = response.data?.data
      if (!value || !Number.isFinite(value.total) || !Number.isFinite(value.blocked) || value.total < 0 || value.blocked < 0) throw new Error('Invalid DNS statistics')
      return value as DNSStats
    }, coalesceMs: 1000,
  })
}
let statsResource = createStatsResource()
let stopStats = watch(statsResource.snapshot, value => {stats.value = value}, {immediate: true})
function refreshStats() {statsResource.refresh()}
function reconcileReads() {dnsBuffer.length = 0; detailsResource.fenceRead(); feedResource.fenceRead(); statsResource.fenceRead()}
async function load() {detailsResource.fenceRead(); await detailsResource.readNow(); feedResource.refresh(); statsResource.refresh()}
watch(activityRange, () => {stopStats(); statsResource.release(); stats.value = null; statsResource = createStatsResource(); stopStats = watch(statsResource.snapshot, value => {stats.value = value}, {immediate: true})})
wsStore.on('dns_statistics', refreshStats, {student: id})
wsStore.on('device_health', reconcileReads, {student: id}); wsStore.on('reconcile', reconcileReads); wsStore.on('resync_required', reconcileReads)
onUnmounted(() => {stopStats(); statsResource.release(); wsStore.off('device_health', reconcileReads); wsStore.off('dns_statistics', refreshStats); wsStore.off('reconcile', reconcileReads); wsStore.off('resync_required', reconcileReads); dnsBuffer.length = 0})

async function unenroll(deviceId: string) {
  if (!(await confirm.show(t('student_detail.script.confirm_unenroll')))) return
  actingId.value = deviceId
  try {
    await api.delete(`/teacher/devices/${deviceId}`)
    await load()
  } catch (e: any) {
    toast.add(t('student_detail.script.err_unenroll'))
  } finally {
    actingId.value = null
  }
}

const showAddSchedule = ref(false)
const newStart = ref('08:00')
const newEnd = ref('16:00')
const newDays = ref<number[]>([1,2,3,4,5])
const addingSchedule = ref(false)
const scheduleError = ref('')

function toggleDay(d: number) {
  if (newDays.value.includes(d)) {
    newDays.value = newDays.value.filter(x => x !== d)
  } else {
    newDays.value.push(d)
  }
}

async function saveSchedule() {
  if (newDays.value.length === 0) {
    scheduleError.value = t('student_detail.script.err_no_days')
    return
  }
  addingSchedule.value = true
  scheduleError.value = ''
  try {
    await api.post('/teacher/schedules', {
      student_id: id,
      days_of_week: newDays.value,
      start_time: newStart.value,
      end_time: newEnd.value,
    })
    showAddSchedule.value = false
    const { data } = await api.get('/teacher/schedules')
    schedules.value = (data.data as Schedule[]).filter(s => s.student_id === id)
  } catch (e: any) {
    scheduleError.value = t('student_detail.script.err_save_sch')
  } finally {
    addingSchedule.value = false
  }
}

async function deleteSchedule(scheduleId: string) {
  if (!(await confirm.show(t('refinement.confirm_delete_schedule'), t('btn.delete'), t('btn.cancel')))) return
  try {
    await api.delete(`/teacher/schedules/${scheduleId}`)
    schedules.value = schedules.value.filter(s => s.id !== scheduleId)
  } catch (e: any) {
    toast.add(t('student_detail.script.err_del_sch'))
  }
}

function fmtDays(days: number[]): string {
  return [...days]
    .sort((a, b) => DAY_ORDER.indexOf(a as 0 | 1 | 2 | 3 | 4 | 5 | 6) - DAY_ORDER.indexOf(b as 0 | 1 | 2 | 3 | 4 | 5 | 6))
    .map(dayLabel)
    .join(', ')
}

function dayLabel(day: number): string {
  return t(`days.short.${DAY_KEYS[day]}`)
}

function fullDayLabel(day: number): string {
  return t(`days.full.${DAY_KEYS[day]}`)
}

function blockRate(stats: DNSStats): string {
  if (stats.total === 0) return '0'
  return ((stats.blocked / stats.total) * 100).toFixed(1)
}

function fmtDate(iso: string): string {
  return new Date(iso).toLocaleString()
}

function dnsStatusBadge(status: string): string {
  const map: Record<string, string> = {
    active: 'badge-green',
    silent: 'badge-yellow',
    degraded: 'badge-orange',
    unknown: 'badge-gray',
  }
  return map[status] ?? 'badge-gray'
}

function dnsStatusLabel(status: string): string {
  return t(`app.dns_status.${status}`, status)
}

function ipTypeLabel(ipType: string | null): string {
  return ipType ? t(`app.ip_types.${ipType}`, ipType) : t('app.not_available')
}

onMounted(() => {
  load()
})
</script>

<style scoped>
</style>
