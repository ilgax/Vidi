<template>
  <div class="space-y-6">
    <div class="flex flex-wrap items-center justify-between gap-4">
      <h2 class="text-xl font-semibold text-slate-900 dark:text-white tracking-tight">{{ $t('tokens.title') }}</h2>
      <button @click="showIssue = true" class="btn-primary whitespace-nowrap">{{ $t('tokens.issue_btn') }}</button>
    </div>

    <div class="bg-white dark:bg-slate-900 p-5 rounded-md border border-slate-200 dark:border-slate-800 shadow-sm flex flex-wrap gap-3">
      <select v-model="filterStatus" class="input w-40 shadow-sm">
        <option value="all">{{ $t('tokens.filter_all') }}</option>
        <option value="active">{{ $t('tokens.status.active') }}</option>
        <option value="used">{{ $t('tokens.status.used') }}</option>
        <option value="expired">{{ $t('tokens.status.expired') }}</option>
      </select>
      <input v-model="search" type="search" :placeholder="$t('tokens.search')" class="input w-full max-w-sm shadow-sm" />
    </div>

    <div v-if="loading" class="space-y-3">
      <div class="skeleton h-4 w-32 rounded-md"></div>
      <div v-for="i in 5" :key="i" class="skeleton h-12 w-full rounded-md shadow-sm"></div>
    </div>
    <div v-else-if="filtered.length === 0" class="text-sm text-slate-500 dark:text-slate-400 italic bg-white dark:bg-slate-900 p-6 rounded-md border border-slate-200 dark:border-slate-800 shadow-sm text-center">{{ $t('tokens.empty') }}</div>

    <template v-else>
      <div class="overflow-x-auto bg-white dark:bg-slate-900 border border-slate-200 dark:border-slate-800 rounded-md shadow-sm">
        <table class="w-full text-sm text-left">
          <thead class="bg-slate-50 dark:bg-slate-800/50 text-slate-500 dark:text-slate-400 text-xs uppercase tracking-wider font-semibold border-b border-slate-200 dark:border-slate-700/50">
            <tr>
              <th class="px-5 py-3">{{ $t('tokens.columns.student') }}</th>
              <th class="px-5 py-3">{{ $t('tokens.columns.code') }}</th>
              <th class="px-5 py-3 w-32">{{ $t('tokens.columns.status') }}</th>
              <th class="px-5 py-3">{{ $t('tokens.columns.expires') }}</th>
              <th class="px-5 py-3 text-right">{{ $t('tokens.columns.actions') }}</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-slate-100 dark:divide-slate-800/50">
            <tr v-for="t in paged" :key="t.id" 
                class="even:bg-slate-50/50 dark:even:bg-slate-800/20 hover:bg-slate-50 dark:hover:bg-slate-800/40 transition-colors"
                :class="tokenStatus(t) === 'active' ? '' : 'opacity-60 grayscale-[30%]'">
              <td class="px-5 py-3">
                <RouterLink :to="`/students/${t.student_id}`" class="font-medium text-blue-600 dark:text-blue-400 hover:text-blue-700 dark:hover:text-blue-300 transition-colors">
                  {{ studentName(t.student_id) }}
                </RouterLink>
              </td>
              <td class="px-5 py-3 font-mono text-xs font-medium text-slate-600 dark:text-slate-400">{{ t.token }}</td>
              <td class="px-5 py-3">
                <span :class="statusBadge(tokenStatus(t))">{{ $t(`tokens.status.${tokenStatus(t)}`) }}</span>
              </td>
              <td class="px-5 py-3 text-xs font-medium text-slate-500 dark:text-slate-400">{{ fmtDate(t.expires_at) }}</td>
              <td class="px-5 py-3 text-right space-x-4">
                <button
                  v-if="tokenStatus(t) === 'active'"
                  @click="openQr(t)"
                  class="text-xs font-medium text-blue-600 dark:text-blue-400 hover:text-blue-800 dark:hover:text-blue-300 transition-colors"
                >
                  {{ $t('btn.qr_link') }}
                </button>
                <button
                  @click="deleteToken(t)"
                  class="text-xs font-medium text-rose-500 hover:text-rose-700 dark:hover:text-rose-400 transition-colors"
                >
                  {{ $t('btn.delete') }}
                </button>
              </td>
            </tr>
          </tbody>
        </table>
      </div>

      <!-- Pagination -->
      <div v-if="filtered.length > PAGE_SIZE" class="flex items-center justify-between text-xs font-medium text-slate-500 dark:text-slate-400 px-1 pt-2">
        <span>{{ $t('tokens.pagination', { start: page * PAGE_SIZE + 1, end: Math.min((page + 1) * PAGE_SIZE, filtered.length), total: filtered.length }) }}</span>
        <div class="flex gap-2">
          <button @click="page--" :disabled="page === 0" class="px-3 py-1 bg-white dark:bg-slate-800 border border-slate-200 dark:border-slate-700 rounded shadow-sm hover:border-slate-300 dark:hover:border-slate-600 hover:bg-slate-50 dark:hover:bg-slate-700 transition-colors disabled:opacity-50 disabled:pointer-events-none text-slate-700 dark:text-slate-300">{{ $t('btn.previous') }}</button>
          <button @click="page++" :disabled="(page + 1) * PAGE_SIZE >= filtered.length" class="px-3 py-1 bg-white dark:bg-slate-800 border border-slate-200 dark:border-slate-700 rounded shadow-sm hover:border-slate-300 dark:hover:border-slate-600 hover:bg-slate-50 dark:hover:bg-slate-700 transition-colors disabled:opacity-50 disabled:pointer-events-none text-slate-700 dark:text-slate-300">{{ $t('btn.next') }}</button>
        </div>
      </div>
    </template>

    <!-- Issue token modal -->
    <div v-if="showIssue" class="fixed inset-0 bg-slate-900/50 backdrop-blur-sm flex items-center justify-center z-50 p-4">
      <div class="bg-white dark:bg-slate-900 rounded-lg border border-slate-200 dark:border-slate-800 shadow-xl p-6 w-full max-w-sm space-y-5">
        <h3 class="font-semibold text-lg text-slate-900 dark:text-white tracking-tight">{{ $t('tokens.modal.issue.title') }}</h3>
        <div class="space-y-4">
          <div>
            <label class="block text-xs font-semibold text-slate-500 dark:text-slate-400 uppercase tracking-wider mb-2">{{ $t('tokens.modal.issue.student') }}</label>
            <select v-model="issueStudentId" class="input shadow-sm">
              <option value="">{{ $t('tokens.modal.issue.select_student') }}</option>
              <option v-for="s in students" :key="s.id" :value="s.id">{{ displayName(s) }}</option>
            </select>
          </div>
          <div>
            <label class="block text-xs font-semibold text-slate-500 dark:text-slate-400 uppercase tracking-wider mb-2">{{ $t('tokens.modal.issue.expires_in') }}</label>
            <input v-model.number="issueExpiresIn" type="number" min="1" max="10080" class="input shadow-sm" />
          </div>
        </div>
        <p v-if="issueError" class="text-sm font-medium text-rose-600 dark:text-rose-400">{{ issueError }}</p>
        <div class="flex justify-end gap-3 pt-2">
          <button @click="showIssue = false; issueStudentId = ''; issueExpiresIn = 15; issueError = ''" class="btn-secondary">{{ $t('btn.cancel') }}</button>
          <button @click="issueToken" :disabled="issuing || !issueStudentId" class="btn-primary">
            {{ issuing ? $t('tokens.modal.issue.btn_issuing') : $t('tokens.modal.issue.btn_issue') }}
          </button>
        </div>
      </div>
    </div>

    <!-- QR / link modal -->
    <div v-if="qrToken" class="fixed inset-0 bg-slate-900/50 backdrop-blur-sm flex items-center justify-center z-50 p-4">
      <div class="bg-white dark:bg-slate-900 rounded-lg border border-slate-200 dark:border-slate-800 shadow-xl p-6 w-full max-w-sm space-y-5">
        <div class="flex items-center justify-between border-b border-slate-100 dark:border-slate-800 pb-3">
          <h3 class="font-semibold text-slate-900 dark:text-white tracking-tight">
            {{ $t('tokens.modal.qr.title', { name: studentName(qrToken!.student_id) }) }}
          </h3>
          <button @click="qrToken = null" class="text-slate-400 hover:text-slate-600 dark:hover:text-slate-200 transition-colors p-1" :title="$t('btn.close')">
            <svg xmlns="http://www.w3.org/2000/svg" class="h-5 w-5" fill="none" viewBox="0 0 24 24" stroke="currentColor"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M6 18L18 6M6 6l12 12" /></svg>
          </button>
        </div>
        <div class="flex justify-center bg-white p-4 rounded-md border border-slate-100 shadow-inner">
          <canvas ref="qrCanvas" class="max-w-full h-auto" />
        </div>
        <div class="text-center space-y-1.5 bg-slate-50 dark:bg-slate-800/50 p-3 rounded-md border border-slate-100 dark:border-slate-800">
          <p class="font-mono text-sm font-bold text-slate-700 dark:text-slate-300 tracking-wider">{{ qrToken!.token }}</p>
          <p class="text-[10px] font-semibold text-slate-500 uppercase tracking-wider">{{ $t('tokens.modal.qr.expires', { date: fmtDate(qrToken!.expires_at) }) }}</p>
        </div>
        <button
          @click="copyLink(qrToken!.token)"
          class="w-full btn-secondary py-2 font-medium"
        >
          {{ copied ? $t('tokens.modal.qr.copied') : $t('tokens.modal.qr.copy_link') }}
        </button>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, watch, nextTick, onMounted } from 'vue'
import QRCode from 'qrcode'
import { useI18n } from 'vue-i18n'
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
const { t } = useI18n()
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
  return s.name ?? s.surname ?? t('tokens.script.unnamed')
}

function studentName(id: string): string {
  const s = students.value.find(s => s.id === id)
  return s ? displayName(s) : t('tokens.script.none')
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
    toast.add(e.response?.data?.detail ?? t('tokens.script.err_load'))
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
    issueError.value = e.response?.data?.detail ?? t('tokens.script.err_issue')
  } finally {
    issuing.value = false
  }
}

async function deleteToken(token: Token) {
  if (!(await confirm.show(t('tokens.script.confirm_delete', { name: studentName(token.student_id) })))) return
  try {
    await api.delete(`/teacher/tokens/${token.id}`)
    await load()
  } catch (e: any) {
    toast.add(e.response?.data?.detail ?? t('tokens.script.err_delete'))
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
