<template>
  <div class="space-y-6">
    <div class="flex items-center justify-between">
      <h2 class="text-lg font-semibold text-gray-900 dark:text-gray-100">Overview</h2>

      <div class="flex items-center space-x-2">
        <span class="text-sm font-medium text-gray-600 dark:text-gray-400">Maintenance Mode</span>
        <button
          @click="toggleMaintenance"
          :disabled="maintenanceLoading"
          class="relative inline-flex h-6 w-11 shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-hidden focus:ring-2 focus:ring-blue-600 focus:ring-offset-2 disabled:opacity-50"
          :class="maintenanceOn ? 'bg-orange-500' : 'bg-gray-200 dark:bg-gray-700'"
        >
          <span
            aria-hidden="true"
            class="pointer-events-none inline-block h-5 w-5 transform rounded-full bg-white shadow-sm ring-0 transition duration-200 ease-in-out"
            :class="maintenanceOn ? 'translate-x-5' : 'translate-x-0'"
          ></span>
        </button>
      </div>
    </div>

    <div v-if="maintenanceOn" class="bg-orange-50 dark:bg-orange-900/20 border border-orange-200 dark:border-orange-800 rounded p-3 text-sm text-orange-800 dark:text-orange-300">
      <span class="font-bold">Maintenance Mode is Active.</span> Monitoring alerts are currently paused.
    </div>

    <!-- Skeleton loading -->
    <template v-if="loading">
      <div class="grid grid-cols-3 gap-4">
        <div v-for="i in 3" :key="i" class="bg-white dark:bg-gray-800 border border-gray-200 dark:border-gray-700 rounded p-4 space-y-2">
          <div class="skeleton h-3 w-16"></div>
          <div class="skeleton h-6 w-10"></div>
        </div>
      </div>
      <div class="bg-white dark:bg-gray-800 border border-gray-200 dark:border-gray-700 rounded p-4 space-y-3">
        <div class="skeleton h-4 w-24"></div>
        <div class="skeleton h-8 w-full"></div>
      </div>
    </template>

    <template v-else>
      <!-- Summary cards -->
      <div class="grid grid-cols-3 gap-4">
        <div class="bg-white dark:bg-gray-800 border border-gray-200 dark:border-gray-700 rounded p-4">
          <div class="text-xs text-gray-500 dark:text-gray-400 uppercase tracking-wide mb-1">Students</div>
          <div class="text-2xl font-semibold text-gray-900 dark:text-gray-100">{{ studentCount }}</div>
        </div>
        <div class="bg-white dark:bg-gray-800 border border-gray-200 dark:border-gray-700 rounded p-4">
          <div class="text-xs text-gray-500 dark:text-gray-400 uppercase tracking-wide mb-1">Devices</div>
          <div class="text-2xl font-semibold text-gray-900 dark:text-gray-100">{{ deviceCount }}</div>
        </div>
        <div
          class="border rounded p-4"
          :class="alertCount > 0
            ? 'bg-red-50 dark:bg-red-900/20 border-red-200 dark:border-red-800'
            : 'bg-white dark:bg-gray-800 border-gray-200 dark:border-gray-700'"
        >
          <div class="text-xs uppercase tracking-wide mb-1"
            :class="alertCount > 0 ? 'text-red-500 dark:text-red-400' : 'text-gray-500 dark:text-gray-400'"
          >Unresolved Alerts</div>
          <div class="text-2xl font-semibold"
            :class="alertCount > 0 ? 'text-red-600 dark:text-red-400' : 'text-gray-900 dark:text-gray-100'"
          >{{ alertCount }}</div>
        </div>
      </div>

      <!-- DNS stats today -->
      <div class="bg-white dark:bg-gray-800 border border-gray-200 dark:border-gray-700 rounded p-4 space-y-3">
        <div class="flex items-center justify-between">
          <span class="text-sm font-medium text-gray-700 dark:text-gray-300">DNS · today</span>
          <span class="text-xs text-gray-400 dark:text-gray-500">{{ dnsTotal.toLocaleString() }} queries · {{ dnsBlocked.toLocaleString() }} blocked</span>
        </div>
        <div v-if="topDomains.length === 0" class="text-sm text-gray-400 dark:text-gray-500">No queries today.</div>
        <table v-else class="w-full text-sm">
          <tbody class="divide-y divide-gray-100 dark:divide-gray-700">
            <tr v-for="d in topDomains" :key="d.domain">
              <td class="py-1 font-mono text-gray-800 dark:text-gray-200">{{ d.domain }}</td>
              <td class="py-1 text-right text-gray-500 dark:text-gray-400 w-20">{{ d.count.toLocaleString() }}</td>
              <td class="py-1 text-right w-20">
                <span v-if="d.blocked_count > 0" class="text-xs text-red-500 dark:text-red-400">{{ d.blocked_count }} blocked</span>
              </td>
            </tr>
          </tbody>
        </table>
      </div>

      <!-- Unresolved alerts mini-list -->
      <div v-if="alerts.length > 0" class="bg-white dark:bg-gray-800 border border-gray-200 dark:border-gray-700 rounded p-4 space-y-3">
        <div class="flex items-center justify-between">
          <span class="text-sm font-medium text-gray-700 dark:text-gray-300">Unresolved alerts</span>
          <RouterLink to="/alerts" class="text-xs text-blue-600 dark:text-blue-400 hover:underline">View all</RouterLink>
        </div>
        <table class="w-full text-sm">
          <tbody class="divide-y divide-gray-100 dark:divide-gray-700">
            <tr v-for="a in alerts.slice(0, 5)" :key="a.id">
              <td class="py-1">
                <RouterLink :to="`/students/${deviceMap.get(a.deviceId)?.student_id}`" class="text-blue-600 dark:text-blue-400 hover:underline">
                  {{ studentNameForDevice(a.deviceId) }}
                </RouterLink>
              </td>
              <td class="py-1 text-gray-500 dark:text-gray-400">{{ deviceMap.get(a.deviceId)?.name ?? deviceMap.get(a.deviceId)?.udid ?? 'None' }}</td>
              <td class="py-1"><span :class="typeBadge(a.type)">{{ a.type }}</span></td>
              <td class="py-1 text-xs text-gray-400 dark:text-gray-500 text-right">{{ fmtDate(a.triggered_at) }}</td>
            </tr>
          </tbody>
        </table>
      </div>

      <!-- Live DNS -->
      <div class="bg-white dark:bg-gray-800 border border-gray-200 dark:border-gray-700 rounded p-4 space-y-3">
        <div class="flex items-center justify-between">
          <span class="text-sm font-medium text-gray-700 dark:text-gray-300">Live DNS</span>
          <div class="flex items-center gap-2">
            <span v-if="!dnsPaused" class="text-[10px] text-gray-400 px-2 py-0.5 border border-gray-200 dark:border-gray-700 rounded-full animate-pulse">Streaming</span>
            <span v-else class="text-[10px] text-orange-500 dark:text-orange-400 px-2 py-0.5 border border-orange-200 dark:border-orange-700 rounded-full">Paused</span>
            <button @click="toggleDnsPause" class="text-xs text-gray-400 hover:text-gray-600 dark:hover:text-gray-300 underline">
              {{ dnsPaused ? 'Resume' : 'Pause' }}
            </button>
            <button @click="clearDnsLogs" class="text-xs text-gray-400 hover:text-gray-600 dark:hover:text-gray-300 underline">
              Clear
            </button>
          </div>
        </div>

        <!-- Filter pills -->
        <div class="flex gap-1">
          <button
            v-for="f in dnsFilters"
            :key="f.value"
            @click="dnsFilter = f.value"
            class="px-2 py-0.5 text-[11px] rounded-full border transition-colors"
            :class="dnsFilter === f.value
              ? 'bg-gray-900 dark:bg-gray-100 text-white dark:text-gray-900 border-gray-900 dark:border-gray-100'
              : 'border-gray-200 dark:border-gray-700 text-gray-500 dark:text-gray-400 hover:border-gray-400'"
          >{{ f.label }}</button>
        </div>

        <div class="overflow-hidden">
          <table class="w-full text-xs text-left">
            <thead class="bg-gray-50 dark:bg-gray-700 text-gray-500 dark:text-gray-400 uppercase tracking-tight">
              <tr>
                <th class="px-3 py-2 font-medium">Time</th>
                <th class="px-3 py-2 font-medium">Domain</th>
                <th class="px-3 py-2 font-medium">Student</th>
                <th class="px-3 py-2 font-medium text-right">Status</th>
              </tr>
            </thead>
            <tbody class="divide-y divide-gray-100 dark:divide-gray-700">
              <tr v-for="l in filteredPage" :key="l.id">
                <td class="px-3 py-2 text-gray-400 whitespace-nowrap">{{ fmtTime(l.queried_at) }}</td>
                <td class="px-3 py-2 font-mono text-gray-700 dark:text-gray-300 break-all">{{ l.domain }}</td>
                <td class="px-3 py-2 text-gray-500 dark:text-gray-400 whitespace-nowrap">{{ studentNameForDevice(l.device_id) }}</td>
                <td class="px-3 py-2 text-right whitespace-nowrap">
                  <span v-if="l.blocked" class="badge-red">Denied</span>
                  <span v-else class="badge-green">Allowed</span>
                </td>
              </tr>
              <tr v-if="filteredDnsLogs.length === 0">
                <td colspan="4" class="px-3 py-8 text-center text-gray-400">{{ liveDnsLogs.length === 0 ? 'Waiting for DNS queries…' : 'No matches for this filter.' }}</td>
              </tr>
            </tbody>
          </table>
        </div>
        <!-- Live DNS pagination -->
        <div v-if="filteredDnsLogs.length > DNS_PAGE" class="flex items-center justify-between text-xs text-gray-400">
          <span>{{ dnsPage * DNS_PAGE + 1 }}–{{ Math.min((dnsPage + 1) * DNS_PAGE, filteredDnsLogs.length) }} of {{ filteredDnsLogs.length }}</span>
          <div class="flex gap-1">
            <button @click="dnsPage--" :disabled="dnsPage === 0" class="px-2 py-0.5 border border-gray-200 dark:border-gray-700 rounded hover:border-gray-400 disabled:opacity-30">Prev</button>
            <button @click="dnsPage++" :disabled="(dnsPage + 1) * DNS_PAGE >= filteredDnsLogs.length" class="px-2 py-0.5 border border-gray-200 dark:border-gray-700 rounded hover:border-gray-400 disabled:opacity-30">Next</button>
          </div>
        </div>
      </div>
    </template>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, onMounted, onUnmounted } from 'vue'
