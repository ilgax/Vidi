<template>
  <div class="space-y-6">
    <div class="flex items-center gap-2">
      <RouterLink to="/students" class="text-sm text-gray-500 dark:text-gray-400 hover:text-gray-700 dark:hover:text-gray-200">← Students</RouterLink>
      <span class="text-gray-300 dark:text-gray-600">/</span>
      <span class="text-sm text-gray-900 dark:text-gray-100">{{ studentDisplayName }}</span>
    </div>

    <div v-if="loading" class="text-sm text-gray-500 dark:text-gray-400">Loading…</div>

    <template v-else>
      <!-- Alerts -->
      <section v-if="alerts.length" class="space-y-2">
        <h3 class="text-sm font-semibold text-gray-700 dark:text-gray-300 uppercase tracking-wide">Alerts</h3>
        <div
          v-for="a in alerts"
          :key="a.id"
          class="flex items-center justify-between bg-red-50 dark:bg-red-900/20 border border-red-200 dark:border-red-800 rounded px-4 py-2 text-sm"
        >
          <span class="text-red-700 dark:text-red-400 font-medium">{{ a.type }}</span>
          <span class="text-red-500 dark:text-red-400 text-xs">score {{ a.score }}</span>
          <button
            @click="acknowledgeAlert(a.id)"
            class="text-xs text-red-600 dark:text-red-400 underline hover:text-red-800 dark:hover:text-red-300"
          >
            Acknowledge
          </button>
        </div>
      </section>

      <!-- Devices -->
      <section class="space-y-2">
        <div class="flex items-center justify-between">
          <h3 class="text-sm font-semibold text-gray-700 dark:text-gray-300 uppercase tracking-wide">Devices</h3>
          <button @click="generateToken" :disabled="generatingToken" class="btn-secondary text-xs">
            {{ generatingToken ? '…' : '+ Enrollment token' }}
          </button>
        </div>
        <div v-if="newToken" class="bg-yellow-50 dark:bg-yellow-900/20 border border-yellow-200 dark:border-yellow-700 rounded px-3 py-3 space-y-2">
          <p class="text-xs font-mono break-all text-gray-800 dark:text-yellow-200">{{ profileUrl(newToken) }}</p>
          <canvas ref="qrCanvas" class="block mx-auto rounded" />
          <p class="text-xs text-center text-gray-500 dark:text-gray-400">Scan with iPad to install profile</p>
        </div>
        <div v-if="devices.length === 0" class="text-sm text-gray-500 dark:text-gray-400">No devices enrolled.</div>
        <table v-else class="w-full text-sm border border-gray-200 dark:border-gray-700 rounded bg-white dark:bg-gray-800">
          <thead class="bg-gray-50 dark:bg-gray-700 text-left text-xs text-gray-500 dark:text-gray-400 uppercase tracking-wide">
            <tr>
              <th class="px-4 py-2">Name</th>
              <th class="px-4 py-2">Platform</th>
              <th class="px-4 py-2">Status</th>
              <th class="px-4 py-2">Last check-in</th>
              <th class="px-4 py-2">IP</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-gray-100 dark:divide-gray-700">
            <tr v-for="d in devices" :key="d.id">
              <td class="px-4 py-2">
                <RouterLink :to="`/devices/${d.id}`" class="text-blue-600 dark:text-blue-400 hover:underline">{{ d.name ?? d.udid }}</RouterLink>
              </td>
              <td class="px-4 py-2 capitalize text-gray-900 dark:text-gray-100">{{ d.platform }}</td>
              <td class="px-4 py-2">
                <span :class="statusBadge(d.status)">{{ d.status }}</span>
              </td>
              <td class="px-4 py-2 text-gray-500 dark:text-gray-400">{{ d.last_checkin ? fmtDate(d.last_checkin) : '—' }}</td>
              <td class="px-4 py-2 text-gray-500 dark:text-gray-400 font-mono text-xs">{{ d.last_ip ?? '—' }}</td>
            </tr>
          </tbody>
        </table>
      </section>

      <!-- Schedules -->
      <section class="space-y-3">
        <div class="flex items-center justify-between">
          <h3 class="text-sm font-semibold text-gray-700 dark:text-gray-300 uppercase tracking-wide">Schedules</h3>
          <button @click="showAddSchedule = !showAddSchedule" class="btn-secondary text-xs">
            {{ showAddSchedule ? 'Cancel' : '+ Add schedule' }}
          </button>
        </div>

        <div v-if="showAddSchedule" class="border border-gray-200 dark:border-gray-700 rounded bg-gray-50 dark:bg-gray-800/50 p-4 space-y-3 text-sm">
          <div>
            <p class="text-xs text-gray-500 dark:text-gray-400 mb-1">Days</p>
            <div class="flex gap-3 flex-wrap">
              <label v-for="[label, val] in DAY_LABELS" :key="val" class="flex items-center gap-1 cursor-pointer text-gray-700 dark:text-gray-300">
                <input type="checkbox" :value="val" v-model="newSchedule.days_of_week" class="cursor-pointer" />
                <span>{{ label }}</span>
              </label>
            </div>
          </div>
          <div class="flex gap-3">
            <div class="flex-1">
              <p class="text-xs text-gray-500 dark:text-gray-400 mb-1">Start time</p>
              <input type="time" v-model="newSchedule.start_time" class="input w-full" />
            </div>
            <div class="flex-1">
              <p class="text-xs text-gray-500 dark:text-gray-400 mb-1">End time</p>
              <input type="time" v-model="newSchedule.end_time" class="input w-full" />
            </div>
          </div>
          <p v-if="scheduleError" class="text-xs text-red-600 dark:text-red-400">{{ scheduleError }}</p>
          <button
            @click="addSchedule"
            :disabled="addingSchedule || !canAddSchedule"
            class="btn-secondary text-xs"
          >
            {{ addingSchedule ? '…' : 'Save' }}
          </button>
        </div>

        <div v-if="schedules.length === 0" class="text-sm text-gray-500 dark:text-gray-400">No monitoring schedules.</div>
        <table v-else class="w-full text-sm border border-gray-200 dark:border-gray-700 rounded bg-white dark:bg-gray-800">
          <thead class="bg-gray-50 dark:bg-gray-700 text-left text-xs text-gray-500 dark:text-gray-400 uppercase tracking-wide">
            <tr>
              <th class="px-4 py-2">Days</th>
              <th class="px-4 py-2">Hours</th>
              <th class="px-4 py-2"></th>
            </tr>
          </thead>
          <tbody class="divide-y divide-gray-100 dark:divide-gray-700">
            <tr v-for="s in schedules" :key="s.id">
              <td class="px-4 py-2 text-xs text-gray-900 dark:text-gray-100">{{ fmtDays(s.days_of_week) }}</td>
              <td class="px-4 py-2 font-mono text-xs text-gray-900 dark:text-gray-100">{{ s.start_time }} – {{ s.end_time }}</td>
              <td class="px-4 py-2 text-right">
                <button @click="deleteSchedule(s.id)" class="text-red-500 hover:text-red-700 dark:hover:text-red-400 text-xs">Remove</button>
              </td>
            </tr>
          </tbody>
        </table>
      </section>

      <!-- Block rules -->
      <section class="space-y-3">
        <div class="flex items-center justify-between">
          <h3 class="text-sm font-semibold text-gray-700 dark:text-gray-300 uppercase tracking-wide">Block rules</h3>
          <button @click="showAddBlock = !showAddBlock" class="btn-secondary text-xs">
            {{ showAddBlock ? 'Cancel' : '+ Block domain' }}
          </button>
        </div>

        <div v-if="showAddBlock" class="flex gap-2">
          <input
            v-model="newBlockDomain"
            type="text"
            placeholder="instagram.com"
            class="input flex-1 text-xs"
            @keydown.enter="addBlock"
          />
          <button @click="addBlock" :disabled="!newBlockDomain || addingBlock" class="btn-secondary text-xs">
            {{ addingBlock ? '…' : 'Block' }}
          </button>
        </div>
        <p v-if="blockError" class="text-xs text-red-600 dark:text-red-400">{{ blockError }}</p>

        <div v-if="blocks.length === 0" class="text-sm text-gray-500 dark:text-gray-400">No block rules for this student.</div>
        <table v-else class="w-full text-sm border border-gray-200 dark:border-gray-700 rounded bg-white dark:bg-gray-800">
          <thead class="bg-gray-50 dark:bg-gray-700 text-left text-xs text-gray-500 dark:text-gray-400 uppercase tracking-wide">
            <tr>
              <th class="px-4 py-2">Domain</th>
              <th class="px-4 py-2"></th>
            </tr>
          </thead>
          <tbody class="divide-y divide-gray-100 dark:divide-gray-700">
            <tr v-for="b in blocks" :key="b.id">
              <td class="px-4 py-2 font-mono text-xs text-gray-900 dark:text-gray-100">{{ b.domain }}</td>
              <td class="px-4 py-2 text-right">
                <button @click="deleteBlock(b.id)" class="text-red-500 hover:text-red-700 dark:hover:text-red-400 text-xs">Remove</button>
              </td>
            </tr>
          </tbody>
        </table>
      </section>

      <!-- DNS stats -->
      <section v-if="dnsStats && devices.length > 0" class="space-y-3">
        <h3 class="text-sm font-semibold text-gray-700 dark:text-gray-300 uppercase tracking-wide">DNS stats</h3>
        <div class="grid grid-cols-3 gap-3">
          <div class="bg-white dark:bg-gray-800 border border-gray-200 dark:border-gray-700 rounded p-3 text-center">
            <p class="text-2xl font-semibold text-gray-900 dark:text-gray-100">{{ dnsStats.total.toLocaleString() }}</p>
            <p class="text-xs text-gray-500 dark:text-gray-400 mt-0.5">Total queries</p>
          </div>
          <div class="bg-white dark:bg-gray-800 border border-gray-200 dark:border-gray-700 rounded p-3 text-center">
            <p class="text-2xl font-semibold text-red-600 dark:text-red-400">{{ dnsStats.blocked.toLocaleString() }}</p>
            <p class="text-xs text-gray-500 dark:text-gray-400 mt-0.5">Blocked</p>
          </div>
          <div class="bg-white dark:bg-gray-800 border border-gray-200 dark:border-gray-700 rounded p-3 text-center">
            <p class="text-2xl font-semibold text-gray-900 dark:text-gray-100">{{ blockRate(dnsStats) }}%</p>
            <p class="text-xs text-gray-500 dark:text-gray-400 mt-0.5">Block rate</p>
          </div>
        </div>
        <div v-if="dnsStats.top_domains.length" class="bg-white dark:bg-gray-800 border border-gray-200 dark:border-gray-700 rounded">
          <p class="text-xs font-semibold text-gray-500 dark:text-gray-400 uppercase tracking-wide px-4 py-2 border-b border-gray-100 dark:border-gray-700">Top domains</p>
          <table class="w-full text-sm">
            <tbody class="divide-y divide-gray-100 dark:divide-gray-700">
              <tr v-for="d in dnsStats.top_domains" :key="d.domain">
                <td class="px-4 py-1.5 font-mono text-xs text-gray-900 dark:text-gray-100">{{ d.domain }}</td>
                <td class="px-4 py-1.5 text-right text-xs text-gray-500 dark:text-gray-400">{{ d.count.toLocaleString() }}</td>
                <td class="px-4 py-1.5 text-right">
                  <span v-if="d.blocked_count > 0" class="badge-red">{{ d.blocked_count }} blocked</span>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </section>

      <!-- DNS logs -->
      <section class="space-y-2">
        <h3 class="text-sm font-semibold text-gray-700 dark:text-gray-300 uppercase tracking-wide">DNS logs</h3>
        <div v-if="devices.length === 0" class="text-sm text-gray-500 dark:text-gray-400">No devices — no logs.</div>
        <template v-else>
          <form @submit.prevent="applyDomainFilter" class="flex gap-2">
            <input
              v-model="domainFilter"
              type="text"
              placeholder="Filter by domain…"
              class="input flex-1 text-xs"
            />
            <button type="submit" class="btn-secondary text-xs">Filter</button>
            <button v-if="activeDomainFilter" type="button" @click="clearDomainFilter" class="btn-secondary text-xs">Clear</button>
          </form>
          <div v-if="dnsLogs.length === 0" class="text-sm text-gray-500 dark:text-gray-400">No DNS logs.</div>
          <table v-else class="w-full text-sm border border-gray-200 dark:border-gray-700 rounded bg-white dark:bg-gray-800">
            <thead class="bg-gray-50 dark:bg-gray-700 text-left text-xs text-gray-500 dark:text-gray-400 uppercase tracking-wide">
              <tr>
                <th class="px-4 py-2">Domain</th>
                <th class="px-4 py-2">Blocked</th>
                <th class="px-4 py-2">Time</th>
              </tr>
            </thead>
            <tbody class="divide-y divide-gray-100 dark:divide-gray-700">
              <tr v-for="l in dnsLogs" :key="l.id">
                <td class="px-4 py-2 font-mono text-xs text-gray-900 dark:text-gray-100">{{ l.domain }}</td>
                <td class="px-4 py-2">
                  <span v-if="l.blocked" class="badge-red">Blocked</span>
                  <span v-else class="badge-gray">—</span>
                </td>
                <td class="px-4 py-2 text-gray-500 dark:text-gray-400 text-xs">{{ fmtDate(l.queried_at) }}</td>
              </tr>
            </tbody>
          </table>
          <button
            v-if="dnsCursor !== null"
            @click="loadMoreDns"
            class="text-xs text-blue-600 dark:text-blue-400 hover:underline"
          >
            Load more
          </button>
        </template>
      </section>
    </template>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, onMounted, watch, nextTick } from 'vue'
