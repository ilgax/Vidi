<template>
  <div class="space-y-6">
    <h2 class="text-lg font-semibold text-gray-900 dark:text-gray-100">Block rules</h2>

    <div class="space-y-2">
      <div class="flex gap-2">
        <input
          v-model="newDomain"
          type="text"
          placeholder="instagram.com"
          class="input flex-1"
          @keydown.enter="addBlock"
        />
        <select v-model="newStudentId" class="input w-44">
          <option value="">All students</option>
          <option v-for="s in students" :key="s.id" :value="s.id">{{ truncate(s.email, 22) }}</option>
        </select>
        <button @click="addBlock" :disabled="!newDomain || adding" class="btn-primary">
          {{ adding ? '…' : 'Block domain' }}
        </button>
      </div>
      <p v-if="addError" class="text-sm text-red-600 dark:text-red-400">{{ addError }}</p>
    </div>

    <div v-if="loading" class="space-y-2 p-4">
      <div class="skeleton h-10 w-64 rounded"></div>
      <div v-for="i in 3" :key="i" class="skeleton h-8 w-full rounded"></div>
    </div>
    <div v-else-if="blocks.length === 0" class="text-sm text-gray-500 dark:text-gray-400">No block rules.</div>

    <table v-else class="w-full text-sm border border-gray-200 dark:border-gray-700 rounded bg-white dark:bg-gray-800">
      <thead class="bg-gray-50 dark:bg-gray-700 text-left text-xs text-gray-500 dark:text-gray-400 uppercase tracking-wide">
        <tr>
          <th class="px-4 py-2">Domain</th>
          <th class="px-4 py-2">Scope</th>
          <th class="px-4 py-2">Created</th>
          <th class="px-4 py-2"></th>
        </tr>
      </thead>
      <tbody class="divide-y divide-gray-100 dark:divide-gray-700">
        <tr v-for="b in blocks" :key="b.id">
          <td class="px-4 py-2 font-mono text-xs text-gray-900 dark:text-gray-100">{{ b.domain }}</td>
          <td class="px-4 py-2 text-gray-500 dark:text-gray-400 text-xs">
            {{ b.student_id ? (studentEmail(b.student_id) ?? 'Per-student') : 'All students' }}
          </td>
          <td class="px-4 py-2 text-gray-500 dark:text-gray-400 text-xs">{{ fmtDate(b.created_at) }}</td>
          <td class="px-4 py-2 text-right">
            <button @click="deleteBlock(b.id)" class="text-red-500 hover:text-red-700 dark:hover:text-red-400 text-xs">
              Remove
            </button>
          </td>
        </tr>
      </tbody>
    </table>
  </div>
</template>

<script setup lang="ts">
import { ref, onMounted } from 'vue'
import api from '../api'
import { useToast } from '../composables/useToast'
import { useConfirm } from '../composables/useConfirm'

interface BlockRule {
  id: string
  domain: string
  student_id: string | null
  created_at: string
}
interface Student { id: string; email: string }

const blocks = ref<BlockRule[]>([])
const students = ref<Student[]>([])
const loading = ref(true)
const newDomain = ref('')
const newStudentId = ref('')
const adding = ref(false)
const addError = ref('')
const toast = useToast()
const confirm = useConfirm()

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
    toast.add(e.response?.data?.detail ?? 'Failed to load block rules.')
  } finally {
    loading.value = false
  }
}

function studentEmail(id: string): string | null {
  return students.value.find(s => s.id === id)?.email ?? null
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
    addError.value = e.response?.data?.detail ?? 'Failed to add block rule.'
  } finally {
    adding.value = false
  }
}

async function deleteBlock(id: string) {
  if (!(await confirm.show('Remove this block rule?'))) return
  try {
    await api.delete(`/teacher/blocks/${id}`)
    await load()
  } catch (e: any) {
    toast.add(e.response?.data?.detail ?? 'Failed to remove block rule.')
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
