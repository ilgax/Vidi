<template>
  <div class="space-y-6">
    <div class="flex flex-wrap items-center justify-between gap-3">
      <div><p class="eyebrow">{{ $t('console.network_and_access') }}</p><h2 class="page-title">{{ $t('blocks.title') }}</h2><p class="page-description">{{ $t('console.controls_description') }}</p></div>
      <div role="group" :aria-label="$t('blocks.title')" class="inline-flex rounded-md border border-slate-200 dark:border-slate-700 bg-white dark:bg-slate-900 p-1">
        <button
          v-for="value in (['categories', 'domains', 'apps', 'requests'] as const)"
          :key="value"
          :aria-pressed="tab === value"
          class="rounded px-3 py-1.5 text-sm font-semibold transition-colors"
          :class="tab === value ? 'bg-slate-900 text-white dark:bg-white dark:text-slate-900' : 'text-slate-500 hover:text-slate-900 dark:text-slate-400 dark:hover:text-white'"
          @click="tab = value"
        >{{ $t(`blocks.tabs.${value}`) }}</button>
      </div>
    </div>

    <template v-if="tab === 'categories'">
      <section class="surface policy-scope">
        <div class="flex flex-wrap items-end justify-between gap-4">
          <div class="space-y-1">
            <label class="text-xs font-semibold uppercase tracking-wider text-slate-500 dark:text-slate-400">{{ $t('blocks.categories.scope') }}</label>
            <select :aria-label="$t('blocks.categories.scope')" v-model="categoryStudentId" class="input min-w-64" @change="loadCategories">
              <option value="">{{ $t('blocks.categories.global') }}</option>
              <option v-for="student in students" :key="student.id" :value="student.id">{{ studentName(student) }}</option>
            </select>
          </div>
          <p v-if="categories.length" class="text-xs text-slate-400">
            {{ $t('blocks.categories.dataset', { version: categories[0].dataset.version, revision: categories[0].dataset.revision.slice(0, 12) }) }}
          </p>
        </div>
        <p class="text-sm text-slate-500 dark:text-slate-400">{{ $t('blocks.categories.help') }}</p>
      </section>

      <div v-if="categoryLoading" class="space-y-3">
        <div v-for="i in 4" :key="i" class="skeleton h-28 w-full rounded-md"></div>
      </div>
      <div v-else class="policy-groups">
        <div v-for="(column, index) in categoryColumns" :key="index" class="policy-column">
        <section v-for="group in column" :key="group" class="policy-group surface">
          <div class="surface-heading"><h3>{{ $t(`blocks.categories.groups.${group.toLowerCase()}`) }}</h3><span class="text-slate-500">{{ categoriesByGroup[group]?.length }}</span></div>
          <article v-for="category in categoriesByGroup[group]" :key="category.id" class="policy-row">
            <div class="policy-name"><h4>{{ $t(`blocks.categories.names.${category.id}`) }}</h4><p>{{ category.dataset.domain_count.toLocaleString() }} {{ $t('blocks.categories.domains') }}</p>
              <p v-if="categoryStudentId && category.student_mode === 'inherit'">{{ $t('blocks.categories.global_value') }}: {{ $t(`blocks.categories.modes.${category.global_mode}`) }}</p>
              <p v-if="category.developer_mode" class="policy-override">{{ $t('blocks.categories.developer_override', { mode: $t(`blocks.categories.modes.${category.developer_mode}`) }) }}</p>
              <p v-if="category.effective_mode !== (categoryStudentId && category.student_mode !== 'inherit' ? category.student_mode : category.global_mode)">{{ $t('refinement.effective_policy', { mode: $t(`blocks.categories.modes.${category.effective_mode}`) }) }}</p>
            </div>
            <select v-if="categoryStudentId" :value="category.student_mode" class="input policy-select" :aria-label="$t(`blocks.categories.names.${category.id}`)" :disabled="categoryUpdating === category.id" @change="onCategoryChange(category, $event)">
              <option value="inherit">{{ $t('blocks.categories.modes.inherit') }}</option><option value="on">{{ $t('blocks.categories.modes.on') }}</option><option value="off">{{ $t('blocks.categories.modes.off') }}</option>
            </select>
            <button v-else type="button" role="switch" class="policy-switch" :aria-label="$t(`blocks.categories.names.${category.id}`)" :aria-checked="category.global_mode === 'on'" :disabled="categoryUpdating === category.id" @click="updateCategory(category, category.global_mode === 'on' ? 'off' : 'on')"><span /></button>
          </article>
        </section>
        </div>
      </div>
    </template>
    <template v-else-if="tab === 'domains'">
      <div class="space-y-3 bg-white dark:bg-slate-900 p-5 rounded-md border border-slate-200 dark:border-slate-800 shadow-sm">
        <div class="flex flex-wrap gap-3">
          <input v-model="newDomain" type="text" maxlength="255" :placeholder="$t('blocks.filter.domain_placeholder')" class="input flex-1 shadow-sm" @keydown.enter="addRule" />
          <select v-model="newAction" class="input w-36 shadow-sm">
            <option value="block">{{ $t('blocks.actions.block') }}</option>
            <option value="allow">{{ $t('blocks.actions.allow') }}</option>
          </select>
          <select v-model="newStudentId" class="input w-48 shadow-sm">
            <option value="">{{ $t('blocks.filter.all_students') }}</option>
            <option v-for="student in students" :key="student.id" :value="student.id">{{ truncate(studentName(student), 22) }}</option>
          </select>
          <button @click="addRule" :disabled="!newDomain || adding" class="btn-primary whitespace-nowrap">
            {{ adding ? $t('blocks.btn.adding') : $t(`blocks.btn.${newAction}`) }}
          </button>
        </div>
        <p class="text-xs text-slate-400">{{ $t('blocks.domain_help') }}</p>
        <p v-if="addError" class="text-sm font-medium text-rose-600 dark:text-rose-400">{{ addError }}</p>
      </div>

      <div v-if="loading" class="space-y-3">
        <div v-for="i in 3" :key="i" class="skeleton h-12 w-full rounded-md shadow-sm"></div>
      </div>
      <div v-else-if="blocks.length === 0" class="text-sm text-slate-500 dark:text-slate-400 italic bg-white dark:bg-slate-900 p-6 rounded-md border border-slate-200 dark:border-slate-800 shadow-sm text-center">{{ $t('blocks.empty') }}</div>
      <div v-else class="overflow-x-auto bg-white dark:bg-slate-900 border border-slate-200 dark:border-slate-800 rounded-md shadow-sm">
        <table class="w-full text-sm text-left">
          <thead class="bg-slate-50 dark:bg-slate-800/50 text-slate-500 dark:text-slate-400 text-xs uppercase tracking-wider font-semibold border-b border-slate-200 dark:border-slate-700/50">
            <tr>
              <th class="px-5 py-3">{{ $t('blocks.columns.domain') }}</th>
              <th class="px-5 py-3">{{ $t('blocks.columns.action') }}</th>
              <th class="px-5 py-3">{{ $t('blocks.columns.scope') }}</th>
              <th class="px-5 py-3">{{ $t('blocks.columns.created') }}</th>
              <th class="px-5 py-3 text-right">{{ $t('blocks.columns.actions') }}</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-slate-100 dark:divide-slate-800/50">
            <tr v-for="rule in paged" :key="rule.id" class="even:bg-slate-50/50 dark:even:bg-slate-800/20 hover:bg-slate-50 dark:hover:bg-slate-800/40 transition-colors">
              <td class="px-5 py-3 font-medium text-slate-700 dark:text-slate-300">{{ rule.domain }}</td>
              <td class="px-5 py-3"><span :class="rule.action === 'allow' ? 'badge-green' : 'badge-red'">{{ $t(`blocks.actions.${rule.action}`) }}</span></td>
              <td class="px-5 py-3 text-slate-500 dark:text-slate-400 text-xs">
                <span v-if="!rule.student_id" class="badge-gray">{{ $t('blocks.scope.all') }}</span>
                <span v-else>{{ studentNameById(rule.student_id) ?? $t('blocks.scope.per_student') }}</span>
              </td>
              <td class="px-5 py-3 text-slate-500 dark:text-slate-400 text-xs">{{ fmtDate(rule.created_at) }}</td>
              <td class="px-5 py-3 text-right"><OverflowMenu :label="$t('refinement.actions_for', { name: rule.domain })" :items="[{ id: 'delete', label: $t('btn.delete'), destructive: true }]" @select="deleteRule(rule.id)" /></td>
            </tr>
          </tbody>
        </table>
      </div>

      <div v-if="blocks.length > pageSize" class="flex items-center justify-between">
          <p class="text-sm text-slate-500 dark:text-slate-400">{{ $t('pagination.range', {start: (page - 1) * pageSize + 1, end: Math.min(page * pageSize, blocks.length), total: blocks.length}) }}</p>
        <div class="flex space-x-2">
            <button @click="page--" :disabled="page === 1" class="btn-secondary px-3 py-1 text-sm disabled:opacity-50">{{ $t('btn.prev') }}</button>
            <button @click="page++" :disabled="page * pageSize >= blocks.length" class="btn-secondary px-3 py-1 text-sm disabled:opacity-50">{{ $t('btn.next') }}</button>
        </div>
      </div>
    </template>
    <AppBlockingPanel v-else-if="tab === 'apps'" />
    <AccessRequestsPanel v-else />
  </div>