import { useRoute } from 'vue-router'
import QRCode from 'qrcode'
import api from '../api'
import { useWebSocket } from '../composables/useWebSocket'
import { useAuthStore } from '../stores/auth'

const route = useRoute()
const id = route.params.id as string

interface Student { id: string; email: string; name: string | null; surname: string | null }
interface Device {
  id: string; udid: string; name: string | null; platform: string
  student_id: string; status: string; last_checkin: string | null; last_ip: string | null
}
interface DNSLog { id: number; domain: string; blocked: boolean; queried_at: string }
interface Alert { id: string; device_id: string; type: string; score: number }
interface Schedule {
  id: string
  student_id: string
  days_of_week: number[]
  start_time: string
  end_time: string
  timezone: string
}

// Display order starts Monday; each entry is [label, value] where value matches backend (0=Sun…6=Sat)
const DAY_LABELS: [string, number][] = [['Mon', 1], ['Tue', 2], ['Wed', 3], ['Thu', 4], ['Fri', 5], ['Sat', 6], ['Sun', 0]]
const DAY_NAME: Record<number, string> = Object.fromEntries(DAY_LABELS)
const DNS_PAGE = 100

const loading = ref(true)
const student = ref<Student | null>(null)
const studentDisplayName = computed(() => {
  const s = student.value
  if (!s) return id
  if (s.name && s.surname) return `${s.name} ${s.surname}`
  if (s.name) return s.name
  if (s.surname) return s.surname
  return s.email
})
const devices = ref<Device[]>([])
const dnsLogs = ref<DNSLog[]>([])
const alerts = ref<Alert[]>([])
const dnsCursor = ref<number | null>(null)
const domainFilter = ref('')
const activeDomainFilter = ref('')
const newToken = ref<string | null>(null)
const generatingToken = ref(false)
const qrCanvas = ref<HTMLCanvasElement | null>(null)
const schedules = ref<Schedule[]>([])
const showAddSchedule = ref(false)

