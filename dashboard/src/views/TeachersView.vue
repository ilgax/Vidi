<template>
  <div class="space-y-4">
    <div class="flex items-center justify-between">
      <h2 class="text-lg font-semibold text-gray-900 dark:text-gray-100">Teachers</h2>
      <button @click="openCreate" class="btn-primary">+ Add teacher</button>
    </div>

    <div v-if="loading" class="space-y-2 p-4">
      <div v-for="i in 6" :key="i" class="skeleton h-10 w-full rounded"></div>
    </div>
    <div v-else-if="teachers.length === 0" class="text-sm text-gray-500 dark:text-gray-400">No teachers yet.</div>

    <template v-else>
      <table class="w-full text-sm border border-gray-200 dark:border-gray-700 rounded bg-white dark:bg-gray-800">
        <thead class="bg-gray-50 dark:bg-gray-700 text-left text-xs text-gray-500 dark:text-gray-400 uppercase tracking-wide">
          <tr>
            <th class="px-4 py-2">Name</th>
            <th class="px-4 py-2">Students</th>
            <th class="px-4 py-2">Status</th>
            <th class="px-4 py-2">Since</th>
            <th class="px-4 py-2"></th>
          </tr>
        </thead>
        <tbody class="divide-y divide-gray-100 dark:divide-gray-700">
          <tr v-for="t in paged" :key="t.id" :class="!t.is_active ? 'opacity-50' : ''">
            <td class="px-4 py-2 font-medium text-gray-900 dark:text-gray-100">{{ displayName(t) }}</td>
            <td class="px-4 py-2 text-gray-500 dark:text-gray-400">{{ t.student_count }}</td>
            <td class="px-4 py-2">
              <span :class="t.is_active ? 'badge-green' : 'badge-gray'">
                {{ t.is_active ? 'Active' : 'Disabled' }}
              </span>
            </td>
            <td class="px-4 py-2 text-xs text-gray-400 dark:text-gray-500">{{ fmtDate(t.created_at) }}</td>
            <td class="px-4 py-2 text-right space-x-3">
              <button @click="openActivity(t)" class="text-xs text-blue-500 hover:text-blue-700 dark:hover:text-blue-400">Activity</button>
              <button @click="openEdit(t)" class="text-xs text-gray-500 hover:text-gray-800 dark:hover:text-gray-200">Edit</button>
              <button @click="toggleActive(t)" class="text-xs" :class="t.is_active ? 'text-yellow-600 hover:text-yellow-800' : 'text-green-600 hover:text-green-800'">
                {{ t.is_active ? 'Disable' : 'Enable' }}
              </button>
            </td>
          </tr>
        </tbody>
      </table>

      <!-- Pagination -->
      <div v-if="teachers.length > PAGE_SIZE" class="flex items-center justify-between text-xs text-gray-400">
        <span>{{ page * PAGE_SIZE + 1 }}–{{ Math.min((page + 1) * PAGE_SIZE, teachers.length) }} of {{ teachers.length }}</span>
        <div class="flex gap-1">
          <button @click="page--" :disabled="page === 0" class="px-2 py-0.5 border border-gray-200 dark:border-gray-700 rounded hover:border-gray-400 disabled:opacity-30">Prev</button>
          <button @click="page++" :disabled="(page + 1) * PAGE_SIZE >= teachers.length" class="px-2 py-0.5 border border-gray-200 dark:border-gray-700 rounded hover:border-gray-400 disabled:opacity-30">Next</button>
        </div>
      </div>
    </template>

    <!-- Create modal -->
    <div v-if="showCreate" class="fixed inset-0 bg-black/40 flex items-center justify-center z-50">
      <div class="bg-white dark:bg-gray-800 rounded-lg border border-gray-200 dark:border-gray-700 p-6 w-full max-w-sm space-y-4">
        <h3 class="font-semibold text-gray-900 dark:text-gray-100">New teacher</h3>
        <div class="grid grid-cols-2 gap-3">
          <div>
            <label class="block text-sm font-medium text-gray-700 dark:text-gray-300 mb-1">Name <span class="text-red-500">*</span></label>
            <input v-model="form.name" type="text" class="input" />
          </div>
          <div>
            <label class="block text-sm font-medium text-gray-700 dark:text-gray-300 mb-1">Surname</label>
            <input v-model="form.surname" type="text" class="input" />
          </div>
        </div>
        <div>
          <label class="block text-sm font-medium text-gray-700 dark:text-gray-300 mb-1">Password <span class="text-red-500">*</span></label>
          <input v-model="form.password" type="password" class="input" autocomplete="new-password" />
        </div>
        <p v-if="formError" class="text-sm text-red-600 dark:text-red-400">{{ formError }}</p>
        <div class="flex justify-end gap-2">
          <button @click="closeModals" class="btn-secondary">Cancel</button>
          <button @click="submitCreate" :disabled="saving" class="btn-primary">{{ saving ? 'Creating…' : 'Create' }}</button>
        </div>
      </div>
    </div>

    <!-- Edit modal -->
    <div v-if="showEdit && editTarget" class="fixed inset-0 bg-black/40 flex items-center justify-center z-50">
      <div class="bg-white dark:bg-gray-800 rounded-lg border border-gray-200 dark:border-gray-700 p-6 w-full max-w-sm space-y-4">
        <h3 class="font-semibold text-gray-900 dark:text-gray-100">Edit {{ displayName(editTarget) }}</h3>
        <div class="grid grid-cols-2 gap-3">
          <div>
            <label class="block text-sm font-medium text-gray-700 dark:text-gray-300 mb-1">Name</label>
            <input v-model="form.name" type="text" class="input" />
          </div>
          <div>
            <label class="block text-sm font-medium text-gray-700 dark:text-gray-300 mb-1">Surname</label>
            <input v-model="form.surname" type="text" class="input" />
          </div>
        </div>
        <div>
          <label class="block text-sm font-medium text-gray-700 dark:text-gray-300 mb-1">New password <span class="text-xs font-normal text-gray-400">(leave blank to keep)</span></label>
          <input v-model="form.password" type="password" class="input" autocomplete="new-password" />
        </div>
        <p v-if="formError" class="text-sm text-red-600 dark:text-red-400">{{ formError }}</p>
        <div class="flex justify-end gap-2">
          <button @click="closeModals" class="btn-secondary">Cancel</button>
          <button @click="submitEdit" :disabled="saving" class="btn-primary">{{ saving ? 'Saving…' : 'Save' }}</button>
        </div>
      </div>
    </div>

    <!-- Activity modal -->
    <div v-if="showActivity && activityTarget" class="fixed inset-0 bg-black/40 flex items-center justify-center z-50">
      <div class="bg-white dark:bg-gray-800 rounded-lg border border-gray-200 dark:border-gray-700 p-6 w-full max-w-lg space-y-4">
        <div class="flex items-center justify-between">
          <h3 class="font-semibold text-gray-900 dark:text-gray-100">Activity · {{ displayName(activityTarget) }}</h3>
          <button @click="closeModals" class="text-gray-400 hover:text-gray-600 dark:hover:text-gray-200 text-lg leading-none">✕</button>
        </div>
        <div v-if="activityLoading" class="space-y-2">
          <div v-for="i in 3" :key="i" class="skeleton h-6 w-full rounded"></div>
        </div>
        <div v-else-if="activity.length === 0" class="text-sm text-gray-400 dark:text-gray-500">No activity recorded yet.</div>
        <div v-else class="max-h-96 overflow-y-auto divide-y divide-gray-100 dark:divide-gray-700">
          <div v-for="(item, i) in activity" :key="i" class="py-2 flex items-start gap-3">
            <span :class="typeDot(item.type)" class="mt-1 shrink-0 w-2 h-2 rounded-full"></span>
            <div class="flex-1 min-w-0">
              <p class="text-sm text-gray-800 dark:text-gray-200">{{ item.description }}</p>
              <p class="text-xs text-gray-400 dark:text-gray-500 mt-0.5">{{ fmtDate(item.at) }}</p>
            </div>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, onMounted } from 'vue'
