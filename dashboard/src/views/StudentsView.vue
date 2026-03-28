<template>
  <div class="space-y-4">
    <div class="flex items-center justify-between">
      <h2 class="text-lg font-semibold text-gray-900 dark:text-gray-100">Students</h2>
      <button @click="showCreate = true" class="btn-primary">+ Add student</button>
    </div>

    <div v-if="loading" class="text-sm text-gray-500 dark:text-gray-400">Loading…</div>
    <div v-else-if="students.length === 0" class="text-sm text-gray-500 dark:text-gray-400">No students yet.</div>

    <table v-else class="w-full text-sm border border-gray-200 dark:border-gray-700 rounded bg-white dark:bg-gray-800">
      <thead class="bg-gray-50 dark:bg-gray-700 text-left text-xs text-gray-500 dark:text-gray-400 uppercase tracking-wide">
        <tr>
          <th class="px-4 py-2">Email</th>
          <th class="px-4 py-2">Active</th>
          <th class="px-4 py-2"></th>
        </tr>
      </thead>
      <tbody class="divide-y divide-gray-100 dark:divide-gray-700">
        <tr v-for="s in students" :key="s.id" class="hover:bg-gray-50 dark:hover:bg-gray-700">
          <td class="px-4 py-2">
            <RouterLink :to="`/students/${s.id}`" class="text-blue-600 dark:text-blue-400 hover:underline">
              {{ s.email }}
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

    <!-- Create modal -->
    <div v-if="showCreate" class="fixed inset-0 bg-black/40 flex items-center justify-center z-50">
      <div class="bg-white dark:bg-gray-800 rounded-lg border border-gray-200 dark:border-gray-700 p-6 w-full max-w-sm space-y-4">
        <h3 class="font-semibold text-gray-900 dark:text-gray-100">New student</h3>
        <div>
          <label class="block text-sm font-medium text-gray-700 dark:text-gray-300 mb-1">Email</label>
          <input v-model="newEmail" type="email" class="input" />
        </div>
        <div>
          <label class="block text-sm font-medium text-gray-700 dark:text-gray-300 mb-1">Password</label>
          <input v-model="newPassword" type="password" class="input" />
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
import { ref, onMounted } from 'vue'
import api from '../api'

interface Student {
  id: string
  email: string
  is_active: boolean
}

const students = ref<Student[]>([])
const loading = ref(true)

const showCreate = ref(false)
const newEmail = ref('')
const newPassword = ref('')
const creating = ref(false)
const createError = ref('')

async function load() {
  loading.value = true
  const { data } = await api.get('/teacher/students')
  students.value = data.data
  loading.value = false
}

async function createStudent() {
  creating.value = true
  createError.value = ''
  try {
    await api.post('/teacher/students', {
      email: newEmail.value,
      password: newPassword.value,
      role: 'student',
    })
    showCreate.value = false
    newEmail.value = ''
    newPassword.value = ''
    await load()
  } catch (e: any) {
    createError.value = e.response?.data?.detail ?? 'Failed to create student.'
  } finally {
    creating.value = false
  }
}

async function deleteStudent(id: string) {
  if (!confirm('Delete this student?')) return
  await api.delete(`/teacher/students/${id}`)
  await load()
}

onMounted(load)
</script>

<style scoped>
@reference "tailwindcss";
.badge-green { @apply inline-block px-2 py-0.5 rounded text-xs font-medium bg-green-100 text-green-700 dark:bg-green-900 dark:text-green-300; }
.badge-gray  { @apply inline-block px-2 py-0.5 rounded text-xs font-medium bg-gray-100 text-gray-500 dark:bg-gray-700 dark:text-gray-400; }
.input       { @apply w-full border border-gray-300 dark:border-gray-600 rounded px-3 py-2 text-sm bg-white dark:bg-gray-700 text-gray-900 dark:text-gray-100 focus:outline-none focus:ring-2 focus:ring-gray-400; }
.btn-primary { @apply bg-gray-900 dark:bg-gray-100 text-white dark:text-gray-900 text-sm font-medium rounded px-3 py-1.5 hover:bg-gray-700 dark:hover:bg-white disabled:opacity-50; }
.btn-secondary { @apply border border-gray-300 dark:border-gray-600 text-sm text-gray-700 dark:text-gray-300 rounded px-3 py-1.5 hover:bg-gray-50 dark:hover:bg-gray-700; }
</style>
