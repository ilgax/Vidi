<template>
  <div class="space-y-6">
    <div class="flex items-center gap-2">
      <RouterLink to="/" class="text-sm text-gray-500 hover:text-gray-700">← Students</RouterLink>
      <span class="text-gray-300">/</span>
      <span class="text-sm text-gray-900">{{ student?.email ?? id }}</span>
    </div>

    <div v-if="loading" class="text-sm text-gray-500">Loading…</div>

    <template v-else>
      <!-- Alerts -->
      <section v-if="alerts.length" class="space-y-2">
        <h3 class="text-sm font-semibold text-gray-700 uppercase tracking-wide">Alerts</h3>
        <div
          v-for="a in alerts"
          :key="a.id"
          class="flex items-center justify-between bg-red-50 border border-red-200 rounded px-4 py-2 text-sm"
        >
          <span class="text-red-700 font-medium">{{ a.type }}</span>
          <span class="text-red-500 text-xs">score {{ a.score }}</span>
          <button
            @click="acknowledgeAlert(a.id)"
            class="text-xs text-red-600 underline hover:text-red-800"
          >
            Acknowledge
          </button>
        </div>
      </section>

      <!-- Devices -->
      <section class="space-y-2">
        <div class="flex items-center justify-between">
          <h3 class="text-sm font-semibold text-gray-700 uppercase tracking-wide">Devices</h3>
          <button @click="generateToken" :disabled="generatingToken" class="btn-secondary text-xs">
            {{ generatingToken ? '…' : '+ Enrollment token' }}
          </button>
        </div>
        <p v-if="newToken" class="text-xs bg-yellow-50 border border-yellow-200 rounded px-3 py-2 font-mono break-all">
          Token: {{ newToken }}
        </p>
        <div v-if="devices.length === 0" class="text-sm text-gray-500">No devices enrolled.</div>
        <table v-else class="w-full text-sm border border-gray-200 rounded bg-white">
          <thead class="bg-gray-50 text-left text-xs text-gray-500 uppercase tracking-wide">
            <tr>
              <th class="px-4 py-2">Name</th>
              <th class="px-4 py-2">Platform</th>
              <th class="px-4 py-2">Status</th>
              <th class="px-4 py-2">Last check-in</th>
              <th class="px-4 py-2">IP</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-gray-100">
            <tr v-for="d in devices" :key="d.id">
              <td class="px-4 py-2">{{ d.name ?? d.udid }}</td>
              <td class="px-4 py-2 capitalize">{{ d.platform }}</td>
              <td class="px-4 py-2">
                <span :class="statusBadge(d.status)">{{ d.status }}</span>
              </td>
              <td class="px-4 py-2 text-gray-500">{{ d.last_checkin ? fmtDate(d.last_checkin) : '—' }}</td>
              <td class="px-4 py-2 text-gray-500 font-mono text-xs">{{ d.last_ip ?? '—' }}</td>
            </tr>
          </tbody>
        </table>
      </section>

      <!-- DNS logs -->
      <section class="space-y-2">
        <h3 class="text-sm font-semibold text-gray-700 uppercase tracking-wide">DNS logs</h3>
        <div v-if="dnsLogs.length === 0" class="text-sm text-gray-500">No DNS logs.</div>
        <table v-else class="w-full text-sm border border-gray-200 rounded bg-white">
          <thead class="bg-gray-50 text-left text-xs text-gray-500 uppercase tracking-wide">
            <tr>
              <th class="px-4 py-2">Domain</th>
              <th class="px-4 py-2">Blocked</th>
              <th class="px-4 py-2">Time</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-gray-100">
            <tr v-for="l in dnsLogs" :key="l.id">
              <td class="px-4 py-2 font-mono text-xs">{{ l.domain }}</td>
              <td class="px-4 py-2">
                <span v-if="l.blocked" class="badge-red">Blocked</span>
                <span v-else class="badge-gray">—</span>
              </td>
              <td class="px-4 py-2 text-gray-500 text-xs">{{ fmtDate(l.queried_at) }}</td>
            </tr>
          </tbody>
        </table>
        <button
          v-if="dnsLogs.length >= dnsLimit"
          @click="loadMoreDns"
          class="text-xs text-blue-600 hover:underline"
        >
          Load more
        </button>
      </section>
    </template>
  </div>
</template>

<script setup lang="ts">
import { ref, onMounted } from 'vue'
import { useRoute } from 'vue-router'
import api from '../api'

const route = useRoute()
const id = route.params.id as string

interface Student { id: string; email: string }
interface Device {
  id: string; udid: string; name: string | null; platform: string
  status: string; last_checkin: string | null; last_ip: string | null
}
interface DNSLog { id: number; domain: string; blocked: boolean; queried_at: string }
interface Alert { id: string; type: string; score: number }

const loading = ref(true)
const student = ref<Student | null>(null)
const devices = ref<Device[]>([])
const dnsLogs = ref<DNSLog[]>([])
const alerts = ref<Alert[]>([])
const dnsLimit = ref(50)
const newToken = ref<string | null>(null)
const generatingToken = ref(false)

async function load() {
  loading.value = true
  const [sRes, dRes, logsRes, aRes] = await Promise.all([
    api.get(`/teacher/students/${id}`),
    api.get('/teacher/devices'),
    api.get(`/teacher/dns-logs?limit=${dnsLimit.value}&offset=0`),
    api.get('/teacher/alerts'),
  ])
  student.value = sRes.data.data
  devices.value = dRes.data.data as Device[]

  // Filter dns-logs to this student's devices
  const studentDeviceIds = new Set(
    (dRes.data.data as Device[]).map((d: Device) => d.id)
  )
  dnsLogs.value = (logsRes.data.data as DNSLog[]).filter((l: any) =>
    studentDeviceIds.has(l.device_id)
  )

  alerts.value = (aRes.data.data as Alert[])
  loading.value = false
}

async function loadMoreDns() {
  dnsLimit.value += 50
  const dRes = await api.get('/teacher/devices')
  const studentDeviceIds = new Set((dRes.data.data as Device[]).map((d: Device) => d.id))
  const { data } = await api.get(`/teacher/dns-logs?limit=${dnsLimit.value}&offset=0`)
  dnsLogs.value = (data.data as any[]).filter((l) => studentDeviceIds.has(l.device_id))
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

async function acknowledgeAlert(alertId: string) {
  await api.put(`/teacher/alerts/${alertId}`, { acknowledged: true })
  alerts.value = alerts.value.filter((a) => a.id !== alertId)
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

onMounted(load)
</script>

<style scoped>
@reference "tailwindcss";
.badge-green  { @apply inline-block px-2 py-0.5 rounded text-xs font-medium bg-green-100 text-green-700; }
.badge-yellow { @apply inline-block px-2 py-0.5 rounded text-xs font-medium bg-yellow-100 text-yellow-700; }
.badge-red    { @apply inline-block px-2 py-0.5 rounded text-xs font-medium bg-red-100 text-red-700; }
.badge-gray   { @apply inline-block px-2 py-0.5 rounded text-xs font-medium bg-gray-100 text-gray-500; }
.btn-secondary { @apply border border-gray-300 text-sm text-gray-700 rounded px-3 py-1.5 hover:bg-gray-50 disabled:opacity-50; }
</style>