import api from '../api'
import { useToast } from '../composables/useToast'
import { useConfirm } from '../composables/useConfirm'

interface Teacher {
  id: string
  name: string | null
  surname: string | null
  is_active: boolean
  created_at: string
  student_count: number
}

interface ActivityItem {
  type: string
  description: string
  at: string
}

const PAGE_SIZE = 10

const teachers = ref<Teacher[]>([])
const loading = ref(true)
const page = ref(0)
const paged = computed(() => {
  const start = page.value * PAGE_SIZE
  return teachers.value.slice(start, start + PAGE_SIZE)
})
const toast = useToast()
const confirm = useConfirm()

const showCreate = ref(false)
const showEdit = ref(false)
const showActivity = ref(false)
const editTarget = ref<Teacher | null>(null)
const activityTarget = ref<Teacher | null>(null)
const activity = ref<ActivityItem[]>([])
const activityLoading = ref(false)

const form = ref({ name: '', surname: '', password: '' })
const formError = ref('')
const saving = ref(false)

function displayName(t: Teacher): string {
  if (t.name && t.surname) return `${t.name} ${t.surname}`
  return t.name ?? t.surname ?? '(unnamed)'
}

function fmtDate(iso: string): string {
  return new Date(iso).toLocaleString()
}

function typeDot(type: string): string {
  const map: Record<string, string> = {
    student_created: 'bg-blue-400',
    token_issued: 'bg-yellow-400',
    block_added: 'bg-red-400',
  }
  return map[type] ?? 'bg-gray-400'
}

