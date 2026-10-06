<template>
  <div class="student-detail-page space-y-6">
    <p v-if="detailsResource.error.value" role="status" class="text-xs text-amber-700">{{ $t('app.data_stale') }}</p>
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
        <section v-if="activeTab === 'devices'" class="space-y-3">
          <div class="flex flex-wrap items-center justify-between gap-3">
            <h2 class="section-title">{{ $t('student_detail.devices.title') }}</h2>
          </div>
          <div v-if="!devices.some(device => device.enrollment_status === 'enrolled')" class="bg-white dark:bg-slate-900 p-10 rounded-xl border border-slate-200 dark:border-slate-800 shadow-sm text-center space-y-3">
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
                  class="font-semibold text-brand-600 dark:text-brand-300 hover:text-brand-700 dark:hover:text-brand-200 transition-colors"
                >
                  {{ deviceDisplayName(d) }}
                </RouterLink>
                <div class="flex flex-wrap items-center gap-2">
                  <span v-if="d.management_status === 'offline'" class="badge-gray">{{ $t('app.management.offline') }}</span>
                  <span v-else class="badge-green">{{ $t('app.management.online') }}</span>
                  <span :class="dnsStatusBadge(d.dns_status)">{{ dnsStatusLabel(d.dns_status) }}</span>
                  <span v-if="d.vpn_suspected" class="badge-red">{{ $t('app.risk.vpn_suspected') }}</span>
                  <span v-if="d.enrollment_status !== 'removed' && appIsOutdated(d.app_update)" class="badge-yellow">{{ $t('app_update.outdated') }}</span>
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

        <section v-if="activeTab === 'policies'" class="space-y-3">
          <div class="flex items-center justify-between">
            <h2 class="section-title">{{ $t('student_detail.schedules.title') }}</h2>
            <button @click="showAddSchedule = true" class="text-xs font-medium text-brand-600 dark:text-brand-300 hover:text-brand-700 dark:hover:text-brand-200 transition-colors">{{ $t('student_detail.schedules.add') }}</button>
          </div>
          <div v-if="schedules.length === 0" class="text-sm text-slate-500 dark:text-slate-400 bg-white dark:bg-slate-900 p-10 rounded-xl border border-slate-200 dark:border-slate-800 shadow-sm text-center">{{ $t('student_detail.schedules.empty') }}</div>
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
        <RouterLink v-if="activeTab === 'activity'" class="text-action" :to="{path: '/activity/overview', query: {student_id: id}}">{{ $t('activity.view_all') }} →</RouterLink>
        <IncidentSummary v-if="activeTab === 'alerts'" :student-id="id" dense />
      </div>
      <IssueTokenDialog :developer="auth.effectiveRole === 'dev'" v-if="showIssue" :student-id="id" :student-name="studentName" @close="showIssue = false" />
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
import { appIsOutdated, type AppUpdateStatus } from '../teacherDevice'
import { ref, computed, onMounted, onUnmounted, watch, toRaw } from 'vue'
import {useRefreshResource, currentResourceKey} from '../composables/useRefreshResource'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import api from '../api'
import {useWsStore} from '../stores/ws'
import { deviceDisplayName } from '../deviceDisplay'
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
  app_update?: AppUpdateStatus | null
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
const actingId = ref<string | null>(null)
const lastActivity = computed(() => devices.value.flatMap(d => [d.last_dns_at, d.last_management_checkin ?? d.last_checkin]).filter((v): v is string => !!v && Number.isFinite(Date.parse(v))).sort((a, b) => Date.parse(b) - Date.parse(a))[0])
watch(activeTab, tab => {if (tab === 'activity') void router.replace({path: '/activity/overview', query: {student_id: id, window: 'today'}})}, {immediate: true})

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
function reconcileReads() {detailsResource.fenceRead()}
async function load() {detailsResource.fenceRead(); await detailsResource.readNow()}
const wsStore = useWsStore()
wsStore.on('device_health', reconcileReads, {student: id})
wsStore.on('reconcile', reconcileReads)
wsStore.on('resync_required', reconcileReads)
onUnmounted(() => {wsStore.off('device_health', reconcileReads); wsStore.off('reconcile', reconcileReads); wsStore.off('resync_required', reconcileReads)})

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
  return new Date(iso).toLocaleString(undefined, {dateStyle: 'medium', timeStyle: 'short'})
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
