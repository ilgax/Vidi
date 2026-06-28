<template>
  <div class="space-y-6">
    <div class="flex flex-wrap items-center justify-between gap-4">
      <h2 class="text-xl font-semibold text-slate-900 dark:text-white tracking-tight">{{ $t('students.title') }}</h2>
      <button @click="showCreate = true" class="btn-primary whitespace-nowrap">{{ $t('students.btn.add') }}</button>
    </div>

    <div class="bg-white dark:bg-slate-900 p-5 rounded-md border border-slate-200 dark:border-slate-800 shadow-sm">
      <input
        v-model="search"
        type="search"
        :placeholder="$t('students.filter.search_placeholder')"
        class="input w-full max-w-md shadow-sm"
      />
    </div>

    <div v-if="loading" class="space-y-3">
      <div class="skeleton h-4 w-32 rounded-md"></div>
      <div v-for="i in 5" :key="i" class="skeleton h-12 w-full rounded-md shadow-sm"></div>
    </div>
    <div v-else-if="students.length === 0" class="text-sm text-slate-500 dark:text-slate-400 italic bg-white dark:bg-slate-900 p-6 rounded-md border border-slate-200 dark:border-slate-800 shadow-sm text-center">{{ $t('students.empty.no_students') }}</div>
    <div v-else-if="filtered.length === 0" class="text-sm text-slate-500 dark:text-slate-400 italic bg-white dark:bg-slate-900 p-6 rounded-md border border-slate-200 dark:border-slate-800 shadow-sm text-center">{{ $t('students.empty.no_match', { search }) }}</div>

    <template v-else>
      <div class="overflow-x-auto bg-white dark:bg-slate-900 border border-slate-200 dark:border-slate-800 rounded-md shadow-sm">
        <table class="w-full text-sm text-left">
          <thead class="bg-slate-50 dark:bg-slate-800/50 text-slate-500 dark:text-slate-400 text-xs uppercase tracking-wider font-semibold border-b border-slate-200 dark:border-slate-700/50">
            <tr>
              <th class="px-5 py-3">{{ $t('students.columns.name') }}</th>
              <th class="px-5 py-3 w-32">{{ $t('students.columns.status') }}</th>
              <th class="px-5 py-3 text-right w-24">{{ $t('students.columns.actions') }}</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-slate-100 dark:divide-slate-800/50">
            <tr v-for="s in paged" :key="s.id" class="even:bg-slate-50/50 dark:even:bg-slate-800/20 hover:bg-slate-50 dark:hover:bg-slate-800/40 transition-colors">
              <td class="px-5 py-3">
                <RouterLink :to="`/students/${s.id}`" class="font-medium text-blue-600 dark:text-blue-400 hover:text-blue-700 dark:hover:text-blue-300 transition-colors">
                  {{ displayName(s) }}
                </RouterLink>
              </td>
              <td class="px-5 py-3">
                <span :class="s.is_active ? 'badge-green' : 'badge-gray'">
                  {{ s.is_active ? $t('students.status.active') : $t('students.status.inactive') }}
                </span>
              </td>
              <td class="px-5 py-3 text-right">
                <button @click="deleteStudent(s.id)" :disabled="deleting === s.id" class="text-xs font-medium text-rose-500 hover:text-rose-700 dark:hover:text-rose-400 transition-colors disabled:opacity-50 disabled:pointer-events-none">
                  {{ $t('btn.delete') }}
                </button>
              </td>
            </tr>
          </tbody>
        </table>
      </div>

      <!-- Pagination -->
      <div v-if="filtered.length > PAGE_SIZE" class="flex items-center justify-between text-xs font-medium text-slate-500 dark:text-slate-400 px-1 pt-2">
        <span>{{ $t('home.live.showing', { start: page * PAGE_SIZE + 1, end: Math.min((page + 1) * PAGE_SIZE, filtered.length), total: filtered.length }) }}</span>
        <div class="flex gap-2">
          <button @click="page--" :disabled="page === 0" class="px-3 py-1 bg-white dark:bg-slate-800 border border-slate-200 dark:border-slate-700 rounded shadow-sm hover:border-slate-300 dark:hover:border-slate-600 hover:bg-slate-50 dark:hover:bg-slate-700 transition-colors disabled:opacity-50 disabled:pointer-events-none text-slate-700 dark:text-slate-300">{{ $t('btn.prev') }}</button>
          <button @click="page++" :disabled="(page + 1) * PAGE_SIZE >= filtered.length" class="px-3 py-1 bg-white dark:bg-slate-800 border border-slate-200 dark:border-slate-700 rounded shadow-sm hover:border-slate-300 dark:hover:border-slate-600 hover:bg-slate-50 dark:hover:bg-slate-700 transition-colors disabled:opacity-50 disabled:pointer-events-none text-slate-700 dark:text-slate-300">{{ $t('btn.next') }}</button>
        </div>
      </div>
    </template>

    <!-- Create modal -->
    <div v-if="showCreate" class="fixed inset-0 bg-slate-900/50 backdrop-blur-sm flex items-center justify-center z-50 p-4">
      <div class="bg-white dark:bg-slate-900 rounded-lg border border-slate-200 dark:border-slate-800 shadow-xl p-6 w-full max-w-sm space-y-5">
        <h3 class="font-semibold text-lg text-slate-900 dark:text-white tracking-tight">{{ $t('students.modal.title') }}</h3>
        <div class="grid grid-cols-2 gap-4">
          <div>
            <label class="block text-xs font-semibold text-slate-500 dark:text-slate-400 uppercase tracking-wider mb-2">{{ $t('students.modal.first_name') }}</label>
            <input v-model="newName" type="text" class="input shadow-sm" placeholder="John" />
          </div>
          <div>
            <label class="block text-xs font-semibold text-slate-500 dark:text-slate-400 uppercase tracking-wider mb-2">{{ $t('students.modal.last_name') }}</label>
            <input v-model="newSurname" type="text" class="input shadow-sm" placeholder="Doe" />
          </div>
        </div>
        <p v-if="createError" class="text-sm font-medium text-rose-600 dark:text-rose-400">{{ createError }}</p>
        <div class="flex justify-end gap-3 pt-2">
          <button @click="showCreate = false" class="btn-secondary">{{ $t('btn.cancel') }}</button>
          <button @click="createStudent" :disabled="creating" class="btn-primary">
            {{ creating ? $t('students.modal.btn_creating') : $t('students.modal.btn_create') }}
          </button>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, onMounted, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../api'