async function load() {
  loading.value = true
  try {
    const { data } = await api.get('/dev/teachers')
    teachers.value = data.data
  } catch (e: any) {
    toast.add(e.response?.data?.detail ?? 'Failed to load teachers.')
  } finally {
    loading.value = false
  }
}

function openCreate() {
  form.value = { name: '', surname: '', password: '' }
  formError.value = ''
  showCreate.value = true
}

function openEdit(t: Teacher) {
  editTarget.value = t
  form.value = { name: t.name ?? '', surname: t.surname ?? '', password: '' }
  formError.value = ''
  showEdit.value = true
}

async function openActivity(t: Teacher) {
  activityTarget.value = t
  showActivity.value = true
  activityLoading.value = true
  activity.value = []
  try {
    const { data } = await api.get(`/dev/teachers/${t.id}/activity`)
    activity.value = data.data
  } catch (e: any) {
    toast.add(e.response?.data?.detail ?? 'Failed to load activity.')
  } finally {
    activityLoading.value = false
  }
}

function closeModals() {
  showCreate.value = false
  showEdit.value = false
  showActivity.value = false
  editTarget.value = null
  activityTarget.value = null
}

async function submitCreate() {
  if (!form.value.name.trim()) { formError.value = 'Name is required.'; return }
  if (!form.value.password) { formError.value = 'Password is required.'; return }
  saving.value = true
  formError.value = ''
  try {
    await api.post('/dev/teachers', {
      name: form.value.name.trim(),
      surname: form.value.surname.trim() || null,
      password: form.value.password,
    })
    closeModals()
    await load()
  } catch (e: any) {
    formError.value = e.response?.data?.detail ?? 'Failed to create teacher.'
  } finally {
    saving.value = false
  }
}

async function submitEdit() {
  if (!editTarget.value) return
  saving.value = true
  formError.value = ''
  const payload: Record<string, string | null> = {}
  if (form.value.name.trim()) payload.name = form.value.name.trim()
  if (form.value.surname.trim()) payload.surname = form.value.surname.trim()
  if (form.value.password) payload.password = form.value.password
  try {
    await api.put(`/dev/teachers/${editTarget.value.id}`, payload)
    closeModals()
    await load()
  } catch (e: any) {
    formError.value = e.response?.data?.detail ?? 'Failed to save changes.'
  } finally {
    saving.value = false
  }
}

async function toggleActive(t: Teacher) {
  const action = t.is_active ? 'Disable' : 'Enable'
  if (!(await confirm.show(`${action} teacher "${t.name} ${t.surname}"?`))) return
  try {
    await api.put(`/dev/teachers/${t.id}`, { is_active: !t.is_active })
    await load()
  } catch (e: any) {
    toast.add(e.response?.data?.detail ?? 'Failed to toggle status.')
  }
}

onMounted(load)
</script>

<style scoped>
</style>