</template>

<script setup lang="ts">
import OverflowMenu from '../components/OverflowMenu.vue'
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../api'
import { useToast } from '../composables/useToast'
import { useConfirm } from '../composables/useConfirm'
import AccessRequestsPanel from '../components/AccessRequestsPanel.vue'
import { useRoute } from 'vue-router'
import { watch } from 'vue'
import AppBlockingPanel from '../components/AppBlockingPanel.vue'

type PolicyMode = 'inherit' | 'on' | 'off'
interface BlockRule { id: string; domain: string; student_id: string | null; created_at: string; action: 'block' | 'allow' }
interface Student { id: string; name: string | null; surname: string | null }
interface CategoryDataset { version: string; revision: string; url: string; sha256: string; domain_count: number; license: string }
interface CategoryPolicy { id: string; group: string; global_mode: 'on' | 'off'; student_mode: PolicyMode; effective_mode: 'on' | 'off'; developer_mode?: 'on' | 'off'; dataset: CategoryDataset }

const route = useRoute()
const tab = ref<'categories' | 'domains' | 'apps' | 'requests'>(route?.query.tab === 'requests' ? 'requests' : 'categories')
watch(() => route?.query.tab, value => { if (value === 'requests') tab.value = 'requests' })
const blocks = ref<BlockRule[]>([])
const students = ref<Student[]>([])
const categories = ref<CategoryPolicy[]>([])
const loading = ref(true)
const categoryLoading = ref(true)
const categoryUpdating = ref('')
const categoryStudentId = ref('')
const newDomain = ref('')
const newStudentId = ref('')
const newAction = ref<'block' | 'allow'>('block')
const adding = ref(false)
const addError = ref('')
const page = ref(1)
const pageSize = 50
const toast = useToast()
const confirm = useConfirm()
const { t } = useI18n()

