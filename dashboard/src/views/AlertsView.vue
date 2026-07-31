<template>
  <div class="space-y-6">
    <h2 class="text-xl font-semibold text-slate-900 dark:text-white tracking-tight">{{ $t('alerts.title') }}</h2>

    <!-- Filters -->
    <div class="flex flex-wrap gap-3">
      <select v-model="filterType" class="input w-40 shadow-sm">
        <option value="">{{ $t('alerts.filter.all_types') }}</option>
        <option value="vpn_suspected">{{ $t('alerts.filter.vpn') }}</option>
        <option value="silent">{{ $t('alerts.filter.silent') }}</option>
        <option value="removed">{{ $t('alerts.filter.removed') }}</option>
        <option value="protection_degraded">{{ $t('alerts.filter.protection') }}</option>
      </select>
      <input v-model="search" type="search" :placeholder="$t('alerts.filter.search_placeholder')" class="input w-64 shadow-sm" />
    </div>

    <div v-if="loading" class="space-y-3">
      <div class="skeleton h-4 w-32 rounded-md"></div>
      <div v-for="i in 4" :key="i" class="skeleton h-16 w-full rounded-md shadow-sm"></div>
    </div>
    <div v-else-if="enriched.length === 0" class="text-sm text-slate-500 dark:text-slate-400 italic bg-white dark:bg-slate-900 p-6 rounded-md border border-slate-200 dark:border-slate-800 shadow-sm text-center">{{ $t('alerts.empty.no_unresolved') }}</div>
    <div v-else-if="filtered.length === 0" class="text-sm text-slate-500 dark:text-slate-400 italic bg-white dark:bg-slate-900 p-6 rounded-md border border-slate-200 dark:border-slate-800 shadow-sm text-center">{{ $t('alerts.empty.no_match') }}</div>

    <div v-else class="overflow-x-auto bg-white dark:bg-slate-900 border border-slate-200 dark:border-slate-800 rounded-md shadow-sm">
      <table class="w-full text-sm text-left">
        <thead class="bg-slate-50 dark:bg-slate-800/50 text-slate-500 dark:text-slate-400 text-xs uppercase tracking-wider font-semibold border-b border-slate-200 dark:border-slate-700/50">
          <tr>
            <th class="px-5 py-3">{{ $t('alerts.columns.student') }}</th>
            <th class="px-5 py-3">{{ $t('alerts.columns.device') }}</th>
            <th class="px-5 py-3">{{ $t('alerts.columns.type') }}</th>
            <th class="px-5 py-3">{{ $t('alerts.columns.score') }}</th>
            <th class="px-5 py-3">{{ $t('alerts.columns.triggered') }}</th>
            <th class="px-5 py-3 text-right">{{ $t('alerts.columns.actions') }}</th>
          </tr>
        </thead>
        <tbody class="divide-y divide-slate-100 dark:divide-slate-800/50">
          <tr v-for="a in paged" :key="a.id" 
              class="even:bg-slate-50/50 dark:even:bg-slate-800/20 hover:bg-slate-50 dark:hover:bg-slate-800/40 transition-colors"
              :class="a.acknowledged ? 'opacity-50 grayscale-[50%]' : ''">
            <td class="px-5 py-3">
              <RouterLink :to="`/students/${a.student_id}`" class="font-medium text-blue-600 dark:text-blue-400 hover:text-blue-700 dark:hover:text-blue-300 transition-colors">
                {{ a.student_name }}
              </RouterLink>
            </td>
            <td class="px-5 py-3 text-slate-600 dark:text-slate-300">{{ a.device_name }}</td>
            <td class="px-5 py-3">
              <span :class="typeBadge(a.type)">{{ alertTypeLabel(a.type) }}</span>
            </td>
            <td class="px-5 py-3 font-semibold text-slate-900 dark:text-slate-100">{{ a.score }}</td>
            <td class="px-5 py-3 text-slate-500 dark:text-slate-400 text-xs">{{ fmtDate(a.triggered_at) }}</td>
            <td class="px-5 py-3 text-right space-x-4">
              <button
                v-if="!a.acknowledged"
                @click="acknowledge(a.id)"
                :disabled="actingId === a.id"
                class="text-xs font-medium text-slate-500 hover:text-slate-800 dark:text-slate-400 dark:hover:text-slate-200 transition-colors disabled:opacity-50 disabled:pointer-events-none"
              >
                {{ $t('alerts.actions.acknowledge') }}
              </button>
              <button
                @click="resolve(a.id)"
                :disabled="actingId === a.id"
                class="text-xs font-medium text-rose-500 hover:text-rose-700 dark:hover:text-rose-400 transition-colors disabled:opacity-50 disabled:pointer-events-none"
              >
                {{ $t('alerts.actions.resolve') }}
              </button>
            </td>
          </tr>
        </tbody>
      </table>
    </div>

    <!-- Pagination -->
    <div v-if="filtered.length > pageSize" class="flex items-center justify-between">
      <p class="text-sm text-slate-500 dark:text-slate-400">
        {{ $t('pagination.showing') }} {{ (page - 1) * pageSize + 1 }} {{ $t('pagination.to') }} {{ Math.min(page * pageSize, filtered.length) }} {{ $t('pagination.of') }} {{ filtered.length }}
      </p>
      <div class="flex space-x-2">
        <button
          @click="page--"
          :disabled="page === 1"
          class="btn-secondary px-3 py-1 text-sm disabled:opacity-50 disabled:cursor-not-allowed"
        >
          {{ $t('pagination.prev') }}
        </button>
        <button
          @click="page++"
          :disabled="page * pageSize >= filtered.length"
          class="btn-secondary px-3 py-1 text-sm disabled:opacity-50 disabled:cursor-not-allowed"
        >
          {{ $t('pagination.next') }}
        </button>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, onMounted, onUnmounted, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../api'
