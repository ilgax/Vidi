<template>
  <div class="space-y-6">
    <!-- Breadcrumbs -->
    <div class="flex items-center gap-2">
      <RouterLink to="/students" class="text-sm font-medium text-slate-500 dark:text-slate-400 hover:text-slate-800 dark:hover:text-slate-200 transition-colors">&larr; {{ $t('student_detail.breadcrumbs.students') }}</RouterLink>
      <span class="text-slate-300 dark:text-slate-600">/</span>
      <span class="text-sm font-semibold text-slate-900 dark:text-slate-100">{{ studentName }}</span>
    </div>

    <!-- Skeleton loading -->
    <template v-if="loading">
      <div class="grid grid-cols-1 md:grid-cols-2 gap-6">
        <div class="space-y-3">
          <div class="skeleton h-4 w-20"></div>
          <div v-for="i in 2" :key="i" class="bg-white dark:bg-slate-900 border border-slate-200 dark:border-slate-800 shadow-sm rounded-md p-5 space-y-3">
            <div class="skeleton h-4 w-32"></div>
            <div class="grid grid-cols-2 gap-2">
              <div class="skeleton h-3 w-full"></div>
              <div class="skeleton h-3 w-full"></div>
            </div>
          </div>
        </div>
        <div class="space-y-3">
          <div class="skeleton h-4 w-36"></div>
          <div class="skeleton h-16 w-full rounded-md shadow-sm"></div>
        </div>
      </div>
    </template>

    <template v-else-if="student">
      <div class="grid grid-cols-1 md:grid-cols-2 gap-6">
        <!-- Devices -->
        <section class="space-y-3">
          <h2 class="text-xs font-semibold text-slate-500 dark:text-slate-400 uppercase tracking-wider">{{ $t('student_detail.devices.title') }}</h2>
          <div v-if="devices.length === 0" class="text-sm text-slate-500 dark:text-slate-400 italic bg-white dark:bg-slate-900 p-6 rounded-md border border-slate-200 dark:border-slate-800 shadow-sm text-center">{{ $t('student_detail.devices.empty') }}</div>
          <div v-else class="space-y-3">
            <div
              v-for="d in devices"
              :key="d.id"
              class="bg-white dark:bg-slate-900 border border-slate-200 dark:border-slate-800 shadow-sm rounded-md p-5 space-y-4 transition-colors hover:border-slate-300 dark:hover:border-slate-700"
            >
              <div class="flex items-center justify-between border-b border-slate-100 dark:border-slate-800 pb-3">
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
                <button
                  @click="unenroll(d.id)"
                  :disabled="actingId === d.id"
                  class="text-xs font-medium text-rose-500 hover:text-rose-700 dark:hover:text-rose-400 ml-auto transition-colors disabled:opacity-50 disabled:pointer-events-none"
                >
                  {{ $t('student_detail.devices.unenroll') }}
                </button>
              </div>
            </div>
          </div>
        </section>

        <!-- Schedules -->
        <section class="space-y-3">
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
              <button @click="deleteSchedule(s.id)" class="text-slate-400 hover:text-rose-500 transition-colors p-2" :title="$t('student_detail.schedules.delete')" :aria-label="$t('student_detail.schedules.delete')">
                <svg xmlns="http://www.w3.org/2000/svg" class="h-4 w-4" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                  <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M19 7l-.867 12.142A2 2 0 0116.138 21H7.862a2 2 0 01-1.995-1.858L5 7m5 4v6m4-6v6m1-10V4a1 1 0 00-1-1h-4a1 1 0 00-1 1v3M4 7h16" />
                </svg>
              </button>
            </div>
          </div>
        </section>
      </div>

      <!-- Stats & Logs -->
      <section class="space-y-4">
        <h2 class="text-xs font-semibold text-slate-500 dark:text-slate-400 uppercase tracking-wider">{{ $t('student_detail.stats.title') }}</h2>

        <div v-if="!stats" class="text-sm text-slate-500 dark:text-slate-400 italic bg-white dark:bg-slate-900 p-6 rounded-md border border-slate-200 dark:border-slate-800 shadow-sm text-center">{{ $t('student_detail.stats.empty') }}</div>

        <div v-else class="grid grid-cols-1 md:grid-cols-2 lg:grid-cols-3 gap-6">
          <div class="bg-white dark:bg-slate-900 border border-slate-200 dark:border-slate-800 shadow-sm rounded-md p-5 flex flex-col justify-between">
            <div class="text-sm font-semibold text-slate-700 dark:text-slate-300 truncate mb-4">
              {{ studentName }}
            </div>
            <div class="grid grid-cols-2 gap-3 mb-4">
              <div class="bg-slate-50 dark:bg-slate-800/50 rounded-md p-3 text-center border border-slate-100 dark:border-slate-700/50">
                <div class="text-[10px] font-semibold text-slate-400 uppercase tracking-wider mb-1">{{ $t('student_detail.stats.queries') }}</div>
                <div class="text-xl font-bold text-slate-900 dark:text-white">{{ stats.total }}</div>
              </div>
              <div class="bg-rose-50 dark:bg-rose-900/10 rounded-md p-3 text-center border border-rose-100 dark:border-rose-800/30">
                <div class="text-[10px] font-semibold text-rose-500 uppercase tracking-wider mb-1">{{ $t('student_detail.stats.blocked') }}</div>
                <div class="text-xl font-bold text-rose-600 dark:text-rose-400">{{ stats.blocked }}</div>
              </div>
            </div>
            <div class="text-xs font-medium text-slate-400 text-center">{{ $t('student_detail.stats.block_rate', { rate: blockRate(stats) }) }}</div>
          </div>
        </div>

        <BrowsingActivityPanel
          v-if="androidDeviceIds.length"
          :student-id="id"
          :device-ids="androidDeviceIds"
        />

        <!-- DNS Logs -->
        <div class="space-y-3 pt-2">
          <div class="flex items-center justify-between">
            <h3 class="text-xs font-semibold text-slate-500 dark:text-slate-400 uppercase tracking-wider">{{ $t('student_detail.live.title') }}</h3>
            <span class="inline-flex items-center gap-1.5 text-[10px] uppercase tracking-wider font-semibold text-emerald-600 dark:text-emerald-400 bg-emerald-100 dark:bg-emerald-900/30 px-2 py-0.5 rounded-full border border-emerald-200 dark:border-emerald-800/50"><span class="w-1.5 h-1.5 rounded-full bg-emerald-500 animate-pulse"></span> {{ $t('student_detail.live.streaming') }}</span>
          </div>
          <div class="bg-white dark:bg-slate-900 border border-slate-200 dark:border-slate-800 shadow-sm rounded-md overflow-hidden">
            <table class="w-full text-sm text-left">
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
      </section>

      <!-- Active Alerts -->
      <section v-if="alerts.length > 0" class="space-y-3 pt-4">
        <h2 class="text-xs font-semibold text-slate-500 dark:text-slate-400 uppercase tracking-wider">{{ $t('student_detail.alerts.title') }}</h2>
        <div class="space-y-3">
          <div
            v-for="a in alerts"
            :key="a.id"
            class="bg-rose-50 dark:bg-rose-900/10 border border-rose-200 dark:border-rose-800/30 shadow-sm rounded-md p-4 flex flex-wrap items-center gap-4 justify-between"
          >
            <div>
              <div class="text-sm font-bold text-rose-700 dark:text-rose-400 capitalize mb-1 tracking-tight">
                {{ a.type.replace('_', ' ') }}
              </div>
              <div class="text-xs font-medium text-rose-500/80 dark:text-rose-400/70">
                {{ $t('student_detail.alerts.meta', { score: a.score, time: fmtDate(a.triggered_at) }) }}
              </div>
            </div>
            <button
              @click="acknowledgeAlert(a.id)"
              :disabled="actingId === a.id"
              class="text-xs font-semibold bg-white dark:bg-slate-800 border border-rose-200 dark:border-rose-800/50 shadow-sm text-rose-700 dark:text-rose-400 px-3 py-1.5 rounded hover:bg-rose-50 dark:hover:bg-slate-700 transition-colors disabled:opacity-50 disabled:pointer-events-none"
            >
              {{ $t('student_detail.alerts.acknowledge') }}
            </button>
          </div>
        </div>
      </section>

      <!-- Add schedule modal -->
      <div v-if="showAddSchedule" class="fixed inset-0 bg-slate-900/50 backdrop-blur-sm flex items-center justify-center z-50 p-4">
        <div class="bg-white dark:bg-slate-900 rounded-lg border border-slate-200 dark:border-slate-800 shadow-xl p-6 w-full max-w-sm space-y-5">
          <h3 class="font-semibold text-lg text-slate-900 dark:text-white tracking-tight">{{ $t('student_detail.schedules.modal.title') }}</h3>
          <div class="grid grid-cols-2 gap-5">
            <div>
              <label class="block text-xs font-semibold text-slate-500 dark:text-slate-400 uppercase tracking-wider mb-2">{{ $t('student_detail.schedules.modal.start_time') }}</label>
              <input v-model="newStart" type="time" class="input shadow-sm" />
            </div>
            <div>
              <label class="block text-xs font-semibold text-slate-500 dark:text-slate-400 uppercase tracking-wider mb-2">{{ $t('student_detail.schedules.modal.end_time') }}</label>
              <input v-model="newEnd" type="time" class="input shadow-sm" />
            </div>
          </div>
          <div>
            <label class="block text-xs font-semibold text-slate-500 dark:text-slate-400 uppercase tracking-wider mb-3">{{ $t('student_detail.schedules.modal.days') }}</label>
            <div class="flex flex-wrap justify-between gap-2">
              <button
                v-for="val in DAY_ORDER"
                :key="val"
                @click="toggleDay(val)"
                :aria-label="fullDayLabel(val)"
                class="w-10 h-10 text-xs font-semibold rounded-full border transition-all shadow-sm"
                :class="newDays.includes(val)
                  ? 'bg-blue-600 dark:bg-blue-500 text-white border-blue-600 dark:border-blue-500 ring-2 ring-blue-600/20 ring-offset-1 dark:ring-offset-slate-900'
                  : 'bg-white dark:bg-slate-800 border-slate-200 dark:border-slate-700 text-slate-500 dark:text-slate-400 hover:border-slate-300 dark:hover:border-slate-600'"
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
      </div>
    </template>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, onMounted, onUnmounted } from 'vue'
import { useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import api from '../api'
import BrowsingActivityPanel from '../components/BrowsingActivityPanel.vue'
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
const id = route.params.id as string
const toast = useToast()
const confirm = useConfirm()
const { t } = useI18n()

const loading = ref(true)
const student = ref<Student | null>(null)
const devices = ref<Device[]>([])
const schedules = ref<Schedule[]>([])
const stats = ref<DNSStats | null>(null)
const dnsLogs = ref<DNSLog[]>([])
const alerts = ref<Alert[]>([])
const actingId = ref<string | null>(null)
const androidDeviceIds = computed(() => devices.value.filter((device) => device.platform === 'android').map((device) => device.id))

const wsStore = useWsStore()

let dnsRaf: number | null = null
let lastFlush = performance.now()
const dnsBuffer: (DNSLog & { device_id: string })[] = []

function flushDns() {
  if (dnsBuffer.length === 0) {
    dnsRaf = null
    return
  }
  dnsLogs.value.unshift(...dnsBuffer)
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

wsStore.on('dns_log', handleWsDns)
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

async function load() {
  loading.value = true
  try {
    const [sRes, dRes, schRes, stRes, lRes, aRes] = await Promise.all([
      api.get(`/teacher/students/${id}`),
      api.get('/teacher/devices'),
      api.get('/teacher/schedules'),
      api.get('/teacher/dns-stats', { params: { student_id: id } }),
      api.get('/teacher/dns-logs', { params: { student_id: id, limit: 10 } }),
      api.get('/teacher/alerts'),
    ])

    student.value = sRes.data.data
    devices.value = (dRes.data.data as Device[]).filter(d => d.student_id === id)
    schedules.value = (schRes.data.data as Schedule[]).filter(s => s.student_id === id)
    stats.value = stRes.data.data ?? null
    dnsLogs.value = lRes.data.data.items || []
    alerts.value = (aRes.data.data as Alert[]).filter(a => devices.value.some(d => d.id === a.device_id))
  } catch (e: any) {
    toast.add(t('student_detail.script.err_load'))
  } finally {
    loading.value = false
  }
}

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

async function acknowledgeAlert(alertId: string) {
  actingId.value = alertId
  try {
    await api.put(`/teacher/alerts/${alertId}`, { acknowledged: true })
    alerts.value = alerts.value.filter(a => a.id !== alertId)
  } catch (e: any) {
    toast.add(t('student_detail.script.err_ack'))
  } finally {
    actingId.value = null
  }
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