const paged = computed(() => blocks.value.slice((page.value - 1) * pageSize, page.value * pageSize))
const categoriesByGroup = computed<Record<string, CategoryPolicy[]>>(() => {
  const grouped: Record<string, CategoryPolicy[]> = {}
  for (const category of categories.value) (grouped[category.group] ??= []).push(category)
  return grouped
})
const categoryColumnCount = ref(1)
const categoryColumns = computed(() => {
  const columns = categoryColumnCount.value === 3
    ? [['Security'], ['Content'], ['Social', 'Privacy']]
    : categoryColumnCount.value === 2
      ? [['Security', 'Content'], ['Social', 'Privacy']]
      : [['Security', 'Content', 'Social', 'Privacy']]
  return columns.map(column => column.filter(group => categoriesByGroup.value[group]?.length))
})
let columnQueries: MediaQueryList[] = []
function updateCategoryColumns() {
  categoryColumnCount.value = 1 + columnQueries.filter(query => query.matches).length
}
onMounted(() => {
  if (!window.matchMedia) return
  // Match the policy grid breakpoints; each column stacks independently.
  columnQueries = ['(min-width: 701px)', '(min-width: 1401px)'].map(query => window.matchMedia(query))
  updateCategoryColumns()
  columnQueries.forEach(query => query.addEventListener('change', updateCategoryColumns))
})
onUnmounted(() => columnQueries.forEach(query => query.removeEventListener('change', updateCategoryColumns)))