import api from '../api'
import { useWsStore } from '../stores/ws'
import { useToast } from '../composables/useToast'
import { useConfirm } from '../composables/useConfirm'

interface Alert {
  id: string
  deviceId: string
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
}

const DNS_PAGE = 15
const toast = useToast()
const confirm = useConfirm()
const wsStore = useWsStore()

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
  dnsBuffer.length = 0
  dnsRaf = null
  wsStore.pendingCount = 0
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

wsStore.on('dns_log', handleWsMessage)
onUnmounted(() => wsStore.off('dns_log', handleWsMessage))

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
      api.get('/teacher/maintenance'),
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

    maintenanceOn.value = mRes.data.data as boolean

    liveDnsLogs.value = (logsRes.data.data.items || []) as DnsLogEntry[]
  } catch (e: any) {
    toast.add(e.response?.data?.detail ?? 'Failed to load dashboard data.')
  } finally {
    loading.value = false
  }
})

async function toggleMaintenance() {
  const action = maintenanceOn.value ? 'Disable' : 'Enable'
  if (!(await confirm.show(`${action} maintenance mode? This ${maintenanceOn.value ? 'resumes' : 'pauses'} all monitoring alerts.`))) return
  maintenanceLoading.value = true
  try {
    const res = await api.post('/teacher/maintenance', null, { params: { is_on: !maintenanceOn.value } })
    maintenanceOn.value = res.data.data as boolean
  } catch (e: any) {
    toast.add(e.response?.data?.detail ?? 'Failed to toggle maintenance mode.')
  } finally {
    maintenanceLoading.value = false
  }
}

async function clearDnsLogs() {
  if (liveDnsLogs.value.length === 0) return
  if (!(await confirm.show('Clear all live DNS logs?'))) return
  liveDnsLogs.value = []
  pendingLogs.value = []
  dnsPage.value = 0
}

function studentNameForDevice(deviceId: string): string {
  const s = studentMap.value.get(deviceMap.value.get(deviceId)?.student_id ?? '')
  if (!s) return 'None'
  if (s.name && s.surname) return `${s.name} ${s.surname}`
  return s.name ?? s.surname ?? 'None'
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
  }
  return map[type] ?? 'badge-gray'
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
