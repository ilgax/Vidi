<template>
  <div class="space-y-6">
    <!-- Breadcrumbs -->
    <div class="flex items-center gap-2">
      <RouterLink to="/students" class="text-sm text-gray-500 dark:text-gray-400 hover:text-gray-700 dark:hover:text-gray-200">← Students</RouterLink>
      <span class="text-gray-300 dark:text-gray-600">/</span>
      <RouterLink
        v-if="device"
        :to="`/students/${device.student_id}`"
        class="text-sm text-gray-500 dark:text-gray-400 hover:text-gray-700 dark:hover:text-gray-200"
      >{{ studentEmail }}</RouterLink>
      <span class="text-gray-300 dark:text-gray-600">/</span>
      <span class="text-sm text-gray-900 dark:text-gray-100">{{ device?.name ?? id }}</span>
    </div>

    <!-- Skeleton loading -->
    <template v-if="loading">
      <div class="bg-white dark:bg-gray-800 border border-gray-200 dark:border-gray-700 rounded p-4 space-y-3">
        <div class="skeleton h-4 w-16"></div>
        <div class="grid grid-cols-2 gap-x-6 gap-y-2">
          <div v-for="i in 8" :key="i" class="space-y-1">
            <div class="skeleton h-3 w-12"></div>
            <div class="skeleton h-4 w-24"></div>
          </div>
        </div>
      </div>
    </template>

    <template v-else-if="device">
      <!-- Device info -->
      <section class="bg-white dark:bg-gray-800 border border-gray-200 dark:border-gray-700 rounded p-4 space-y-3">
        <div class="flex items-center justify-between">
          <h3 class="text-sm font-semibold text-gray-700 dark:text-gray-300 uppercase tracking-wide">Device</h3>
          <span :class="statusBadge(device.status)">{{ device.status }}</span>
        </div>
        <dl class="grid grid-cols-2 gap-x-6 gap-y-2 text-sm">
          <div>
            <dt class="text-xs text-gray-500 dark:text-gray-400">Name</dt>
            <dd class="text-gray-900 dark:text-gray-100">{{ device.name ?? 'None' }}</dd>
          </div>
          <div>
            <dt class="text-xs text-gray-500 dark:text-gray-400">Platform</dt>
            <dd class="text-gray-900 dark:text-gray-100 capitalize">{{ device.platform }}</dd>
          </div>
          <div>
            <dt class="text-xs text-gray-500 dark:text-gray-400">Model</dt>
            <dd class="text-gray-900 dark:text-gray-100">{{ device.model ?? 'None' }}</dd>
          </div>
          <div>
            <dt class="text-xs text-gray-500 dark:text-gray-400">OS version</dt>
            <dd class="text-gray-900 dark:text-gray-100">{{ device.os_version ?? 'None' }}</dd>
          </div>
          <div>
            <dt class="text-xs text-gray-500 dark:text-gray-400">UDID</dt>
            <dd class="font-mono text-xs text-gray-700 dark:text-gray-300 break-all">{{ device.udid }}</dd>
          </div>
          <div>
            <dt class="text-xs text-gray-500 dark:text-gray-400">Enrolled</dt>
            <dd class="text-gray-900 dark:text-gray-100">{{ fmtDate(device.enrolled_at) }}</dd>
          </div>
          <div>
            <dt class="text-xs text-gray-500 dark:text-gray-400">Last check-in</dt>
            <dd class="text-gray-900 dark:text-gray-100">{{ device.last_checkin ? fmtDate(device.last_checkin) : 'None' }}</dd>
          </div>
          <div>
            <dt class="text-xs text-gray-500 dark:text-gray-400">Grace period</dt>
            <dd class="flex items-center gap-2">
              <template v-if="editingGrace">
                <input
                  v-model.number="graceDraft"
                  type="number"
                  min="1"
                  max="1440"
                  class="w-20 border border-gray-300 dark:border-gray-600 rounded px-2 py-0.5 text-sm bg-white dark:bg-gray-700 text-gray-900 dark:text-gray-100 focus:outline-none focus:ring-2 focus:ring-gray-400"
                />
                <span class="text-sm text-gray-500 dark:text-gray-400">min</span>
                <button @click="saveGrace" :disabled="savingGrace" class="text-xs text-blue-600 dark:text-blue-400 hover:underline disabled:opacity-50">
                  {{ savingGrace ? '…' : 'Save' }}
                </button>
                <button @click="editingGrace = false" class="text-xs text-gray-500 dark:text-gray-400 hover:underline">Cancel</button>
              </template>
              <template v-else>
                <span class="text-gray-900 dark:text-gray-100">{{ device.grace_period_mins }} min</span>
                <button @click="startEditGrace" class="text-xs text-gray-400 dark:text-gray-500 hover:text-gray-700 dark:hover:text-gray-300 underline">Edit</button>
              </template>
            </dd>
          </div>
          <div>
            <dt class="text-xs text-gray-500 dark:text-gray-400">Last IP</dt>
            <dd class="font-mono text-xs text-gray-700 dark:text-gray-300">{{ device.last_ip ?? 'None' }}</dd>
          </div>
          <div>
            <dt class="text-xs text-gray-500 dark:text-gray-400">IP type</dt>
            <dd class="text-gray-900 dark:text-gray-100">{{ device.last_ip_type ?? 'None' }}</dd>
          </div>
          <div>
            <dt class="text-xs text-gray-500 dark:text-gray-400">ASN</dt>
            <dd class="font-mono text-xs text-gray-700 dark:text-gray-300">{{ device.last_asn ?? 'None' }}</dd>
          </div>
          <div class="col-span-2 pt-2 border-t border-gray-100 dark:border-gray-700 mt-2">
            <dt class="text-xs font-semibold text-gray-600 dark:text-gray-400 uppercase tracking-tight mb-2">Remote Management</dt>
            <dd class="flex items-center gap-3">
              <template v-if="device.locked_until && isCurrentlyLocked(device.locked_until)">
                <div class="flex-1 text-sm text-red-600 dark:text-red-400 flex items-center gap-1.5">
                  <svg xmlns="http://www.w3.org/2000/svg" class="h-4 w-4" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                    <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M12 15v2m-6 4h12a2 2 0 002-2v-6a2 2 0 00-2-2H6a2 2 0 00-2 2v6a2 2 0 002 2zm10-10V7a4 4 0 00-8 0v4h8z" />
                  </svg>
                  Locked until {{ fmtDate(device.locked_until) }}
                </div>
                <button
                  @click="unlockDevice"
                  :disabled="locking"
                  class="btn-secondary text-xs px-3 py-1"
                >{{ locking ? '…' : 'Unlock Now' }}</button>
              </template>
              <template v-else>
                <select
                  v-model="lockDuration"
                  class="text-sm border border-gray-300 dark:border-gray-600 rounded bg-white dark:bg-gray-700 text-gray-900 dark:text-gray-100 px-2 py-1"
                >
                  <option :value="0">Until unlocked</option>
                  <option :value="15">15 minutes</option>
                  <option :value="30">30 minutes</option>
                  <option :value="60">1 hour</option>
                  <option :value="120">2 hours</option>
                  <option :value="240">4 hours</option>
                </select>
                <input
                  v-model="lockMessage"
                  placeholder="Lock message..."
                  class="flex-1 text-sm border border-gray-300 dark:border-gray-600 rounded bg-white dark:bg-gray-700 text-gray-900 dark:text-gray-100 px-2 py-1"
                />
                <input
                  v-model="lockImageUrl"
                  placeholder="Image URL..."
                  class="flex-1 text-sm border border-gray-300 dark:border-gray-600 rounded bg-white dark:bg-gray-700 text-gray-900 dark:text-gray-100 px-2 py-1"
                />
                <button
                  @click="triggerFileUpload"
                  class="text-gray-500 hover:text-gray-700 dark:text-gray-400 dark:hover:text-gray-200"
                  title="Upload image"
                >
                  <svg xmlns="http://www.w3.org/2000/svg" class="h-5 w-5" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                    <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M4 16v1a3 3 0 003 3h10a3 3 0 003-3v-1m-4-8l-4-4m0 0L8 8m4-4v12" />
                  </svg>
                </button>
                <input type="file" ref="fileInput" class="hidden" accept="image/*" @change="handleFileUpload" />
                <button
                  @click="lockDevice"
                  :disabled="locking"
                  class="btn-primary bg-red-600 hover:bg-red-700 border-red-700 text-xs px-4 py-1"
                >{{ locking ? '…' : 'Lock Device' }}</button>
              </template>
            </dd>
          </div>
        </dl>
      </section>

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
          >Acknowledge</button>
        </div>
      </section>

      <!-- DNS stats -->
      <section v-if="dnsStats" class="space-y-3">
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
            <p class="text-2xl font-semibold text-gray-900 dark:text-gray-100">{{ blockRate }}%</p>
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
              </td>
              <td class="px-4 py-2 text-gray-500 dark:text-gray-400 text-xs">{{ fmtDate(l.queried_at) }}</td>
            </tr>
          </tbody>
        </table>
        <button
          v-if="dnsCursor !== null"
          @click="loadMoreDns"
          class="text-xs text-blue-600 dark:text-blue-400 hover:underline"
        >Load more</button>
      </section>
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