import { useWsStore } from '../stores/ws'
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
const { t } = useI18n()
const actingId = ref<string | null>(null)

// Subscribe to new alert events from the shared WebSocket store.
function handleWsAlert(data: unknown) {
  const a = data as Alert
  if (!alerts.value.find(x => x.id === a.id)) {
    alerts.value.unshift(a)
    if (alerts.value.length > 500) {
      alerts.value = alerts.value.slice(0, 500)
    }
  }
}

function handleWsAlertResolved(data: unknown) {
  const resolved = data as { id: string }
  alerts.value = alerts.value.filter(a => a.id !== resolved.id)
}

wsStore.on('alert', handleWsAlert)
wsStore.on('alert_resolved', handleWsAlertResolved)
onUnmounted(() => {
  wsStore.off('alert', handleWsAlert)
  wsStore.off('alert_resolved', handleWsAlertResolved)
})

const enriched = computed(() =>
  alerts.value.map((a) => {
    const device = deviceMap.value.get(a.device_id)
    const student = device ? studentMap.value.get(device.student_id) : undefined
    return {
      ...a,
      device_name: device?.name ?? device?.udid ?? t('alerts.script.none'),
      student_id: student?.id ?? '',
      student_name: student ? (student.name && student.surname ? `${student.name} ${student.surname}` : student.name ?? student.surname ?? t('alerts.script.none')) : t('alerts.script.none'),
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

const page = ref(1)
const pageSize = 50

watch([search, filterType], () => {
  page.value = 1
})

const paged = computed(() => {
  const start = (page.value - 1) * pageSize
  return filtered.value.slice(start, start + pageSize)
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
    toast.add(e.response?.data?.detail ?? t('alerts.script.err_load'))
  } finally {
    loading.value = false
  }
}

async function acknowledge(id: string) {
  actingId.value = id
  try {
    await api.put(`/teacher/alerts/${id}`, { acknowledged: true })
    const a = alerts.value.find(a => a.id === id)
    if (a) a.acknowledged = true
  } catch (e: any) {
    toast.add(e.response?.data?.detail ?? t('alerts.script.err_ack'))
  } finally {
    actingId.value = null
  }
}

async function resolve(id: string) {
  if (!(await confirm.show(t('alerts.script.confirm_resolve')))) return
  actingId.value = id
  try {
    await api.put(`/teacher/alerts/${id}`, { resolved_at: new Date().toISOString() })
    alerts.value = alerts.value.filter(a => a.id !== id)
  } catch (e: any) {
    toast.add(e.response?.data?.detail ?? t('alerts.script.err_resolve'))
  } finally {
    actingId.value = null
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
    protection_degraded: 'badge-red',
  }
  return map[type] ?? 'badge-gray'
}

function alertTypeLabel(type: string): string {
  return t(`alerts.types.${type}`, type.replaceAll('_', ' '))
}

onMounted(() => {
  load()
})
</script>

<style scoped>
</style>
