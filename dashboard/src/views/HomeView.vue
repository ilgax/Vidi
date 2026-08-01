<template>
  <div class="space-y-6">
    <div class="flex items-center justify-between">
      <h2 class="text-xl font-semibold text-slate-900 dark:text-white tracking-tight">{{ $t('home.title') }}</h2>

      <div v-if="isDev" class="flex items-center space-x-3">
        <span class="text-sm font-medium text-slate-600 dark:text-slate-400">{{ $t('home.maintenance.title') }}</span>
        <button
          @click="toggleMaintenance"
          :disabled="maintenanceLoading"
          class="relative inline-flex h-6 w-11 shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-blue-500 focus:ring-offset-2 disabled:opacity-50 shadow-inner"
          :class="maintenanceOn ? 'bg-amber-500' : 'bg-slate-200 dark:bg-slate-700'"
        >
          <span
            aria-hidden="true"
            class="pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out"
            :class="maintenanceOn ? 'translate-x-5' : 'translate-x-0'"
          ></span>
        </button>
      </div>
    </div>

    <div v-if="maintenanceOn" class="bg-amber-50 dark:bg-amber-900/20 border border-amber-200 dark:border-amber-800/50 rounded-md p-4 text-sm text-amber-800 dark:text-amber-300 shadow-sm">
      <span class="font-semibold">{{ $t('home.maintenance.title') }} is Active.</span> {{ $t('home.maintenance.active_desc') }}
    </div>

    <!-- Skeleton loading -->
    <template v-if="loading">
      <div class="grid grid-cols-3 gap-6">
        <div v-for="i in 3" :key="i" class="bg-white dark:bg-slate-900 border border-slate-200 dark:border-slate-800 shadow-sm rounded-md p-5 space-y-3">
          <div class="skeleton h-3 w-16"></div>
          <div class="skeleton h-8 w-12"></div>
        </div>
      </div>
      <div class="bg-white dark:bg-slate-900 border border-slate-200 dark:border-slate-800 shadow-sm rounded-md p-5 space-y-4">
        <div class="skeleton h-4 w-32"></div>
        <div class="skeleton h-10 w-full"></div>
      </div>
    </template>

    <template v-else>
      <!-- Summary cards -->
      <div class="grid grid-cols-1 md:grid-cols-3 gap-6">
        <div class="bg-white dark:bg-slate-900 border border-slate-200 dark:border-slate-800 shadow-sm rounded-md p-5 flex flex-col justify-center">
          <div class="text-xs font-medium text-slate-500 dark:text-slate-400 uppercase tracking-wider mb-2">{{ $t('home.summary.students') }}</div>
          <div class="text-3xl font-bold text-slate-900 dark:text-white">{{ studentCount }}</div>
        </div>
        <div class="bg-white dark:bg-slate-900 border border-slate-200 dark:border-slate-800 shadow-sm rounded-md p-5 flex flex-col justify-center">
          <div class="text-xs font-medium text-slate-500 dark:text-slate-400 uppercase tracking-wider mb-2">{{ $t('home.summary.devices') }}</div>
          <div class="text-3xl font-bold text-slate-900 dark:text-white">{{ deviceCount }}</div>
        </div>
        <div
          class="rounded-md p-5 shadow-sm border flex flex-col justify-center transition-colors"
          :class="alertCount > 0
            ? 'bg-rose-50 dark:bg-rose-900/10 border-rose-200 dark:border-rose-800/50'
            : 'bg-white dark:bg-slate-900 border-slate-200 dark:border-slate-800'"
        >
          <div class="text-xs font-medium uppercase tracking-wider mb-2"
            :class="alertCount > 0 ? 'text-rose-600 dark:text-rose-400' : 'text-slate-500 dark:text-slate-400'"
          >{{ $t('home.summary.alerts') }}</div>
          <div class="text-3xl font-bold"
            :class="alertCount > 0 ? 'text-rose-600 dark:text-rose-400' : 'text-slate-900 dark:text-white'"
          >{{ alertCount }}</div>
        </div>
      </div>

      <!-- DNS stats today -->
      <div class="bg-white dark:bg-slate-900 border border-slate-200 dark:border-slate-800 shadow-sm rounded-md overflow-hidden">
        <div class="px-5 py-4 border-b border-slate-100 dark:border-slate-800/50 flex items-center justify-between bg-slate-50/50 dark:bg-slate-800/20">
          <h3 class="text-sm font-semibold text-slate-800 dark:text-slate-200">{{ $t('home.dns.title') }}</h3>
          <span class="text-xs font-medium text-slate-500 dark:text-slate-400">{{ dnsTotal.toLocaleString() }} {{ $t('home.dns.queries') }} · <span class="text-rose-500 dark:text-rose-400">{{ dnsBlocked.toLocaleString() }} {{ $t('home.dns.blocked') }}</span></span>
        </div>
        <div class="p-5">
          <div v-if="topDomains.length === 0" class="text-sm text-slate-500 dark:text-slate-400 italic">{{ $t('home.dns.empty') }}</div>
          <table v-else class="w-full text-sm">
            <tbody class="divide-y divide-slate-100 dark:divide-slate-800/50">
              <tr v-for="d in topDomains" :key="d.domain" class="group">
                <td class="py-2 text-slate-700 dark:text-slate-300">{{ d.domain }}</td>
                <td class="py-2 text-right text-slate-500 dark:text-slate-400 w-24 font-medium">{{ d.count.toLocaleString() }}</td>
                <td class="py-2 text-right w-24">
                  <span v-if="d.blocked_count > 0" class="inline-flex items-center px-2 py-0.5 rounded text-[10px] font-medium bg-rose-100 text-rose-700 dark:bg-rose-900/30 dark:text-rose-400 border border-rose-200 dark:border-rose-800/50">{{ d.blocked_count }} {{ $t('home.dns.blocked') }}</span>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>

      <!-- Unresolved alerts mini-list -->
      <div v-if="alerts.length > 0" class="bg-white dark:bg-slate-900 border border-slate-200 dark:border-slate-800 shadow-sm rounded-md overflow-hidden">
        <div class="px-5 py-4 border-b border-slate-100 dark:border-slate-800/50 flex items-center justify-between bg-slate-50/50 dark:bg-slate-800/20">
          <h3 class="text-sm font-semibold text-slate-800 dark:text-slate-200">{{ $t('home.alerts.title') }}</h3>
          <RouterLink to="/alerts" class="text-xs font-medium text-blue-600 dark:text-blue-400 hover:text-blue-700 dark:hover:text-blue-300">{{ $t('home.alerts.view_all') }}</RouterLink>
        </div>
        <div class="p-0">
          <table class="w-full text-sm">
            <tbody class="divide-y divide-slate-100 dark:divide-slate-800/50">
              <tr v-for="a in alerts.slice(0, 5)" :key="a.id" class="hover:bg-slate-50 dark:hover:bg-slate-800/30 transition-colors">
                <td class="py-3 px-5">
                  <RouterLink :to="`/students/${deviceMap.get(a.device_id)?.student_id}`" class="font-medium text-slate-900 dark:text-slate-100 hover:text-blue-600 dark:hover:text-blue-400 transition-colors">
                    {{ studentNameForDevice(a.device_id) }}
                  </RouterLink>
                </td>
                <td class="py-3 px-5 text-slate-500 dark:text-slate-400">{{ deviceMap.get(a.device_id)?.name ?? $t('home.script.unknown_device') }}</td>
            <td class="py-3 px-5"><span :class="typeBadge(a.type)">{{ alertTypeLabel(a.type) }}</span></td>
                <td class="py-3 px-5 text-xs text-slate-400 dark:text-slate-500 text-right">{{ fmtDate(a.triggered_at) }}</td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>

      <!-- Live DNS -->
      <div class="bg-white dark:bg-slate-900 border border-slate-200 dark:border-slate-800 shadow-sm rounded-md overflow-hidden flex flex-col">
        <div class="px-5 py-4 border-b border-slate-100 dark:border-slate-800/50 flex flex-wrap gap-4 items-center justify-between bg-slate-50/50 dark:bg-slate-800/20">
          <div class="flex items-center gap-3">
            <h3 class="text-sm font-semibold text-slate-800 dark:text-slate-200">{{ $t('home.live.title') }}</h3>
            <span v-if="!dnsPaused" class="inline-flex items-center gap-1.5 text-[10px] uppercase tracking-wider font-semibold text-emerald-600 dark:text-emerald-400 bg-emerald-100 dark:bg-emerald-900/30 px-2 py-0.5 rounded-full border border-emerald-200 dark:border-emerald-800/50"><span class="w-1.5 h-1.5 rounded-full bg-emerald-500 animate-pulse"></span> {{ $t('home.live.streaming') }}</span>
            <span v-else class="inline-flex items-center gap-1.5 text-[10px] uppercase tracking-wider font-semibold text-amber-600 dark:text-amber-400 bg-amber-100 dark:bg-amber-900/30 px-2 py-0.5 rounded-full border border-amber-200 dark:border-amber-800/50"><span class="w-1.5 h-1.5 rounded-full bg-amber-500"></span> {{ $t('home.live.paused') }}</span>
          </div>
          
          <div class="flex items-center gap-3">
            <div class="flex bg-slate-100 dark:bg-slate-800 p-0.5 rounded-md border border-slate-200 dark:border-slate-700">
              <button
                v-for="f in dnsFilters"
                :key="f.value"
                @click="dnsFilter = f.value"
                class="px-3 py-1 text-[11px] font-medium rounded-sm transition-all"
                :class="dnsFilter === f.value
                  ? 'bg-white dark:bg-slate-600 text-slate-900 dark:text-white shadow-sm'
                  : 'text-slate-500 dark:text-slate-400 hover:text-slate-700 dark:hover:text-slate-200'"
              >{{ f.label }}</button>
            </div>

            <div class="h-4 w-px bg-slate-300 dark:bg-slate-700"></div>

            <button @click="toggleDnsPause" class="text-xs font-medium text-slate-500 hover:text-slate-800 dark:text-slate-400 dark:hover:text-slate-200 transition-colors">
              {{ dnsPaused ? $t('home.live.btn_resume') : $t('home.live.btn_pause') }}
            </button>
            <button @click="clearDnsLogs" class="text-xs font-medium text-slate-500 hover:text-slate-800 dark:text-slate-400 dark:hover:text-slate-200 transition-colors">
              {{ $t('home.live.btn_clear') }}
            </button>
          </div>
        </div>

        <div class="overflow-x-auto">
          <table class="w-full text-sm text-left">
            <thead class="bg-slate-50 dark:bg-slate-800/50 text-slate-500 dark:text-slate-400 text-xs uppercase tracking-wider font-semibold border-b border-slate-200 dark:border-slate-700/50">
              <tr>
                <th class="px-5 py-3 w-24">{{ $t('home.live.time') }}</th>
                <th class="px-5 py-3">{{ $t('home.live.domain') }}</th>
                <th class="px-5 py-3">{{ $t('home.live.student') }}</th>
                <th class="px-5 py-3 text-right">{{ $t('home.live.status') }}</th>
              </tr>
            </thead>
            <tbody class="divide-y divide-slate-100 dark:divide-slate-800/50">
              <tr v-for="l in filteredPage" :key="l.id" class="even:bg-slate-50/50 dark:even:bg-slate-800/20 hover:bg-slate-50 dark:hover:bg-slate-800/40 transition-colors">
                <td class="px-5 py-2.5 text-slate-400 dark:text-slate-500 text-xs whitespace-nowrap">{{ fmtTime(l.queried_at) }}</td>
                <td class="px-5 py-2.5 text-slate-700 dark:text-slate-300 break-all">{{ l.domain }}</td>
                <td class="px-5 py-2.5 text-slate-600 dark:text-slate-400 whitespace-nowrap font-medium">{{ studentNameForDevice(l.device_id) }}</td>
                <td class="px-5 py-2.5 text-right whitespace-nowrap">
                  <div v-if="l.blocked" class="flex justify-end items-center gap-1">
                    <span
                      v-if="l.block_categories?.length"
                      class="badge-yellow"
                      :title="l.block_categories.map(category => $t(`blocks.categories.names.${category}`)).join(', ')"
                    >{{ $t(`blocks.categories.names.${l.block_categories[0]}`) }}</span>
                    <span class="badge-red">{{ $t('home.live.blocked') }}</span>
                  </div>
                  <span v-else class="badge-green">{{ $t('home.live.allowed') }}</span>
                </td>
              </tr>
              <tr v-if="filteredDnsLogs.length === 0">
                <td colspan="4" class="px-5 py-12 text-center text-slate-400 dark:text-slate-500 italic">{{ liveDnsLogs.length === 0 ? $t('home.live.waiting') : $t('home.live.no_matches') }}</td>
              </tr>
            </tbody>
          </table>
        </div>
        
        <!-- Live DNS pagination -->
        <div v-if="filteredDnsLogs.length > DNS_PAGE" class="px-5 py-3 border-t border-slate-100 dark:border-slate-800/50 bg-slate-50/50 dark:bg-slate-800/20 flex items-center justify-between text-xs text-slate-500 dark:text-slate-400">
          <span class="font-medium">{{ $t('home.live.showing', { start: dnsPage * DNS_PAGE + 1, end: Math.min((dnsPage + 1) * DNS_PAGE, filteredDnsLogs.length), total: filteredDnsLogs.length }) }}</span>
          <div class="flex gap-2">
            <button @click="dnsPage--" :disabled="dnsPage === 0" class="btn-secondary px-3 py-1 text-xs">{{ $t('btn.prev') }}</button>
            <button @click="dnsPage++" :disabled="(dnsPage + 1) * DNS_PAGE >= filteredDnsLogs.length" class="btn-secondary px-3 py-1 text-xs">{{ $t('btn.next') }}</button>
          </div>
        </div>
      </div>
    </template>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, onMounted, onUnmounted } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../api'
