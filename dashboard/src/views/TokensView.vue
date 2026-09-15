<template>
  <div class="space-y-6">
    <div class="flex flex-wrap items-center justify-between gap-4">
      <div><p class="eyebrow">{{ $t('console.connect_devices') }}</p><h2 class="page-title">{{ $t('tokens.title') }}</h2><p class="page-description">{{ $t('console.enrollment_description') }}</p></div>
      <button @click="showIssue = true" class="btn-primary whitespace-nowrap">{{ $t('tokens.issue_btn') }}</button>
    </div>

    <div class="filter-toolbar">
      <select :aria-label="$t('tokens.columns.status')" v-model="filterStatus" class="input w-40 shadow-sm">
        <option value="all">{{ $t('tokens.filter_all') }}</option>
        <option value="active">{{ $t('tokens.status.active') }}</option>
        <option value="used">{{ $t('tokens.status.used') }}</option>
        <option value="expired">{{ $t('tokens.status.expired') }}</option>
      </select>
      <input :aria-label="$t('tokens.search')" v-model="search" type="search" :placeholder="$t('tokens.search')" class="input w-full max-w-sm shadow-sm" />
    </div>

    <div v-if="loading" class="space-y-3">
      <div class="skeleton h-4 w-32 rounded-md"></div>
      <div v-for="i in 5" :key="i" class="skeleton h-12 w-full rounded-md shadow-sm"></div>
    </div>
    <div v-else-if="filtered.length === 0" class="text-sm text-slate-500 dark:text-slate-400 italic bg-white dark:bg-slate-900 p-6 rounded-md border border-slate-200 dark:border-slate-800 shadow-sm text-center">{{ $t('tokens.empty') }}</div>

    <template v-else>
      <div class="overflow-x-auto bg-white dark:bg-slate-900 border border-slate-200 dark:border-slate-800 rounded-md shadow-sm">
        <table class="w-full min-w-[760px] text-sm text-left">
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
              <td class="px-5 py-3 font-mono text-xs font-medium text-slate-600 dark:text-slate-400"><RouterLink :to="`/tokens/${t.id}`" class="text-blue-600 dark:text-blue-400 hover:underline">{{ t.token }}</RouterLink></td>
              <td class="px-5 py-3">
                <span :class="statusBadge(tokenStatus(t))">{{ $t(`tokens.status.${tokenStatus(t)}`) }}</span>
              </td>
              <td class="px-5 py-3 text-xs font-medium text-slate-500 dark:text-slate-400">{{ fmtDate(t.expires_at) }}</td>
              <td class="px-5 py-3 text-right space-x-4">
                <RouterLink
                  :to="`/tokens/${t.id}`"
                  class="text-xs font-medium text-blue-600 dark:text-blue-400 hover:text-blue-800 dark:hover:text-blue-300 transition-colors"
                >
                  {{ $t('tokens.detail.view') }}
                </RouterLink>
                <OverflowMenu :label="$t('refinement.actions_for', { name: studentName(t.student_id) })" :items="[{ id: 'delete', label: $t('btn.delete'), destructive: true }]" @select="deleteToken(t)" />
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

    <IssueTokenDialog :developer="auth.effectiveRole === 'dev'" v-if="showIssue" :students="students" @close="showIssue = false" />
  </div>
</template>

<script setup lang="ts">
import OverflowMenu from '../components/OverflowMenu.vue'
import { ref, computed, watch, onMounted } from 'vue'
import { useAuthStore } from '../stores/auth'
import IssueTokenDialog from '../components/IssueTokenDialog.vue'
import { tokenStatus, type EnrollmentToken as Token } from '../enrollmentToken'
import { useI18n } from 'vue-i18n'
import api from '../api'
import { useToast } from '../composables/useToast'
import { useConfirm } from '../composables/useConfirm'

interface Student {
  id: string
  name: string | null
  surname: string | null
}

const auth = useAuthStore()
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

watch([search, filterStatus], () => { page.value = 0 })

function displayName(s: Student): string {
  if (s.name && s.surname) return `${s.name} ${s.surname}`
  return s.name ?? s.surname ?? t('tokens.script.unnamed')
}

function studentName(id: string): string {
  const s = students.value.find(s => s.id === id)
  return s ? displayName(s) : t('tokens.script.none')
}

function statusBadge(s: string): string {
  if (s === 'active') return 'badge-green'
  if (s === 'used') return 'badge-blue'
  return 'badge-gray'
}

function fmtDate(iso: string): string {
  return new Date(iso).toLocaleString()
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
    toast.add(t('tokens.script.err_load'))
  } finally {
    loading.value = false
  }
}

async function deleteToken(token: Token) {
  if (!(await confirm.show(t('tokens.script.confirm_delete', { name: studentName(token.student_id) })))) return
  try {
    await api.delete(`/teacher/tokens/${token.id}`)
    await load()
  } catch (e: any) {
    toast.add(t('tokens.script.err_delete'))
  }
}

onMounted(load)
</script>

<style scoped>
</style>
