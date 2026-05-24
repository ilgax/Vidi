<template>
  <div class="space-y-4">
    <h2 class="text-lg font-semibold text-gray-900 dark:text-gray-100">Alerts</h2>

    <!-- Filters -->
    <div class="flex gap-2">
      <select v-model="filterType" class="input w-40">
        <option value="">All types</option>
        <option value="vpn_suspected">VPN Suspected</option>
        <option value="silent">Silent</option>
        <option value="removed">Removed</option>
      </select>
      <input v-model="search" type="search" placeholder="Search student or device…" class="input w-52" />
    </div>

    <div v-if="loading" class="space-y-2 p-4">
      <div class="skeleton h-4 w-32 rounded"></div>
      <div v-for="i in 4" :key="i" class="skeleton h-16 w-full rounded"></div>
    </div>
    <div v-else-if="enriched.length === 0" class="text-sm text-gray-500 dark:text-gray-400">No unresolved alerts.</div>
    <div v-else-if="filtered.length === 0" class="text-sm text-gray-500 dark:text-gray-400">No alerts match filters.</div>

    <table v-else class="w-full text-sm border border-gray-200 dark:border-gray-700 rounded bg-white dark:bg-gray-800">
      <thead class="bg-gray-50 dark:bg-gray-700 text-left text-xs text-gray-500 dark:text-gray-400 uppercase tracking-wide">
        <tr>
          <th class="px-4 py-2">Student</th>
          <th class="px-4 py-2">Device</th>
          <th class="px-4 py-2">Type</th>
          <th class="px-4 py-2">Score</th>
          <th class="px-4 py-2">Triggered</th>
          <th class="px-4 py-2"></th>
        </tr>
      </thead>
      <tbody class="divide-y divide-gray-100 dark:divide-gray-700">
        <tr v-for="a in filtered" :key="a.id" :class="a.acknowledged ? 'opacity-50' : ''">
          <td class="px-4 py-2">
            <RouterLink :to="`/students/${a.student_id}`" class="text-blue-600 dark:text-blue-400 hover:underline">
              {{ a.student_name }}
            </RouterLink>
          </td>
          <td class="px-4 py-2 text-gray-600 dark:text-gray-300">{{ a.device_name }}</td>
          <td class="px-4 py-2">
            <span :class="typeBadge(a.type)">{{ a.type }}</span>
          </td>
          <td class="px-4 py-2 font-mono text-gray-900 dark:text-gray-100">{{ a.score }}</td>
          <td class="px-4 py-2 text-gray-500 dark:text-gray-400 text-xs">{{ fmtDate(a.triggered_at) }}</td>
          <td class="px-4 py-2 text-right space-x-3">
            <button
              v-if="!a.acknowledged"
              @click="acknowledge(a.id)"
              class="text-xs text-gray-500 dark:text-gray-400 underline hover:text-gray-800 dark:hover:text-gray-200"
            >
              Acknowledge
            </button>
            <button
              @click="resolve(a.id)"
              class="text-xs text-red-500 underline hover:text-red-700 dark:hover:text-red-400"
            >
              Resolve
            </button>
          </td>
        </tr>
      </tbody>
    </table>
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
  name: string | null
  udid: string
  student_id: string
}

interface Student {
  id: string
  name: string | null
  surname: string | null
}

const loading = ref(true)
const alerts = ref<Alert[]>([])
const deviceMap = ref<Map<string, Device>>(new Map())
const studentMap = ref<Map<string, Student>>(new Map())
const search = ref('')
const filterType = ref('')
const toast = useToast()
const confirm = useConfirm()
const wsStore = useWsStore()

// Subscribe to new alert events from the shared WebSocket store.
function handleWsAlert(data: unknown) {
  const a = data as Alert
  if (!alerts.value.find(x => x.id === a.id)) {
    alerts.value.unshift(a)
  }
}

wsStore.on('alert', handleWsAlert)
onUnmounted(() => wsStore.off('alert', handleWsAlert))

const enriched = computed(() =>
  alerts.value.map((a) => {
    const device = deviceMap.value.get(a.deviceId)
    const student = device ? studentMap.value.get(device.student_id) : undefined
    return {
      ...a,
      device_name: device?.name ?? device?.udid ?? 'none',
      student_id: student?.id ?? '',
      student_name: student ? (student.name && student.surname ? `${student.name} ${student.surname}` : student.name ?? student.surname ?? 'none') : 'none',
    }
  })
)

const filtered = computed(() => {
  const q = search.value.trim().toLowerCase()
  return enriched.value.filter(a => {
    if (filterType.value && a.type !== filterType.value) return false
    if (q && !a.student_name.toLowerCase().includes(q) && !a.device_name.toLowerCase().includes(q)) return false
    return true
  })
})

async function load() {
  loading.value = true
  try {
    const [aRes, dRes, sRes] = await Promise.all([
      api.get('/teacher/alerts'),
      api.get('/teacher/devices'),
      api.get('/teacher/students'),
    ])

    alerts.value = aRes.data.data as Alert[]

    const dm = new Map<string, Device>()
    for (const d of dRes.data.data as Device[]) dm.set(d.id, d)
    deviceMap.value = dm

    const sm = new Map<string, Student>()
    for (const s of sRes.data.data as Student[]) sm.set(s.id, s)
    studentMap.value = sm
  } catch (e: any) {
    toast.add(e.response?.data?.detail ?? 'Failed to load alerts.')
  } finally {
    loading.value = false
  }
}

async function acknowledge(id: string) {
  try {
    await api.put(`/teacher/alerts/${id}`, { acknowledged: true })
    const a = alerts.value.find(a => a.id === id)
    if (a) a.acknowledged = true
  } catch (e: any) {
    toast.add(e.response?.data?.detail ?? 'Failed to acknowledge alert.')
  }
}

async function resolve(id: string) {
  if (!(await confirm.show('Resolve this alert?'))) return
  try {
    await api.put(`/teacher/alerts/${id}`, { resolved_at: new Date().toISOString() })
    alerts.value = alerts.value.filter(a => a.id !== id)
  } catch (e: any) {
    toast.add(e.response?.data?.detail ?? 'Failed to resolve alert.')
  }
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

onMounted(() => {
  load()
})
</script>

<style scoped>
</style>