interface DomainStat { domain: string; count: number; blocked_count: number }
interface DNSStats { total: number; blocked: number; top_domains: DomainStat[] }

interface BlockRule { id: string; domain: string }
const blocks = ref<BlockRule[]>([])
const dnsStats = ref<DNSStats | null>(null)
const showAddBlock = ref(false)
const newBlockDomain = ref('')
const addingBlock = ref(false)
const blockError = ref('')
const addingSchedule = ref(false)
const scheduleError = ref('')
const newSchedule = ref({ days_of_week: [] as number[], start_time: '', end_time: '' })

const canAddSchedule = computed(
  () => newSchedule.value.days_of_week.length > 0 && !!newSchedule.value.start_time && !!newSchedule.value.end_time
)

async function load() {
  loading.value = true
  const [sRes, dRes, aRes, schRes, bRes] = await Promise.all([
    api.get(`/teacher/students/${id}`),
    api.get('/teacher/devices'),
    api.get('/teacher/alerts'),
    api.get('/teacher/schedules'),
    api.get('/teacher/blocks'),
  ])

  student.value = sRes.data.data

  // Only show devices belonging to this student
  devices.value = (dRes.data.data as Device[]).filter(d => d.student_id === id)

  schedules.value = (schRes.data.data as Schedule[]).filter(s => s.student_id === id)
  blocks.value = (bRes.data.data as (BlockRule & { student_id: string | null })[]).filter(b => b.student_id === id)

  // Only show alerts for this student's devices
  const deviceIds = new Set(devices.value.map(d => d.id))
  alerts.value = (aRes.data.data as Alert[]).filter(a => deviceIds.has(a.device_id))

  // Fetch DNS logs and stats for the first enrolled device
  if (devices.value.length > 0) {
    const deviceId = devices.value[0].id
    const [dnsPage, statsRes] = await Promise.all([
      fetchDnsPage(null),
      api.get(`/teacher/dns-stats?device_id=${deviceId}`),
    ])
    dnsLogs.value = dnsPage.items
    dnsCursor.value = dnsPage.next_cursor
    dnsStats.value = statsRes.data.data as DNSStats
  }

  loading.value = false
}

