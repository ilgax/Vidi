<template>
  <div class="space-y-4">
    <div class="flex items-center justify-between">
      <h2 class="text-lg font-semibold text-gray-900 dark:text-gray-100">Enrollment Tokens</h2>
      <button @click="showIssue = true" class="btn-primary">+ Issue token</button>
    </div>

    <div class="flex gap-2">
      <select v-model="filterStatus" class="input w-36">
        <option value="all">All</option>
        <option value="active">Active</option>
        <option value="used">Used</option>
        <option value="expired">Expired</option>
      </select>
      <input v-model="search" type="search" placeholder="Search student…" class="input w-52" />
    </div>

    <div v-if="loading" class="space-y-2 p-4">
      <div class="skeleton h-4 w-32 rounded"></div>
      <div v-for="i in 5" :key="i" class="skeleton h-12 w-full rounded"></div>
    </div>
    <div v-else-if="filtered.length === 0" class="text-sm text-gray-500 dark:text-gray-400">No tokens match.</div>

    <template v-else>
      <table class="w-full text-sm border border-gray-200 dark:border-gray-700 rounded bg-white dark:bg-gray-800">
        <thead class="bg-gray-50 dark:bg-gray-700 text-left text-xs text-gray-500 dark:text-gray-400 uppercase tracking-wide">
          <tr>
            <th class="px-4 py-2">Student</th>
            <th class="px-4 py-2">Token</th>
            <th class="px-4 py-2">Status</th>
            <th class="px-4 py-2">Expires</th>
            <th class="px-4 py-2"></th>
          </tr>
        </thead>
        <tbody class="divide-y divide-gray-100 dark:divide-gray-700">
          <tr v-for="t in paged" :key="t.id" :class="tokenStatus(t) === 'active' ? '' : 'opacity-50'">
            <td class="px-4 py-2">
              <RouterLink :to="`/students/${t.student_id}`" class="text-blue-600 dark:text-blue-400 hover:underline">
                {{ studentName(t.student_id) }}
              </RouterLink>
            </td>
            <td class="px-4 py-2 font-mono text-xs text-gray-600 dark:text-gray-300">{{ t.token }}</td>
            <td class="px-4 py-2">
              <span :class="statusBadge(tokenStatus(t))">{{ tokenStatus(t) }}</span>
            </td>
            <td class="px-4 py-2 text-xs text-gray-400 dark:text-gray-500">{{ fmtDate(t.expires_at) }}</td>
            <td class="px-4 py-2 text-right space-x-3">
              <button
                v-if="tokenStatus(t) === 'active'"
                @click="openQr(t)"
                class="text-xs text-blue-500 hover:text-blue-700 dark:hover:text-blue-400"
              >
                QR / Link
              </button>
              <button
                @click="deleteToken(t)"
                class="text-xs text-red-400 hover:text-red-600 dark:hover:text-red-300"
              >
                Delete
              </button>
            </td>
          </tr>
        </tbody>
      </table>

      <!-- Pagination -->
      <div v-if="filtered.length > PAGE_SIZE" class="flex items-center justify-between text-xs text-gray-400">
        <span>{{ page * PAGE_SIZE + 1 }}–{{ Math.min((page + 1) * PAGE_SIZE, filtered.length) }} of {{ filtered.length }}</span>
        <div class="flex gap-1">
          <button @click="page--" :disabled="page === 0" class="px-2 py-0.5 border border-gray-200 dark:border-gray-700 rounded hover:border-gray-400 disabled:opacity-30">Prev</button>
          <button @click="page++" :disabled="(page + 1) * PAGE_SIZE >= filtered.length" class="px-2 py-0.5 border border-gray-200 dark:border-gray-700 rounded hover:border-gray-400 disabled:opacity-30">Next</button>
        </div>
      </div>
    </template>

    <!-- Issue token modal -->
    <div v-if="showIssue" class="fixed inset-0 bg-black/40 flex items-center justify-center z-50">
      <div class="bg-white dark:bg-gray-800 rounded-lg border border-gray-200 dark:border-gray-700 p-6 w-full max-w-sm space-y-4">
        <h3 class="font-semibold text-gray-900 dark:text-gray-100">Issue enrollment token</h3>
        <div>
          <label class="block text-sm font-medium text-gray-700 dark:text-gray-300 mb-1">Student</label>
          <select v-model="issueStudentId" class="input">
            <option value="">— select —</option>
            <option v-for="s in students" :key="s.id" :value="s.id">{{ displayName(s) }}</option>
          </select>
        </div>
        <div>
          <label class="block text-sm font-medium text-gray-700 dark:text-gray-300 mb-1">Expires in (minutes)</label>
          <input v-model.number="issueExpiresIn" type="number" min="1" max="10080" class="input" />
        </div>
        <p v-if="issueError" class="text-sm text-red-600 dark:text-red-400">{{ issueError }}</p>
        <div class="flex justify-end gap-2">
          <button @click="showIssue = false; issueStudentId = ''; issueExpiresIn = 15; issueError = ''" class="btn-secondary">Cancel</button>
          <button @click="issueToken" :disabled="issuing || !issueStudentId" class="btn-primary">
            {{ issuing ? 'Issuing…' : 'Issue' }}
          </button>
        </div>
      </div>
    </div>

    <!-- QR / link modal -->
    <div v-if="qrToken" class="fixed inset-0 bg-black/40 flex items-center justify-center z-50">
      <div class="bg-white dark:bg-gray-800 rounded-lg border border-gray-200 dark:border-gray-700 p-6 w-full max-w-sm space-y-4">
        <div class="flex items-center justify-between">
          <h3 class="font-semibold text-gray-900 dark:text-gray-100">
            Token for {{ studentName(qrToken!.student_id) }}
          </h3>
          <button @click="qrToken = null" class="text-gray-400 hover:text-gray-600 dark:hover:text-gray-200 text-lg leading-none">✕</button>
        </div>
        <div class="flex justify-center">
          <canvas ref="qrCanvas" />
        </div>
        <div class="text-center space-y-1">
          <p class="font-mono text-sm text-gray-700 dark:text-gray-300">{{ qrToken!.token }}</p>
          <p class="text-xs text-gray-400 dark:text-gray-500">Expires {{ fmtDate(qrToken!.expires_at) }}</p>
        </div>
        <button
          @click="copyLink(qrToken!.token)"
          class="w-full btn-secondary text-xs"
        >
          {{ copied ? 'Copied!' : 'Copy enrollment link' }}
        </button>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, watch, nextTick, onMounted } from 'vue'
