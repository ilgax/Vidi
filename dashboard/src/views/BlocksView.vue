<template>
  <div class="space-y-6">
    <h2 class="text-xl font-semibold text-slate-900 dark:text-white tracking-tight">{{ $t('blocks.title') }}</h2>

    <div class="space-y-3 bg-white dark:bg-slate-900 p-5 rounded-md border border-slate-200 dark:border-slate-800 shadow-sm">
      <div class="flex flex-wrap gap-3">
        <input
          v-model="newDomain"
          type="text"
          maxlength="255"
          :placeholder="$t('blocks.filter.domain_placeholder')"
          class="input flex-1 shadow-sm"
          @keydown.enter="addBlock"
        />
        <select v-model="newStudentId" class="input w-48 shadow-sm">
          <option value="">{{ $t('blocks.filter.all_students') }}</option>
          <option v-for="s in students" :key="s.id" :value="s.id">{{ truncate(studentName(s), 22) }}</option>
        </select>
        <button @click="addBlock" :disabled="!newDomain || adding" class="btn-primary whitespace-nowrap">
          {{ adding ? $t('blocks.btn.adding') : $t('blocks.btn.block') }}
        </button>
      </div>
      <p v-if="addError" class="text-sm font-medium text-rose-600 dark:text-rose-400">{{ addError }}</p>
    </div>

    <div v-if="loading" class="space-y-3">
      <div class="skeleton h-12 w-64 rounded-md"></div>
      <div v-for="i in 3" :key="i" class="skeleton h-12 w-full rounded-md shadow-sm"></div>
    </div>
    <div v-else-if="blocks.length === 0" class="text-sm text-slate-500 dark:text-slate-400 italic bg-white dark:bg-slate-900 p-6 rounded-md border border-slate-200 dark:border-slate-800 shadow-sm text-center">{{ $t('blocks.empty') }}</div>

    <div v-else class="overflow-x-auto bg-white dark:bg-slate-900 border border-slate-200 dark:border-slate-800 rounded-md shadow-sm">
      <table class="w-full text-sm text-left">
        <thead class="bg-slate-50 dark:bg-slate-800/50 text-slate-500 dark:text-slate-400 text-xs uppercase tracking-wider font-semibold border-b border-slate-200 dark:border-slate-700/50">
          <tr>
            <th class="px-5 py-3">{{ $t('blocks.columns.domain') }}</th>
            <th class="px-5 py-3">{{ $t('blocks.columns.scope') }}</th>
            <th class="px-5 py-3">{{ $t('blocks.columns.created') }}</th>
            <th class="px-5 py-3 text-right">{{ $t('blocks.columns.actions') }}</th>
          </tr>
        </thead>
        <tbody class="divide-y divide-slate-100 dark:divide-slate-800/50">
          <tr v-for="b in paged" :key="b.id" class="even:bg-slate-50/50 dark:even:bg-slate-800/20 hover:bg-slate-50 dark:hover:bg-slate-800/40 transition-colors">
            <td class="px-5 py-3 font-medium text-slate-700 dark:text-slate-300">{{ b.domain }}</td>
            <td class="px-5 py-3 text-slate-500 dark:text-slate-400 text-xs">
              <span v-if="!b.student_id" class="inline-flex items-center px-2 py-0.5 rounded text-[10px] font-medium bg-slate-100 text-slate-700 dark:bg-slate-800 dark:text-slate-300 border border-slate-200 dark:border-slate-700">{{ $t('blocks.scope.all') }}</span>
              <span v-else>{{ studentNameById(b.student_id) ?? $t('blocks.scope.per_student') }}</span>
            </td>
            <td class="px-5 py-3 text-slate-500 dark:text-slate-400 text-xs">{{ fmtDate(b.created_at) }}</td>
            <td class="px-5 py-3 text-right">
              <button @click="deleteBlock(b.id)" class="text-xs font-medium text-rose-500 hover:text-rose-700 dark:hover:text-rose-400 transition-colors">
                {{ $t('btn.delete') }}
              </button>
            </td>
          </tr>
        </tbody>
      </table>
    </div>

    <!-- Pagination -->
    <div v-if="blocks.length > pageSize" class="flex items-center justify-between">
      <p class="text-sm text-slate-500 dark:text-slate-400">
        {{ $t('pagination.showing') }} {{ (page - 1) * pageSize + 1 }} {{ $t('pagination.to') }} {{ Math.min(page * pageSize, blocks.length) }} {{ $t('pagination.of') }} {{ blocks.length }}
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
          :disabled="page * pageSize >= blocks.length"
          class="btn-secondary px-3 py-1 text-sm disabled:opacity-50 disabled:cursor-not-allowed"
        >
          {{ $t('pagination.next') }}
        </button>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../api'
import { useToast } from '../composables/useToast'
import { useConfirm } from '../composables/useConfirm'

interface BlockRule {
  id: string
  domain: string
  student_id: string | null
  created_at: string
}
interface Student {
  id: string
  name: string | null
  surname: string | null
}

const blocks = ref<BlockRule[]>([])
const students = ref<Student[]>([])
const loading = ref(true)
const newDomain = ref('')
const newStudentId = ref('')
const adding = ref(false)
const addError = ref('')
const toast = useToast()
const confirm = useConfirm()
const { t } = useI18n()

const page = ref(1)
const pageSize = 50

const paged = computed(() => {
  const start = (page.value - 1) * pageSize
  return blocks.value.slice(start, start + pageSize)
})

async function load() {
  loading.value = true
  try {
    const [bRes, sRes] = await Promise.all([
      api.get('/teacher/blocks'),
      api.get('/teacher/students'),
    ])
    blocks.value = bRes.data.data
    students.value = sRes.data.data
  } catch (e: any) {
    toast.add(e.response?.data?.detail ?? t('blocks.script.err_load'))
  } finally {
    loading.value = false
  }
}

function studentName(student: Student): string {
  const fullName = [student.name, student.surname].filter(Boolean).join(' ')
  return fullName || student.id
}

function studentNameById(id: string): string | null {
  const student = students.value.find(s => s.id === id)
  return student ? studentName(student) : null
}

async function addBlock() {
  if (!newDomain.value) return
  adding.value = true
  addError.value = ''
  try {
    const payload: { domain: string; student_id?: string } = { domain: newDomain.value }
    if (newStudentId.value) payload.student_id = newStudentId.value
    await api.post('/teacher/blocks', payload)
    newDomain.value = ''
    newStudentId.value = ''
    await load()
  } catch (e: any) {
    addError.value = e.response?.data?.detail ?? t('blocks.script.err_add')
  } finally {
    adding.value = false
  }
}

async function deleteBlock(id: string) {
  if (!(await confirm.show(t('blocks.script.confirm_remove')))) return
  try {
    await api.delete(`/teacher/blocks/${id}`)
    await load()
  } catch (e: any) {
    toast.add(e.response?.data?.detail ?? t('blocks.script.err_remove'))
  }
}

function fmtDate(iso: string): string {
  return new Date(iso).toLocaleString()
}

function truncate(s: string, max: number): string {
  return s.length > max ? s.substring(0, max) + '\u2026' : s
}

onMounted(load)
</script>