async function fetchDnsPage(cursor: number | null): Promise<{ items: DNSLog[]; next_cursor: number | null }> {
  const deviceId = devices.value[0].id
  const params = new URLSearchParams({ device_id: deviceId, limit: String(DNS_PAGE) })
  if (cursor !== null) params.set('before', String(cursor))
  if (activeDomainFilter.value) params.set('domain', activeDomainFilter.value)

  const { data } = await api.get(`/teacher/dns-logs?${params}`)
  const page = data.data
  return { items: page.items as DNSLog[], next_cursor: page.next_cursor as number | null }
}

async function applyDomainFilter() {
  activeDomainFilter.value = domainFilter.value.trim()
  const { items, next_cursor } = await fetchDnsPage(null)
  dnsLogs.value = items
  dnsCursor.value = next_cursor
}

async function clearDomainFilter() {
  domainFilter.value = ''
  activeDomainFilter.value = ''
  const { items, next_cursor } = await fetchDnsPage(null)
  dnsLogs.value = items
  dnsCursor.value = next_cursor
}

async function loadMoreDns() {
  if (!dnsCursor.value) return
  const { items, next_cursor } = await fetchDnsPage(dnsCursor.value)
  dnsLogs.value = [...dnsLogs.value, ...items]
  dnsCursor.value = next_cursor
}

