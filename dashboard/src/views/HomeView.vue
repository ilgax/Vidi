<template>
  <div class="space-y-6">
    <h2 class="text-lg font-semibold text-gray-900 dark:text-gray-100">Overview</h2>

    <div v-if="loading" class="text-sm text-gray-500 dark:text-gray-400">Loading…</div>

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
                <RouterLink :to="`/students/${deviceMap.get(a.device_id)?.student_id}`" class="text-blue-600 dark:text-blue-400 hover:underline">
                  {{ studentNameForDevice(a.device_id) }}
                </RouterLink>
              </td>
              <td class="py-1 text-gray-500 dark:text-gray-400">{{ deviceMap.get(a.device_id)?.name ?? deviceMap.get(a.device_id)?.udid ?? 'None' }}</td>
              <td class="py-1"><span :class="typeBadge(a.type)">{{ a.type }}</span></td>
              <td class="py-1 text-xs text-gray-400 dark:text-gray-500 text-right">{{ fmtDate(a.triggered_at) }}</td>
            </tr>
          </tbody>
        </table>
      </div>
    </template>
  </div>
</template>

<script setup lang="ts">
import { ref, onMounted } from 'vue'
import api from '../api'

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

onMounted(async () => {
  const todayStart = new Date()
  todayStart.setHours(0, 0, 0, 0)

  const [sRes, dRes, aRes, statsRes] = await Promise.all([
    api.get('/teacher/students'),
    api.get('/teacher/devices'),
    api.get('/teacher/alerts'),
    api.get('/teacher/dns-stats', { params: { since: todayStart.toISOString(), top_n: 10 } }),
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

  loading.value = false
})

function studentNameForDevice(deviceId: string): string {
  const s = studentMap.value.get(deviceMap.value.get(deviceId)?.student_id ?? '')
  if (!s) return 'None'
  if (s.name && s.surname) return `${s.name} ${s.surname}`
  return s.name ?? s.surname ?? 'None'
}

function fmtDate(iso: string): string {
  return new Date(iso).toLocaleString()
}

function typeBadge(type: string): string {
  const map: Record<string, string> = {
    vpn_suspected: 'badge-red',
    silent: 'badge-yellow',
    removed: 'badge-gray',
  }
  return map[type] ?? 'badge-gray'
}
</script>

<style scoped>
@reference "tailwindcss";
.badge-red    { @apply inline-block px-2 py-0.5 rounded text-xs font-medium bg-red-100 text-red-700 dark:bg-red-900 dark:text-red-300; }
.badge-yellow { @apply inline-block px-2 py-0.5 rounded text-xs font-medium bg-yellow-100 text-yellow-700 dark:bg-yellow-900 dark:text-yellow-300; }
.badge-gray   { @apply inline-block px-2 py-0.5 rounded text-xs font-medium bg-gray-100 text-gray-500 dark:bg-gray-700 dark:text-gray-400; }
</style>