const route = useRoute()
const id = route.params.id as string
const toast = useToast()
const confirm = useConfirm()

interface Device {
  id: string; student_id: string; udid: string; platform: string
  name: string | null; model: string | null; os_version: string | null
  last_checkin: string | null; last_ip: string | null; last_asn: string | null
  last_ip_type: string | null; grace_period_mins: number; status: string; enrolled_at: string
  locked_until: string | null
}
interface Alert { id: string; deviceId: string; type: string; score: number }
interface DNSLog { id: number; domain: string; blocked: boolean; queried_at: string }
interface DomainStat { domain: string; count: number; blocked_count: number }
interface DNSStats { total: number; blocked: number; top_domains: DomainStat[] }

const DNS_PAGE = 100

const loading = ref(true)
const device = ref<Device | null>(null)
const dnsStats = ref<DNSStats | null>(null)
const editingGrace = ref(false)
const graceDraft = ref(0)
const savingGrace = ref(false)
const studentEmail = ref('')
const alerts = ref<Alert[]>([])
const dnsLogs = ref<DNSLog[]>([])
const dnsCursor = ref<number | null>(null)

const locking = ref(false)
const lockDuration = ref(0)
const lockMessage = ref('')
const lockImageUrl = ref('')
const fileInput = ref<HTMLInputElement | null>(null)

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
  dnsBuffer.length = 0
  dnsRaf = null
  wsStore.pendingCount = 0
}

