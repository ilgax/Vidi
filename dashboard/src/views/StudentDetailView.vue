<template>
  <div class="space-y-6">
    <!-- Breadcrumbs -->
    <div class="flex items-center gap-2">
      <RouterLink to="/students" class="text-sm text-gray-500 dark:text-gray-400 hover:text-gray-700 dark:hover:text-gray-200">← Students</RouterLink>
      <span class="text-gray-300 dark:text-gray-600">/</span>
      <span class="text-sm text-gray-900 dark:text-gray-100">{{ studentName }}</span>
    </div>

    <!-- Skeleton loading -->
    <template v-if="loading">
      <div class="grid grid-cols-1 md:grid-cols-2 gap-6">
        <div class="space-y-3">
          <div class="skeleton h-4 w-20"></div>
          <div v-for="i in 2" :key="i" class="bg-white dark:bg-gray-800 border border-gray-200 dark:border-gray-700 rounded-lg p-4 space-y-3">
            <div class="skeleton h-4 w-32"></div>
            <div class="grid grid-cols-2 gap-2">
              <div class="skeleton h-3 w-full"></div>
              <div class="skeleton h-3 w-full"></div>
            </div>
          </div>
        </div>
        <div class="space-y-3">
          <div class="skeleton h-4 w-36"></div>
          <div class="skeleton h-16 w-full rounded-lg"></div>
        </div>
      </div>
    </template>

    <template v-else-if="student">
      <div class="grid grid-cols-1 md:grid-cols-2 gap-6">
        <!-- Devices -->
        <section class="space-y-3">
          <h2 class="text-sm font-semibold text-gray-700 dark:text-gray-300 uppercase tracking-wide">Devices</h2>
          <div v-if="devices.length === 0" class="text-sm text-gray-500 dark:text-gray-400">No devices enrolled.</div>
          <div v-else class="space-y-3">
            <div
              v-for="d in devices"
              :key="d.id"
              class="bg-white dark:bg-gray-800 border border-gray-200 dark:border-gray-700 rounded-lg p-4 space-y-3"
            >
              <div class="flex items-center justify-between">
                <RouterLink
                  :to="`/devices/${d.id}`"
                  class="font-medium text-blue-600 dark:text-blue-400 hover:underline"
                >
                  {{ d.name ?? d.udid }}
                </RouterLink>
                <span :class="statusBadge(d.status)">{{ d.status }}</span>
              </div>
              <div class="grid grid-cols-2 gap-2 text-xs">
                <div class="text-gray-500 dark:text-gray-400">Platform: <span class="text-gray-900 dark:text-gray-100 capitalize">{{ d.platform }}</span></div>
                <div class="text-gray-500 dark:text-gray-400">Last check-in: <span class="text-gray-900 dark:text-gray-100">{{ d.last_checkin ? fmtDate(d.last_checkin) : 'Never' }}</span></div>
                <div class="text-gray-500 dark:text-gray-400">ASN: <span class="text-gray-900 dark:text-gray-100">{{ d.last_asn ?? 'N/A' }}</span></div>
                <div class="text-gray-500 dark:text-gray-400">IP Type: <span class="text-gray-900 dark:text-gray-100">{{ d.last_ip_type ?? 'N/A' }}</span></div>
              </div>
              <div class="flex items-center gap-3">
                <span v-if="d.blocked_count > 0" class="badge-red">{{ d.blocked_count }} blocked</span>
                <button
                  @click="unenroll(d.id)"
                  class="text-xs text-red-500 hover:text-red-700 dark:hover:text-red-400 ml-auto"
                >
                  Unenroll
                </button>
              </div>
            </div>
          </div>
        </section>

        <!-- Schedules -->
        <section class="space-y-3">
          <div class="flex items-center justify-between">
            <h2 class="text-sm font-semibold text-gray-700 dark:text-gray-300 uppercase tracking-wide">Monitoring Schedules</h2>
            <button @click="showAddSchedule = true" class="text-xs text-blue-600 dark:text-blue-400 hover:underline">+ Add</button>
          </div>
          <div v-if="schedules.length === 0" class="text-sm text-gray-500 dark:text-gray-400">No schedules set. Monitoring is always active.</div>
          <div v-else class="space-y-2">
            <div
              v-for="s in schedules"
              :key="s.id"
              class="bg-white dark:bg-gray-800 border border-gray-200 dark:border-gray-700 rounded-lg p-3 flex items-center justify-between"
            >
              <div class="text-sm">
                <div class="font-medium text-gray-900 dark:text-gray-100">
                  {{ s.start_time.slice(0, 5) }} – {{ s.end_time.slice(0, 5) }}
                </div>
                <div class="text-xs text-gray-500 dark:text-gray-400">{{ fmtDays(s.days_of_week) }}</div>
              </div>
              <button @click="deleteSchedule(s.id)" class="text-xs text-red-400 hover:text-red-600">✕</button>
            </div>
          </div>
        </section>
      </div>

      <!-- Stats & Logs -->
      <section class="space-y-4">
        <h2 class="text-sm font-semibold text-gray-700 dark:text-gray-300 uppercase tracking-wide">Usage (last 24h)</h2>

        <div v-if="!stats || Object.keys(stats).length === 0" class="text-sm text-gray-500 dark:text-gray-400">No data.</div>

        <div v-else class="grid grid-cols-1 md:grid-cols-2 lg:grid-cols-3 gap-4">
          <div v-for="(s, deviceId) in stats" :key="deviceId" class="bg-white dark:bg-gray-800 border border-gray-200 dark:border-gray-700 rounded-lg p-4 space-y-3">
            <div class="text-sm font-medium text-gray-700 dark:text-gray-300 truncate">
              {{ devices.find(d => d.id === deviceId)?.name ?? devices.find(d => d.id === deviceId)?.udid ?? 'Device' }}
            </div>
            <div class="grid grid-cols-2 gap-2">
              <div class="bg-gray-50 dark:bg-gray-900/40 rounded p-2 text-center">
                <div class="text-[10px] text-gray-400 uppercase">Queries</div>
                <div class="text-lg font-semibold text-gray-900 dark:text-gray-100">{{ s.total }}</div>
              </div>
              <div class="bg-red-50 dark:bg-red-900/10 rounded p-2 text-center">
                <div class="text-[10px] text-red-400 uppercase">Blocked</div>
                <div class="text-lg font-semibold text-red-600 dark:text-red-400">{{ s.blocked }}</div>
              </div>
            </div>
            <div class="text-xs text-gray-400 text-center">{{ blockRate(s) }}% block rate</div>
          </div>
        </div>

        <!-- DNS Logs -->
        <div class="space-y-2">
          <div class="flex items-center justify-between">
            <h3 class="text-xs font-semibold text-gray-400 dark:text-gray-500 uppercase tracking-wide">Live DNS Logs</h3>
            <span class="text-[10px] text-gray-400 px-2 py-0.5 border border-gray-200 dark:border-gray-700 rounded-full animate-pulse">Streaming</span>
          </div>
          <div class="bg-white dark:bg-gray-800 border border-gray-200 dark:border-gray-700 rounded-lg overflow-hidden">
            <table class="w-full text-xs text-left">
              <thead class="bg-gray-50 dark:bg-gray-700 text-gray-500 dark:text-gray-400 uppercase tracking-tight">
                <tr>
                  <th class="px-4 py-2 font-medium">Time</th>
                  <th class="px-4 py-2 font-medium">Domain</th>
                  <th class="px-4 py-2 font-medium">Device</th>
                  <th class="px-4 py-2 font-medium"></th>
                </tr>
              </thead>
              <tbody class="divide-y divide-gray-100 dark:divide-gray-700">
                <tr v-for="l in dnsLogs" :key="l.id">
                  <td class="px-4 py-2 text-gray-400 whitespace-nowrap">{{ fmtDate(l.queried_at).split(', ')[1] }}</td>
                  <td class="px-4 py-2 font-mono text-gray-700 dark:text-gray-300 break-all">{{ l.domain }}</td>
                  <td class="px-4 py-2 text-gray-500 dark:text-gray-400 whitespace-nowrap">{{ devices.find(d => d.id === l.deviceId)?.name ?? 'Device' }}</td>
                  <td class="px-4 py-2 text-right">
                    <span v-if="l.blocked" class="badge-red">Blocked</span>
                  </td>
                </tr>
                <tr v-if="dnsLogs.length === 0">
                  <td colspan="4" class="px-4 py-8 text-center text-gray-400">No logs yet.</td>
                </tr>
              </tbody>
            </table>
          </div>
        </div>
      </section>

      <!-- Active Alerts -->
      <section v-if="alerts.length > 0" class="space-y-3">
        <h2 class="text-sm font-semibold text-gray-700 dark:text-gray-300 uppercase tracking-wide">Unresolved Alerts</h2>
        <div class="space-y-2">
          <div
            v-for="a in alerts"
            :key="a.id"
            class="bg-red-50 dark:bg-red-900/20 border border-red-200 dark:border-red-800 rounded-lg p-4 flex items-center justify-between"
          >
            <div>
              <div class="text-sm font-semibold text-red-700 dark:text-red-400 capitalize">
                {{ a.type.replace('_', ' ') }}
              </div>
              <div class="text-xs text-red-500 dark:text-red-400/70">
                Score {{ a.score }} · Triggered {{ fmtDate(a.triggered_at) }}
              </div>
            </div>
            <button
              @click="acknowledgeAlert(a.id)"
              class="text-xs bg-red-100 dark:bg-red-900/40 text-red-700 dark:text-red-400 px-3 py-1 rounded-md hover:bg-red-200 dark:hover:bg-red-900/60"
            >
              Acknowledge
            </button>
          </div>
        </div>
      </section>

      <!-- Add schedule modal -->
      <div v-if="showAddSchedule" class="fixed inset-0 bg-black/40 flex items-center justify-center z-50">
        <div class="bg-white dark:bg-gray-800 rounded-lg border border-gray-200 dark:border-gray-700 p-6 w-full max-w-sm space-y-4">
          <h3 class="font-semibold text-gray-900 dark:text-gray-100">Add schedule</h3>
          <div class="grid grid-cols-2 gap-4">
            <div>
              <label class="block text-sm text-gray-600 dark:text-gray-400 mb-1">Start</label>
              <input v-model="newStart" type="time" class="input" />
            </div>
            <div>
              <label class="block text-sm text-gray-600 dark:text-gray-400 mb-1">End</label>
              <input v-model="newEnd" type="time" class="input" />
            </div>
          </div>
          <div>
            <label class="block text-sm text-gray-600 dark:text-gray-400 mb-2">Days</label>
            <div class="flex flex-wrap gap-2">
              <button
                v-for="[val, label] in DAY_LABELS"
                :key="val"
                @click="toggleDay(val)"
                class="w-9 h-9 text-xs rounded-full border transition-colors"
                :class="newDays.includes(val)
                  ? 'bg-gray-900 dark:bg-gray-100 text-white dark:text-gray-900 border-gray-900 dark:border-gray-100'
                  : 'border-gray-200 dark:border-gray-700 text-gray-500 dark:text-gray-400 hover:border-gray-400'"
              >
                {{ label }}
              </button>
            </div>
          </div>
          <p v-if="scheduleError" class="text-sm text-red-600 dark:text-red-400">{{ scheduleError }}</p>
          <div class="flex justify-end gap-2">
            <button @click="showAddSchedule = false; scheduleError = ''" class="btn-secondary">Cancel</button>
            <button @click="saveSchedule" :disabled="addingSchedule" class="btn-primary">
              {{ addingSchedule ? 'Saving…' : 'Save' }}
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
import api from '../api'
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
  platform: string
  status: string
  last_checkin: string | null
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
  deviceId: string
}