function profileUrl(token: string): string {
  return `${window.location.origin}/api/mdm/profile/${token}`
}

async function generateToken() {
  generatingToken.value = true
  try {
    const { data } = await api.post('/teacher/tokens', { student_id: id })
    newToken.value = data.data.token
  } finally {
    generatingToken.value = false
  }
}

watch([newToken, qrCanvas], async ([token, canvas]) => {
  if (!token || !canvas) return
  await nextTick()
  QRCode.toCanvas(canvas, profileUrl(token), { width: 200, margin: 2 })
})

async function addBlock() {
  if (!newBlockDomain.value) return
  addingBlock.value = true
  blockError.value = ''
  try {
    await api.post('/teacher/blocks', { domain: newBlockDomain.value, student_id: id })
    newBlockDomain.value = ''
    showAddBlock.value = false
    const { data } = await api.get('/teacher/blocks')
    blocks.value = (data.data as (BlockRule & { student_id: string | null })[]).filter(b => b.student_id === id)
  } catch (e: any) {
    blockError.value = e.response?.data?.detail ?? 'Failed to add block rule.'
  } finally {
    addingBlock.value = false
  }
}

async function deleteBlock(blockId: string) {
  await api.delete(`/teacher/blocks/${blockId}`)
  blocks.value = blocks.value.filter(b => b.id !== blockId)
}

