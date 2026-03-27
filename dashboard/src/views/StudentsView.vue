<template>
  <div class="space-y-4">
    <div class="flex items-center justify-between">
      <h2 class="text-lg font-semibold text-gray-900">Students</h2>
      <button @click="showCreate = true" class="btn-primary">+ Add student</button>
    </div>

    <div v-if="loading" class="text-sm text-gray-500">Loading…</div>
    <div v-else-if="students.length === 0" class="text-sm text-gray-500">No students yet.</div>

    <table v-else class="w-full text-sm border border-gray-200 rounded bg-white">
      <thead class="bg-gray-50 text-left text-xs text-gray-500 uppercase tracking-wide">
        <tr>
          <th class="px-4 py-2">Email</th>
          <th class="px-4 py-2">Active</th>
          <th class="px-4 py-2"></th>
        </tr>
      </thead>
      <tbody class="divide-y divide-gray-100">
        <tr v-for="s in students" :key="s.id" class="hover:bg-gray-50">
          <td class="px-4 py-2">
            <RouterLink :to="`/students/${s.id}`" class="text-blue-600 hover:underline">
              {{ s.email }}
            </RouterLink>
          </td>
          <td class="px-4 py-2">
            <span :class="s.is_active ? 'badge-green' : 'badge-gray'">
              {{ s.is_active ? 'Active' : 'Inactive' }}
            </span>
          </td>
          <td class="px-4 py-2 text-right">
            <button @click="deleteStudent(s.id)" class="text-red-500 hover:text-red-700 text-xs">
              Delete
            </button>
          </td>
        </tr>
      </tbody>
    </table>

    <!-- Create modal -->
    <div v-if="showCreate" class="fixed inset-0 bg-black/30 flex items-center justify-center z-50">
      <div class="bg-white rounded-lg border border-gray-200 p-6 w-full max-w-sm space-y-4">
        <h3 class="font-semibold text-gray-900">New student</h3>
        <div>
          <label class="block text-sm font-medium text-gray-700 mb-1">Email</label>
          <input v-model="newEmail" type="email" class="input" />
        </div>
        <div>
          <label class="block text-sm font-medium text-gray-700 mb-1">Password</label>
          <input v-model="newPassword" type="password" class="input" />
        </div>
        <p v-if="createError" class="text-sm text-red-600">{{ createError }}</p>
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
.badge-green { @apply inline-block px-2 py-0.5 rounded text-xs font-medium bg-green-100 text-green-700; }
.badge-gray  { @apply inline-block px-2 py-0.5 rounded text-xs font-medium bg-gray-100 text-gray-500; }
.input       { @apply w-full border border-gray-300 rounded px-3 py-2 text-sm focus:outline-none focus:ring-2 focus:ring-gray-400; }
.btn-primary { @apply bg-gray-900 text-white text-sm font-medium rounded px-3 py-1.5 hover:bg-gray-700 disabled:opacity-50; }
.btn-secondary { @apply border border-gray-300 text-sm text-gray-700 rounded px-3 py-1.5 hover:bg-gray-50; }
</style>