import { useWsStore } from '../stores/ws'
import { useAuthStore } from '../stores/auth'
import { useToast } from '../composables/useToast'
import { useConfirm } from '../composables/useConfirm'

interface Alert {
  id: string
  device_id: string
  type: string
  score: number
  triggered_at: string
  acknowledged: boolean
}

interface Device {
  id: string
  student_id: string
  name: string | null
  udid: string
}

interface Student {
  id: string
  name: string | null
  surname: string | null
}

interface DomainStat {
  domain: string
  count: number
  blocked_count: number
}

interface DnsLogEntry {
  id: number
  device_id: string
  domain: string
  queried_at: string
  blocked: boolean
  block_reason?: 'manual' | 'category'
  block_categories?: string[]
}

const DNS_PAGE = 15
const toast = useToast()
const confirm = useConfirm()
const wsStore = useWsStore()
const authStore = useAuthStore()
const { t } = useI18n()
const isDev = computed(() => authStore.effectiveRole === 'dev')

let dnsRaf: number | null = null
let lastFlush = performance.now()
const dnsBuffer: DnsLogEntry[] = []

function flushDns() {
  if (dnsBuffer.length === 0) {
    dnsRaf = null
    return
  }
  if (dnsPaused.value) {
    pendingLogs.value.unshift(...dnsBuffer)
    if (pendingLogs.value.length > 50) pendingLogs.value = pendingLogs.value.slice(0, 50)
  } else {
    liveDnsLogs.value.unshift(...dnsBuffer)
    if (liveDnsLogs.value.length > 500) liveDnsLogs.value = liveDnsLogs.value.slice(0, 500)
  }
  wsStore.pendingCount = Math.max(0, wsStore.pendingCount - dnsBuffer.length)
  dnsBuffer.length = 0
  dnsRaf = null
}

