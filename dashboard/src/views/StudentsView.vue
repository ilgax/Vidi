<template>
  <div class="space-y-4">
    <div class="flex items-center justify-between">
      <h2 class="text-lg font-semibold text-gray-900 dark:text-gray-100">Students</h2>
      <button @click="showCreate = true" class="btn-primary">+ Add student</button>
    </div>

    <input
      v-model="search"
      type="search"
      placeholder="Search students…"
      class="input w-64"
    />

    <div v-if="loading" class="space-y-2 p-4">
      <div class="skeleton h-4 w-32 rounded"></div>
      <div v-for="i in 5" :key="i" class="skeleton h-8 w-full rounded"></div>
    </div>
    <div v-else-if="students.length === 0" class="text-sm text-gray-500 dark:text-gray-400">No students yet.</div>
    <div v-else-if="filtered.length === 0" class="text-sm text-gray-500 dark:text-gray-400">No students match "{{ search }}".</div>

    <template v-else>
      <table class="w-full text-sm border border-gray-200 dark:border-gray-700 rounded bg-white dark:bg-gray-800">
        <thead class="bg-gray-50 dark:bg-gray-700 text-left text-xs text-gray-500 dark:text-gray-400 uppercase tracking-wide">
          <tr>
            <th class="px-4 py-2">Name</th>
            <th class="px-4 py-2">Active</th>
            <th class="px-4 py-2"></th>
          </tr>
        </thead>
        <tbody class="divide-y divide-gray-100 dark:divide-gray-700">
          <tr v-for="s in paged" :key="s.id" class="hover:bg-gray-50 dark:hover:bg-gray-700">
            <td class="px-4 py-2">
              <RouterLink :to="`/students/${s.id}`" class="text-blue-600 dark:text-blue-400 hover:underline">
                {{ displayName(s) }}
              </RouterLink>
            </td>
            <td class="px-4 py-2">
              <span :class="s.is_active ? 'badge-green' : 'badge-gray'">
                {{ s.is_active ? 'Active' : 'Inactive' }}
              </span>
            </td>
            <td class="px-4 py-2 text-right">
              <button @click="deleteStudent(s.id)" class="text-red-500 hover:text-red-700 dark:hover:text-red-400 text-xs">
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

    <!-- Create modal -->
    <div v-if="showCreate" class="fixed inset-0 bg-black/40 flex items-center justify-center z-50">
      <div class="bg-white dark:bg-gray-800 rounded-lg border border-gray-200 dark:border-gray-700 p-6 w-full max-w-sm space-y-4">
        <h3 class="font-semibold text-gray-900 dark:text-gray-100">New student</h3>
        <div class="grid grid-cols-2 gap-3">
          <div>
            <label class="block text-sm font-medium text-gray-700 dark:text-gray-300 mb-1">Name</label>
            <input v-model="newName" type="text" class="input" />
          </div>
          <div>
            <label class="block text-sm font-medium text-gray-700 dark:text-gray-300 mb-1">Surname</label>
            <input v-model="newSurname" type="text" class="input" />
          </div>
        </div>
        <p v-if="createError" class="text-sm text-red-600 dark:text-red-400">{{ createError }}</p>
        <div class="flex justify-end gap-2">
          <button @click="showCreate = false" class="btn-secondary">Cancel</button>
          <button @click="createStudent" :disabled="creating" class="btn-primary">
            {{ creating ? 'Creating…' : 'Create' }}
          </button>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, onMounted, watch } from 'vue'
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
  return '(unnamed)'
}
const loading = ref(true)

const showCreate = ref(false)
const newName = ref('')
const newSurname = ref('')
const creating = ref(false)
const createError = ref('')

async function load() {
  loading.value = true
  try {
    const { data } = await api.get('/teacher/students')
    students.value = data.data
  } catch (e: any) {
    toast.add(e.response?.data?.detail ?? 'Failed to load students.')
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
    createError.value = e.response?.data?.detail ?? 'Failed to create student.'
  } finally {
    creating.value = false
  }
}

async function deleteStudent(id: string) {
  if (!(await confirm.show('Delete this student?'))) return
  try {
    await api.delete(`/teacher/students/${id}`)
    await load()
  } catch (e: any) {
    toast.add(e.response?.data?.detail ?? 'Failed to delete student.')
  }
}

onMounted(load)
</script>

<style scoped>
</style>