import { useToast } from '../composables/useToast'
import { useConfirm } from '../composables/useConfirm'

interface Student {
  id: string
  name: string | null
  surname: string | null
  is_active: boolean
}

const PAGE_SIZE = 15

const students = ref<Student[]>([])
const search = ref('')
const page = ref(0)
const toast = useToast()
const confirm = useConfirm()
const { t } = useI18n()
const filtered = computed(() => {
  const q = search.value.trim().toLowerCase()
  if (!q) return students.value
  return students.value.filter(s => displayName(s).toLowerCase().includes(q))
})
const paged = computed(() => {
  const start = page.value * PAGE_SIZE
  return filtered.value.slice(start, start + PAGE_SIZE)
})

watch(search, () => { page.value = 0 })

function displayName(s: Student): string {
  if (s.name && s.surname) return `${s.name} ${s.surname}`
  if (s.name) return s.name
  if (s.surname) return s.surname
  return t('students.script.unnamed')
}
const loading = ref(true)

const showCreate = ref(false)
const newName = ref('')
const newSurname = ref('')
const creating = ref(false)
const createError = ref('')
const deleting = ref<string | null>(null)

async function load() {
  loading.value = true
  try {
    const { data } = await api.get('/teacher/students')
    students.value = data.data
  } catch (e: any) {
    toast.add(e.response?.data?.detail ?? t('students.script.err_load'))
  } finally {
    loading.value = false
  }
}

async function createStudent() {
  creating.value = true
  createError.value = ''
  try {
    await api.post('/teacher/students', {
      role: 'student',
      name: newName.value || null,
      surname: newSurname.value || null,
    })
    showCreate.value = false
    newName.value = ''
    newSurname.value = ''
    await load()
  } catch (e: any) {
    createError.value = e.response?.data?.detail ?? t('students.script.err_create')
  } finally {
    creating.value = false
  }
}

async function deleteStudent(id: string) {
  if (!(await confirm.show(t('students.script.confirm_delete')))) return
  deleting.value = id
  try {
    await api.delete(`/teacher/students/${id}`)
    await load()
  } catch (e: any) {
    toast.add(e.response?.data?.detail ?? t('students.script.err_delete'))
  } finally {
    deleting.value = null
  }
}

onMounted(load)
</script>

<style scoped>
</style>