// Subscribe to live DNS log events from the shared WebSocket store.
function handleWsMessage(data: unknown) {
  const log = data as DnsLogEntry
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

function handleWsAlert(data: unknown) {
  const alert = data as Alert
  if (!alerts.value.find(item => item.id === alert.id)) {
    alerts.value.unshift(alert)
    alertCount.value = alerts.value.length
  }
}

function handleWsAlertResolved(data: unknown) {
  const resolved = data as { id: string }
  alerts.value = alerts.value.filter(alert => alert.id !== resolved.id)
  alertCount.value = alerts.value.length
}

wsStore.on('dns_log', handleWsMessage)
wsStore.on('alert', handleWsAlert)
wsStore.on('alert_resolved', handleWsAlertResolved)
onUnmounted(() => {
  wsStore.off('dns_log', handleWsMessage)
  wsStore.off('alert', handleWsAlert)
  wsStore.off('alert_resolved', handleWsAlertResolved)
  if (dnsRaf !== null) {
    cancelAnimationFrame(dnsRaf)
    dnsRaf = null
  }
})

const loading = ref(true)
const studentCount = ref(0)
const deviceCount = ref(0)
const alertCount = ref(0)
const alerts = ref<Alert[]>([])
const deviceMap = ref<Map<string, Device>>(new Map())
const studentMap = ref<Map<string, Student>>(new Map())
const dnsTotal = ref(0)
const dnsBlocked = ref(0)
const topDomains = ref<DomainStat[]>([])
const liveDnsLogs = ref<DnsLogEntry[]>([])
const dnsPaused = ref(false)
const pendingLogs = ref<DnsLogEntry[]>([])
const dnsFilter = ref<'all' | 'allowed' | 'denied'>('all')
const dnsPage = ref(0)
const dnsFilters = [
  { value: 'all' as const, label: 'All' },
  { value: 'allowed' as const, label: 'Allowed' },
  { value: 'denied' as const, label: 'Denied' },
]

const filteredDnsLogs = computed(() => {
  if (dnsFilter.value === 'all') return liveDnsLogs.value
  if (dnsFilter.value === 'allowed') return liveDnsLogs.value.filter(l => !l.blocked)
  return liveDnsLogs.value.filter(l => l.blocked)
})

const filteredPage = computed(() => {
  const start = dnsPage.value * DNS_PAGE
  return filteredDnsLogs.value.slice(start, start + DNS_PAGE)
})

const maintenanceOn = ref(false)
const maintenanceLoading = ref(false)

onMounted(async () => {
  const todayStart = new Date()
  todayStart.setHours(0, 0, 0, 0)

  try {
    const [sRes, dRes, aRes, statsRes, mRes, logsRes] = await Promise.all([
      api.get('/teacher/students'),
      api.get('/teacher/devices'),
      api.get('/teacher/alerts'),
      api.get('/teacher/dns-stats', { params: { since: todayStart.toISOString(), top_n: 10 } }),
      isDev.value
        ? api.get('/teacher/maintenance')
        : Promise.resolve({ data: { data: { enabled: false } } }),
      api.get('/teacher/dns-logs', { params: { limit: 10 } }),
    ])

    const students = sRes.data.data as Student[]
    const devices = dRes.data.data as Device[]

    studentCount.value = students.length
    deviceCount.value = devices.length

    const dm = new Map<string, Device>()
    for (const d of devices) dm.set(d.id, d)
    deviceMap.value = dm

    const sm = new Map<string, Student>()
    for (const s of students) sm.set(s.id, s)
    studentMap.value = sm

    alerts.value = aRes.data.data as Alert[]
    alertCount.value = alerts.value.length

    const stats = statsRes.data.data
    dnsTotal.value = stats.total
    dnsBlocked.value = stats.blocked
    topDomains.value = stats.top_domains

    const maintData = mRes.data.data as any
    maintenanceOn.value = maintData.enabled !== undefined ? maintData.enabled : Boolean(maintData)

    liveDnsLogs.value = (logsRes.data.data.items || []) as DnsLogEntry[]
  } catch (e: any) {
    toast.add(e.response?.data?.detail ?? t('home.script.err_load'))
  } finally {
    loading.value = false
  }
})

async function toggleMaintenance() {
  if (!isDev.value) return
  const action = maintenanceOn.value ? t('home.script.action_disable') : t('home.script.action_enable')
  const state = maintenanceOn.value ? t('home.script.state_resumes') : t('home.script.state_pauses')
  if (!(await confirm.show(t('home.script.confirm_maint', { action, state })))) return
  maintenanceLoading.value = true
  try {
    const res = await api.post('/teacher/maintenance', { enabled: !maintenanceOn.value })
    const maintData = res.data.data as any
    maintenanceOn.value = maintData.enabled !== undefined ? maintData.enabled : Boolean(maintData)
  } catch (e: any) {
    toast.add(e.response?.data?.detail ?? t('home.script.err_toggle_maint'))
  } finally {
    maintenanceLoading.value = false
  }
}

async function clearDnsLogs() {
  if (liveDnsLogs.value.length === 0) return
  if (!(await confirm.show(t('home.script.confirm_clear')))) return
  liveDnsLogs.value = []
  pendingLogs.value = []
  dnsPage.value = 0
}

function studentNameForDevice(deviceId: string): string {
  const s = studentMap.value.get(deviceMap.value.get(deviceId)?.student_id ?? '')
  if (!s) return t('home.script.none')
  if (s.name && s.surname) return `${s.name} ${s.surname}`
  return s.name ?? s.surname ?? t('home.script.none')
}

function fmtDate(iso: string): string {
  return new Date(iso).toLocaleString()
}

function fmtTime(iso: string): string {
  return new Date(iso).toLocaleTimeString()
}

function typeBadge(type: string): string {
  const map: Record<string, string> = {
    vpn_suspected: 'badge-red',
    silent: 'badge-yellow',
    removed: 'badge-gray',
    protection_degraded: 'badge-red',
  }
  return map[type] ?? 'badge-gray'
}

function alertTypeLabel(type: string): string {
  return t(`alerts.types.${type}`, type.replaceAll('_', ' '))
}

function toggleDnsPause() {
  dnsPaused.value = !dnsPaused.value
  if (!dnsPaused.value) {
    for (const log of pendingLogs.value.reverse()) {
      liveDnsLogs.value.unshift(log)
      if (liveDnsLogs.value.length > 500) liveDnsLogs.value.pop()
    }
    pendingLogs.value = []
  }
}
</script>

<style scoped>
</style>