// Subscribe to device-specific DNS and alert events from the shared WebSocket store.
function handleWsDns(data: unknown) {
  const log = data as DNSLog & { device_id: string }
  if (log.device_id === id) {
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
  const a = data as Alert & { deviceId: string }
  if (a.deviceId === id && !alerts.value.find(x => x.id === a.id)) {
    alerts.value.unshift(a)
  }
}

wsStore.on('dns_log', handleWsDns)
wsStore.on('alert', handleWsAlert)
onUnmounted(() => {
  wsStore.off('dns_log', handleWsDns)
  wsStore.off('alert', handleWsAlert)
})

const isCurrentlyLocked = (iso: string | null) => {
  if (!iso) return false
  const dt = new Date(iso)
  return dt > new Date()
}

async function lockDevice() {
  if (!device.value) return
  if (!(await confirm.show('Lock this device?', 'Lock'))) return
  locking.value = true
  try {
    const { data } = await api.post(`/teacher/devices/${id}/lock`, { 
      duration_mins: lockDuration.value || null,
      message: lockMessage.value || null,
      image_url: lockImageUrl.value || null
    })
    device.value.locked_until = data.data.locked_until
    lockMessage.value = ''
    lockImageUrl.value = ''
    toast.add('Device locked.', 'success')
  } catch (e: any) {
    toast.add(e.response?.data?.detail ?? 'Failed to lock device.')
  } finally {
    locking.value = false
  }
}

async function handleFileUpload(event: Event) {
  const file = (event.target as HTMLInputElement).files?.[0]
  if (!file) return

  const formData = new FormData()
  formData.append('file', file)

  locking.value = true
  try {
    const { data } = await api.post('/teacher/lock-image', formData, {
      headers: { 'Content-Type': 'multipart/form-data' }
    })
    lockImageUrl.value = data.data
  } catch (e: any) {
    toast.add(e.response?.data?.detail ?? 'Failed to upload image.')
  } finally {
    locking.value = false
  }
}

function triggerFileUpload() {
  fileInput.value?.click()
}

async function unlockDevice() {
  if (!device.value) return
  if (!(await confirm.show('Unlock this device?', 'Unlock'))) return
  locking.value = true
  try {
    const { data } = await api.post(`/teacher/devices/${id}/unlock`)
    device.value.locked_until = data.data.locked_until
    toast.add('Device unlocked.', 'success')
  } catch (e: any) {
    toast.add(e.response?.data?.detail ?? 'Failed to unlock device.')
  } finally {
    locking.value = false
  }
}

const blockRate = computed(() => {
  if (!dnsStats.value || dnsStats.value.total === 0) return '0'
  return ((dnsStats.value.blocked / dnsStats.value.total) * 100).toFixed(1)
})

async function load() {
  loading.value = true
  try {
    const [devRes, alertRes, statsRes] = await Promise.all([
      api.get(`/teacher/devices/${id}`),
      api.get('/teacher/alerts'),
      api.get(`/teacher/dns-stats?device_id=${id}`),
    ])

    device.value = devRes.data.data as Device
    dnsStats.value = statsRes.data.data as DNSStats

    const sRes = await api.get(`/teacher/students/${device.value.student_id}`)
    studentEmail.value = sRes.data.data.email

    alerts.value = (alertRes.data.data as Alert[]).filter(a => a.deviceId === id)

    const { items, next_cursor } = await fetchDnsPage(null)
    dnsLogs.value = items
    dnsCursor.value = next_cursor
  } catch (e: any) {
    toast.add(e.response?.data?.detail ?? 'Failed to load device data.')
  } finally {
    loading.value = false
  }
}

async function fetchDnsPage(cursor: number | null): Promise<{ items: DNSLog[]; next_cursor: number | null }> {
  const params = new URLSearchParams({ device_id: id, limit: String(DNS_PAGE) })
  if (cursor !== null) params.set('before', String(cursor))
  const { data } = await api.get(`/teacher/dns-logs?${params}`)
  const page = data.data
  return { items: page.items as DNSLog[], next_cursor: page.next_cursor as number | null }
}

function startEditGrace() {
  graceDraft.value = device.value!.grace_period_mins
  editingGrace.value = true
}

async function saveGrace() {
  if (!device.value || graceDraft.value < 1) return
  savingGrace.value = true
  try {
    const { data } = await api.put(`/teacher/devices/${id}`, { grace_period_mins: graceDraft.value })
    device.value.grace_period_mins = data.data.grace_period_mins
    editingGrace.value = false
  } catch (e: any) {
    toast.add(e.response?.data?.detail ?? 'Failed to update grace period.')
  } finally {
    savingGrace.value = false
  }
}

async function loadMoreDns() {
  if (!dnsCursor.value) return
  try {
    const { items, next_cursor } = await fetchDnsPage(dnsCursor.value)
    dnsLogs.value = [...dnsLogs.value, ...items]
    dnsCursor.value = next_cursor
  } catch (e: any) {
    toast.add('Failed to load more DNS logs.')
  }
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