async function addSchedule() {
  addingSchedule.value = true
  scheduleError.value = ''
  try {
    await api.post('/teacher/schedules', {
      student_id: id,
      days_of_week: newSchedule.value.days_of_week,
      start_time: newSchedule.value.start_time,
      end_time: newSchedule.value.end_time,
      timezone: 'Europe/Istanbul',
    })
    newSchedule.value = { days_of_week: [], start_time: '', end_time: '' }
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
  await api.delete(`/teacher/schedules/${scheduleId}`)
  schedules.value = schedules.value.filter(s => s.id !== scheduleId)
}

function fmtDays(days: number[]): string {
  // Sort by Mon-first display order
  const order = DAY_LABELS.map(([, v]) => v)
  return [...days].sort((a, b) => order.indexOf(a) - order.indexOf(b)).map(d => DAY_NAME[d]).join(', ')
}

function blockRate(stats: DNSStats): string {
  if (stats.total === 0) return '0'
  return ((stats.blocked / stats.total) * 100).toFixed(1)
}

async function acknowledgeAlert(alertId: string) {
  await api.put(`/teacher/alerts/${alertId}`, { acknowledged: true })
  alerts.value = alerts.value.filter(a => a.id !== alertId)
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
  const token = useAuthStore().token
  if (token) {
    useWebSocket(token, (type, data) => {
      if (type === 'dns_log') {
        const log = data as DNSLog & { device_id: string }
        // Only prepend if it belongs to one of this student's devices
        const deviceIds = new Set(devices.value.map(d => d.id))
        if (deviceIds.has(log.device_id) && !activeDomainFilter.value) {
          dnsLogs.value.unshift(log)
        }
      }
      if (type === 'alert') {
        const a = data as Alert & { device_id: string }
        const deviceIds = new Set(devices.value.map(d => d.id))
        if (deviceIds.has(a.device_id) && !alerts.value.find(x => x.id === a.id)) {
          alerts.value.unshift(a)
        }
      }
    })
  }
})
</script>

<style scoped>
@reference "tailwindcss";
.badge-green  { @apply inline-block px-2 py-0.5 rounded text-xs font-medium bg-green-100 text-green-700 dark:bg-green-900 dark:text-green-300; }
.badge-yellow { @apply inline-block px-2 py-0.5 rounded text-xs font-medium bg-yellow-100 text-yellow-700 dark:bg-yellow-900 dark:text-yellow-300; }
.badge-red    { @apply inline-block px-2 py-0.5 rounded text-xs font-medium bg-red-100 text-red-700 dark:bg-red-900 dark:text-red-300; }
.badge-gray   { @apply inline-block px-2 py-0.5 rounded text-xs font-medium bg-gray-100 text-gray-500 dark:bg-gray-700 dark:text-gray-400; }
.btn-secondary { @apply border border-gray-300 dark:border-gray-600 text-sm text-gray-700 dark:text-gray-300 rounded px-3 py-1.5 hover:bg-gray-50 dark:hover:bg-gray-700 disabled:opacity-50; }
.input         { @apply border border-gray-300 dark:border-gray-600 rounded px-3 py-2 text-sm bg-white dark:bg-gray-700 text-gray-900 dark:text-gray-100 focus:outline-none focus:ring-2 focus:ring-gray-400; }
</style>