interface Alert {
  id: string
  deviceId: string
  type: string
  score: number
  triggered_at: string
}

const DAY_LABELS = [[1,'M'],[2,'T'],[3,'W'],[4,'T'],[5,'F'],[6,'S'],[7,'S']] as const
const DAY_NAME: Record<number, string> = {1:'Mon',2:'Tue',3:'Wed',4:'Thu',5:'Fri',6:'Sat',7:'Sun'}

const route = useRoute()
const id = route.params.id as string
const toast = useToast()
const confirm = useConfirm()

const loading = ref(true)
const student = ref<Student | null>(null)
const devices = ref<Device[]>([])
const schedules = ref<Schedule[]>([])
const stats = ref<Record<string, DNSStats>>({})
const dnsLogs = ref<DNSLog[]>([])
const alerts = ref<Alert[]>([])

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
  dnsBuffer.length = 0
  dnsRaf = null
  wsStore.pendingCount = 0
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
  if (devices.value.some(d => d.id === a.deviceId) && !alerts.value.find(x => x.id === a.id)) {
    alerts.value.unshift(a)
  }
}

wsStore.on('dns_log', handleWsDns)
wsStore.on('alert', handleWsAlert)
onUnmounted(() => {
  wsStore.off('dns_log', handleWsDns)
  wsStore.off('alert', handleWsAlert)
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
    stats.value = stRes.data.data || {}
    dnsLogs.value = lRes.data.data.items || []
    alerts.value = (aRes.data.data as Alert[]).filter(a => devices.value.some(d => d.id === a.deviceId))
  } catch (e: any) {
    toast.add(e.response?.data?.detail ?? 'Failed to load student data.')
  } finally {
    loading.value = false
  }
}