import QRCode from 'qrcode'
import api from '../api'
import { useToast } from '../composables/useToast'
import { useConfirm } from '../composables/useConfirm'

interface Token {
  id: string
  token: string
  student_id: string
  expires_at: string
  used_at: string | null
  device_id: string | null
}

interface Student {
  id: string
  name: string | null
  surname: string | null
}

const PAGE_SIZE = 10

const tokens = ref<Token[]>([])
const students = ref<Student[]>([])
const loading = ref(true)
const toast = useToast()
const confirm = useConfirm()
const search = ref('')
const filterStatus = ref<'all' | 'active' | 'used' | 'expired'>('all')
const page = ref(0)

const showIssue = ref(false)
const issueStudentId = ref('')
const issueExpiresIn = ref(15)
const issuing = ref(false)
const issueError = ref('')

const qrToken = ref<Token | null>(null)
const qrCanvas = ref<HTMLCanvasElement | null>(null)
const copied = ref(false)

watch([search, filterStatus], () => { page.value = 0 })

function displayName(s: Student): string {
  if (s.name && s.surname) return `${s.name} ${s.surname}`
  return s.name ?? s.surname ?? '(unnamed)'
}

function studentName(id: string): string {
  const s = students.value.find(s => s.id === id)
  return s ? displayName(s) : 'None'
}

function tokenStatus(t: Token): 'used' | 'expired' | 'active' {
  if (t.used_at) return 'used'
  if (new Date(t.expires_at) < new Date()) return 'expired'
  return 'active'
}

function statusBadge(s: string): string {
  if (s === 'active') return 'badge-green'
  if (s === 'used') return 'badge-blue'
  return 'badge-gray'
}

function fmtDate(iso: string): string {
  return new Date(iso).toLocaleString()
}

function profileUrl(token: string): string {
  return `${window.location.origin}/api/mdm/profile/${token}`
}

const filtered = computed(() => {
  const q = search.value.trim().toLowerCase()
  return tokens.value
    .filter(t => filterStatus.value === 'all' || tokenStatus(t) === filterStatus.value)
    .filter(t => !q || studentName(t.student_id).toLowerCase().includes(q))
    .sort((a, b) => new Date(b.expires_at).getTime() - new Date(a.expires_at).getTime())
})

const paged = computed(() => {
  const start = page.value * PAGE_SIZE
  return filtered.value.slice(start, start + PAGE_SIZE)
})

async function load() {
  loading.value = true
  try {
    const [tRes, sRes] = await Promise.all([
      api.get('/teacher/tokens'),
      api.get('/teacher/students'),
    ])
    tokens.value = tRes.data.data
    students.value = sRes.data.data
  } catch (e: any) {
    toast.add(e.response?.data?.detail ?? 'Failed to load tokens.')
  } finally {
    loading.value = false
  }
}

async function issueToken() {
  issuing.value = true
  issueError.value = ''
  try {
    await api.post('/teacher/tokens', {
      student_id: issueStudentId.value,
      expires_in_minutes: issueExpiresIn.value,
    })
    showIssue.value = false
    issueStudentId.value = ''
    issueExpiresIn.value = 15
    await load()
  } catch (e: any) {
    issueError.value = e.response?.data?.detail ?? 'Failed to issue token.'
  } finally {
    issuing.value = false
  }
}

async function deleteToken(t: Token) {
  if (!(await confirm.show(`Delete token for ${studentName(t.student_id)}?`))) return
  try {
    await api.delete(`/teacher/tokens/${t.id}`)
    await load()
  } catch (e: any) {
    toast.add(e.response?.data?.detail ?? 'Failed to delete token.')
  }
}

function openQr(t: Token) {
  qrToken.value = t
  copied.value = false
}

async function copyLink(token: string) {
  await navigator.clipboard.writeText(profileUrl(token))
  copied.value = true
  setTimeout(() => { copied.value = false }, 2000)
}

watch([qrToken, qrCanvas], async ([token, canvas]) => {
  if (!token || !canvas) return
  await nextTick()
  await QRCode.toCanvas(canvas, profileUrl(token.token), {width: 200, margin: 2})
})

onMounted(load)
</script>

<style scoped>
</style>