async function load() {
  loading.value = true
  try {
    const [blockResponse, studentResponse] = await Promise.all([api.get('/teacher/blocks'), api.get('/teacher/students')])
    blocks.value = blockResponse.data.data
    students.value = studentResponse.data.data
  } catch (error: any) {
    toast.add(t('blocks.script.err_load'))
  } finally {
    loading.value = false
  }
}

async function loadCategories() {
  categoryLoading.value = true
  try {
    const params = categoryStudentId.value ? `?student_id=${encodeURIComponent(categoryStudentId.value)}` : ''
    const response = await api.get(`/teacher/categories${params}`)
    categories.value = response.data.data
  } catch (error: any) {
    toast.add(t('blocks.categories.err_load'))
  } finally {
    categoryLoading.value = false
  }
}

function onCategoryChange(category: CategoryPolicy, event: Event) {
  void updateCategory(category, (event.target as HTMLSelectElement).value as PolicyMode)
}

async function updateCategory(category: CategoryPolicy, mode: PolicyMode) {
  categoryUpdating.value = category.id
  try {
    const payload: { mode: PolicyMode; student_id?: string } = { mode }
    if (categoryStudentId.value) payload.student_id = categoryStudentId.value
    await api.put(`/teacher/categories/${category.id}`, payload)
    await loadCategories()
  } catch (error: any) {
    toast.add(t('blocks.categories.err_update'))
  } finally {
    categoryUpdating.value = ''
  }
}

function studentName(student: Student): string {
  return [student.name, student.surname].filter(Boolean).join(' ') || student.id
}
function studentNameById(id: string): string | null {
  const student = students.value.find(value => value.id === id)
  return student ? studentName(student) : null
}

async function addRule() {
  if (!newDomain.value) return
  adding.value = true
  addError.value = ''
  try {
    const payload: { domain: string; action: 'block' | 'allow'; student_id?: string } = { domain: newDomain.value, action: newAction.value }
    if (newStudentId.value) payload.student_id = newStudentId.value
    await api.post('/teacher/blocks', payload)
    newDomain.value = ''
    await load()
  } catch (error: any) {
    addError.value = t('blocks.script.err_add')
  } finally {
    adding.value = false
  }
}

async function deleteRule(id: string) {
  if (!(await confirm.show(t('blocks.script.confirm_remove')))) return
  try {
    await api.delete(`/teacher/blocks/${id}`)
    await load()
  } catch (error: any) {
    toast.add(t('blocks.script.err_remove'))
  }
}

function fmtDate(iso: string): string { return new Date(iso).toLocaleString() }
function truncate(value: string, max: number): string { return value.length > max ? `${value.substring(0, max)}\u2026` : value }

onMounted(() => { void Promise.all([load(), loadCategories()]) })
</script>