async function unenroll(deviceId: string) {
  if (!(await confirm.show('Unenroll this device?'))) return
  try {
    await api.delete(`/teacher/devices/${deviceId}`)
    devices.value = devices.value.filter(d => d.id !== deviceId)
  } catch (e: any) {
    toast.add(e.response?.data?.detail ?? 'Failed to unenroll device.')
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
    scheduleError.value = 'Select at least one day.'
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
    scheduleError.value = e.response?.data?.detail ?? 'Failed to save schedule.'
  } finally {
    addingSchedule.value = false
  }
}

async function deleteSchedule(scheduleId: string) {
  try {
    await api.delete(`/teacher/schedules/${scheduleId}`)
    schedules.value = schedules.value.filter(s => s.id !== scheduleId)
  } catch (e: any) {
    toast.add(e.response?.data?.detail ?? 'Failed to delete schedule.')
  }
}

function fmtDays(days: number[]): string {
  const order = DAY_LABELS.map(([v]) => v)
  return [...days]
    .sort((a, b) => order.indexOf(a as 1 | 2 | 3 | 4 | 5 | 6 | 7) - order.indexOf(b as 1 | 2 | 3 | 4 | 5 | 6 | 7))
    .map(d => DAY_NAME[d as 1 | 2 | 3 | 4 | 5 | 6 | 7])
    .join(', ')
}

function blockRate(stats: DNSStats): string {
  if (stats.total === 0) return '0'
  return ((stats.blocked / stats.total) * 100).toFixed(1)
}

async function acknowledgeAlert(alertId: string) {
  try {
    await api.put(`/teacher/alerts/${alertId}`, { acknowledged: true })
    alerts.value = alerts.value.filter(a => a.id !== alertId)
  } catch (e: any) {
    toast.add(e.response?.data?.detail ?? 'Failed to acknowledge alert.')
  }
}

function fmtDate(iso: string): string {
  return new Date(iso).toLocaleString()
}

function statusBadge(status: string): string {
  const map: Record<string, string> = {
    active: 'badge-green',
    silent: 'badge-yellow',
    vpn_suspected: 'badge-red',
    removed: 'badge-gray',
  }
  return map[status] ?? 'badge-gray'
}

onMounted(() => {
  load()
})
</script>

<style scoped>
</style>
