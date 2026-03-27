<template>
  <div class="space-y-6">
    <h2 class="text-lg font-semibold text-gray-900">Block rules</h2>

    <div class="flex gap-2">
      <input
        v-model="newDomain"
        type="text"
        placeholder="instagram.com"
        class="input flex-1"
        @keydown.enter="addBlock"
      />
      <button @click="addBlock" :disabled="!newDomain || adding" class="btn-primary">
        {{ adding ? '…' : 'Block domain' }}
      </button>
    </div>
    <p v-if="addError" class="text-sm text-red-600">{{ addError }}</p>

    <div v-if="loading" class="text-sm text-gray-500">Loading…</div>
    <div v-else-if="blocks.length === 0" class="text-sm text-gray-500">No block rules.</div>

    <table v-else class="w-full text-sm border border-gray-200 rounded bg-white">
      <thead class="bg-gray-50 text-left text-xs text-gray-500 uppercase tracking-wide">
        <tr>
          <th class="px-4 py-2">Domain</th>
          <th class="px-4 py-2">Scope</th>
          <th class="px-4 py-2">Created</th>
          <th class="px-4 py-2"></th>
        </tr>
      </thead>
      <tbody class="divide-y divide-gray-100">
        <tr v-for="b in blocks" :key="b.id">
          <td class="px-4 py-2 font-mono text-xs">{{ b.domain }}</td>
          <td class="px-4 py-2 text-gray-500">{{ b.student_id ? 'Per-student' : 'All students' }}</td>
          <td class="px-4 py-2 text-gray-500 text-xs">{{ fmtDate(b.created_at) }}</td>
          <td class="px-4 py-2 text-right">
            <button @click="deleteBlock(b.id)" class="text-red-500 hover:text-red-700 text-xs">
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

interface BlockRule {
  id: string
  domain: string
  student_id: string | null
  created_at: string
}

const blocks = ref<BlockRule[]>([])
const loading = ref(true)
const newDomain = ref('')
const adding = ref(false)
const addError = ref('')

async function load() {
  loading.value = true
  const { data } = await api.get('/teacher/blocks')
  blocks.value = data.data
  loading.value = false
}

async function addBlock() {
  if (!newDomain.value) return
  adding.value = true
  addError.value = ''
  try {
    await api.post('/teacher/blocks', { domain: newDomain.value })
    newDomain.value = ''
    await load()
  } catch (e: any) {
    addError.value = e.response?.data?.detail ?? 'Failed to add block rule.'
  } finally {
    adding.value = false
  }
}

async function deleteBlock(id: string) {
  await api.delete(`/teacher/blocks/${id}`)
  await load()
}

function fmtDate(iso: string): string {
  return new Date(iso).toLocaleString()
}

onMounted(load)
</script>

<style scoped>
@reference "tailwindcss";
.input       { @apply border border-gray-300 rounded px-3 py-2 text-sm focus:outline-none focus:ring-2 focus:ring-gray-400; }
.btn-primary { @apply bg-gray-900 text-white text-sm font-medium rounded px-3 py-1.5 hover:bg-gray-700 disabled:opacity-50; }
</style>
