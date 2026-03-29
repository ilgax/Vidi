<template>
  <div class="space-y-4">
    <h2 class="text-lg font-semibold text-gray-900 dark:text-gray-100">Impersonate</h2>

    <input
      v-model="search"
      type="search"
      placeholder="Search users…"
      class="input w-64"
    />

    <div v-if="loading" class="text-sm text-gray-500 dark:text-gray-400">Loading…</div>

    <template v-else>
      <!-- Teachers -->
      <div v-if="filteredTeachers.length > 0">
        <h3 class="text-xs font-semibold text-gray-400 dark:text-gray-500 uppercase tracking-wide mb-2">Teachers</h3>
        <table class="w-full text-sm border border-gray-200 dark:border-gray-700 rounded bg-white dark:bg-gray-800">
          <tbody class="divide-y divide-gray-100 dark:divide-gray-700">
            <tr v-for="u in filteredTeachers" :key="u.id" class="hover:bg-gray-50 dark:hover:bg-gray-700">
              <td class="px-4 py-2 font-medium text-gray-900 dark:text-gray-100">{{ displayName(u) }}</td>
              <td class="px-4 py-2">
                <span :class="u.is_active ? 'badge-green' : 'badge-gray'">{{ u.is_active ? 'Active' : 'Disabled' }}</span>
              </td>
              <td class="px-4 py-2 text-right">
                <button
                  v-if="auth.impersonateUser?.id !== u.id"
                  @click="impersonate(u)"
                  class="text-xs text-blue-600 dark:text-blue-400 hover:underline"
                >
                  Impersonate
                </button>
                <span v-else class="text-xs text-green-600 dark:text-green-400 font-medium">Active</span>
              </td>
            </tr>
          </tbody>
        </table>
      </div>

      <!-- Students -->
      <div v-if="filteredStudents.length > 0">
        <h3 class="text-xs font-semibold text-gray-400 dark:text-gray-500 uppercase tracking-wide mb-2">Students</h3>
        <table class="w-full text-sm border border-gray-200 dark:border-gray-700 rounded bg-white dark:bg-gray-800">
          <tbody class="divide-y divide-gray-100 dark:divide-gray-700">
            <tr v-for="u in filteredStudents" :key="u.id" class="hover:bg-gray-50 dark:hover:bg-gray-700">
              <td class="px-4 py-2 font-medium text-gray-900 dark:text-gray-100">{{ displayName(u) }}</td>
              <td class="px-4 py-2">
                <span :class="u.is_active ? 'badge-green' : 'badge-gray'">{{ u.is_active ? 'Active' : 'Disabled' }}</span>
              </td>
              <td class="px-4 py-2 text-right">
                <button
                  v-if="auth.impersonateUser?.id !== u.id"
                  @click="impersonate(u)"
                  class="text-xs text-blue-600 dark:text-blue-400 hover:underline"
                >
                  Impersonate
                </button>
                <span v-else class="text-xs text-green-600 dark:text-green-400 font-medium">Active</span>
              </td>
            </tr>
          </tbody>
        </table>
      </div>

      <div v-if="filteredTeachers.length === 0 && filteredStudents.length === 0" class="text-sm text-gray-400 dark:text-gray-500">
        No users match "{{ search }}".
      </div>
    </template>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, onMounted } from 'vue'
import { useRouter } from 'vue-router'
import api from '../api'
import { useAuthStore } from '../stores/auth'

interface UserSummary {
  id: string
  name: string | null
  surname: string | null
  role: string
  is_active: boolean
}

const auth = useAuthStore()
const router = useRouter()
const users = ref<UserSummary[]>([])
const loading = ref(true)
const search = ref('')

const filteredTeachers = computed(() => {
  const q = search.value.trim().toLowerCase()
  return users.value
    .filter(u => u.role === 'teacher')
    .filter(u => !q || displayName(u).toLowerCase().includes(q))
})

const filteredStudents = computed(() => {
  const q = search.value.trim().toLowerCase()
  return users.value
    .filter(u => u.role === 'student')
    .filter(u => !q || displayName(u).toLowerCase().includes(q))
})

function displayName(u: UserSummary): string {
  if (u.name && u.surname) return `${u.name} ${u.surname}`
  return u.name ?? u.surname ?? '(unnamed)'
}

function impersonate(u: UserSummary) {
  auth.startImpersonating(u)
  router.push('/')
}

onMounted(async () => {
  const { data } = await api.get('/dev/users')
  users.value = data.data
  loading.value = false
})
</script>

<style scoped>
@reference "tailwindcss";
.badge-green { @apply inline-block px-2 py-0.5 rounded text-xs font-medium bg-green-100 text-green-700 dark:bg-green-900 dark:text-green-300; }
.badge-gray  { @apply inline-block px-2 py-0.5 rounded text-xs font-medium bg-gray-100 text-gray-500 dark:bg-gray-700 dark:text-gray-400; }
.input       { @apply w-full border border-gray-300 dark:border-gray-600 rounded px-3 py-2 text-sm bg-white dark:bg-gray-700 text-gray-900 dark:text-gray-100 focus:outline-none focus:ring-2 focus:ring-gray-400; }
</style>
