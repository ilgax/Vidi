<template>
  <div class="space-y-6">
    <div class="flex flex-wrap items-center justify-between gap-4">
      <div><h2 class="page-title">{{ $t('tokens.title') }}</h2></div>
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
    <div v-else-if="filtered.length === 0" class="text-sm text-slate-500 dark:text-slate-400 bg-white dark:bg-slate-900 p-10 rounded-xl border border-slate-200 dark:border-slate-800 shadow-sm text-center">{{ $t('tokens.empty') }}</div>

    <template v-else>
      <div class="overflow-x-auto bg-white dark:bg-slate-900 border border-slate-200 dark:border-slate-800 rounded-xl shadow-sm">
        <table class="w-full min-w-[760px] text-sm text-left">
          <thead class="bg-slate-50 dark:bg-slate-800/50 text-slate-500 dark:text-slate-400 text-xs uppercase tracking-wider font-semibold border-b border-slate-200 dark:border-slate-700/50">
            <tr>
              <th class="px-6 py-4">{{ $t('tokens.columns.student') }}</th>
              <th class="px-6 py-4">{{ $t('tokens.columns.code') }}</th>
              <th class="px-6 py-4 w-32">{{ $t('tokens.columns.status') }}</th>
              <th class="px-6 py-4">{{ $t('tokens.columns.expires') }}</th>
              <th class="px-6 py-4 text-right"><span class="sr-only">{{ $t('tokens.columns.actions') }}</span></th>
            </tr>
          </thead>
          <tbody class="divide-y divide-slate-100 dark:divide-slate-800/50">
            <tr v-for="t in paged" :key="t.id" 
                class=" hover:bg-slate-50 dark:hover:bg-slate-800/40 transition-colors"
                :class="tokenStatus(t) === 'active' ? '' : 'text-slate-500 [&_a]:text-slate-500'">
              <td class="px-6 py-4">
                <RouterLink :to="`/students/${t.student_id}`" class="student-name-link">
                  {{ studentName(t.student_id) }}
                </RouterLink>
              </td>
              <td class="px-6 py-4 font-mono text-sm tracking-wide text-slate-600 dark:text-slate-400"><RouterLink :to="`/tokens/${t.id}`" class="hover:text-brand-700 hover:underline dark:hover:text-brand-200">{{ t.token }}</RouterLink></td>
              <td class="px-6 py-4">
                <span :class="statusBadge(tokenStatus(t))">{{ $t(`tokens.status.${tokenStatus(t)}`) }}</span>
              </td>
              <td class="px-6 py-4 text-slate-500 dark:text-slate-400">{{ fmtDate(t.expires_at) }}</td>
              <td class="px-6 py-4 text-right space-x-4">
                <RouterLink
                  :to="`/tokens/${t.id}`"
                  class="text-action"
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
      <div v-if="filtered.length > PAGE_SIZE" class="flex items-center justify-between text-sm text-slate-500 dark:text-slate-400 px-1 pt-2">
        <span>{{ $t('tokens.pagination', { start: page * PAGE_SIZE + 1, end: Math.min((page + 1) * PAGE_SIZE, filtered.length), total: filtered.length }) }}</span>
        <div class="flex gap-2">
          <button @click="page--" :disabled="page === 0" class="btn-secondary">{{ $t('btn.previous') }}</button>
          <button @click="page++" :disabled="(page + 1) * PAGE_SIZE >= filtered.length" class="btn-secondary">{{ $t('btn.next') }}</button>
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
  return new Date(iso).toLocaleString(undefined, {dateStyle: 'medium', timeStyle: 'short'})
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
