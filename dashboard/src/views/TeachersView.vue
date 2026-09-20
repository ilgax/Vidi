<template>
  <div class="space-y-6">
    <div class="flex flex-wrap items-center justify-between gap-4">
      <h2 class="text-xl font-semibold text-slate-900 dark:text-white tracking-tight">{{ $t('teachers.title') }}</h2>
      <button @click="openCreate" class="btn-primary whitespace-nowrap">{{ $t('teachers.add_btn') }}</button>
    </div>

    <div v-if="loading" class="space-y-3">
      <div v-for="i in 6" :key="i" class="skeleton h-12 w-full rounded-md shadow-sm"></div>
    </div>
    <div v-else-if="teachers.length === 0" class="text-sm text-slate-500 dark:text-slate-400 italic bg-white dark:bg-slate-900 p-6 rounded-md border border-slate-200 dark:border-slate-800 shadow-sm text-center">{{ $t('teachers.empty') }}</div>

    <template v-else>
      <div class="overflow-x-auto bg-white dark:bg-slate-900 border border-slate-200 dark:border-slate-800 rounded-md shadow-sm">
        <table class="w-full text-sm text-left">
          <thead class="bg-slate-50 dark:bg-slate-800/50 text-slate-500 dark:text-slate-400 text-xs uppercase tracking-wider font-semibold border-b border-slate-200 dark:border-slate-700/50">
            <tr>
              <th class="px-5 py-3">{{ $t('teachers.columns.name') }}</th>
              <th class="px-5 py-3 w-28">{{ $t('teachers.columns.students') }}</th>
              <th class="px-5 py-3 w-32">{{ $t('teachers.columns.status') }}</th>
              <th class="px-5 py-3 w-40">{{ $t('teachers.columns.since') }}</th>
              <th class="px-5 py-3 text-right">{{ $t('teachers.columns.actions') }}</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-slate-100 dark:divide-slate-800/50">
            <tr v-for="t in paged" :key="t.id"
                class="even:bg-slate-50/50 dark:even:bg-slate-800/20 hover:bg-slate-50 dark:hover:bg-slate-800/40 transition-colors"
                :class="!t.is_active ? 'opacity-60 grayscale-[30%]' : ''">
              <td class="px-5 py-3 font-medium text-slate-900 dark:text-slate-100">{{ displayName(t) }}</td>
              <td class="px-5 py-3 font-medium text-slate-600 dark:text-slate-400"><RouterLink :to="{ path: '/students', query: { teacher: t.id } }" class="text-action" :aria-label="$t('teachers.columns.students') + ': ' + displayName(t)">{{ t.student_count }}</RouterLink></td>
              <td class="px-5 py-3">
                <span :class="t.is_active ? 'badge-green' : 'badge-gray'">
                  {{ t.is_active ? $t('teachers.status.active') : $t('teachers.status.disabled') }}
                </span>
              </td>
              <td class="px-5 py-3 text-xs font-medium text-slate-500 dark:text-slate-400">{{ fmtDate(t.created_at) }}</td>
              <td class="px-5 py-3 text-right space-x-4">
                <button v-if="t.is_active && canImpersonate" @click="impersonate(t)" class="text-xs font-medium text-blue-600 hover:text-blue-800 dark:text-blue-400 dark:hover:text-blue-300 transition-colors">{{ $t('teachers.impersonate') }}</button>
                <button @click="openActivity(t)" class="text-xs font-medium text-blue-600 hover:text-blue-800 dark:text-blue-400 dark:hover:text-blue-300 transition-colors">{{ $t('btn.activity') }}</button>
                <button @click="openEdit(t)" class="text-xs font-medium text-slate-500 hover:text-slate-800 dark:hover:text-slate-200 transition-colors">{{ $t('btn.edit') }}</button>
                <OverflowMenu :label="$t('refinement.actions_for', { name: displayName(t) })" :items="[{ id: 'toggle', label: t.is_active ? $t('btn.disable') : $t('btn.enable'), disabled: !!purgingTeacherId }, ...(!t.is_active ? [{ id: 'delete', label: purgingTeacherId === t.id ? $t('teachers.purge.deleting') : $t('teachers.purge.button'), destructive: true, disabled: !!purgingTeacherId }] : [])]" @select="action => action === 'toggle' ? toggleActive(t) : deleteTeacher(t)" />
              </td>
            </tr>
          </tbody>
        </table>
      </div>

      <!-- Pagination -->
      <div v-if="teachers.length > PAGE_SIZE" class="flex items-center justify-between text-xs font-medium text-slate-500 dark:text-slate-400 px-1 pt-2">
        <span>{{ $t('teachers.pagination', { start: page * PAGE_SIZE + 1, end: Math.min((page + 1) * PAGE_SIZE, teachers.length), total: teachers.length }) }}</span>
        <div class="flex gap-2">
          <button @click="page--" :disabled="page === 0" class="px-3 py-1 bg-white dark:bg-slate-800 border border-slate-200 dark:border-slate-700 rounded shadow-sm hover:border-slate-300 dark:hover:border-slate-600 hover:bg-slate-50 dark:hover:bg-slate-700 transition-colors disabled:opacity-50 disabled:pointer-events-none text-slate-700 dark:text-slate-300">{{ $t('btn.previous') }}</button>
          <button @click="page++" :disabled="(page + 1) * PAGE_SIZE >= teachers.length" class="px-3 py-1 bg-white dark:bg-slate-800 border border-slate-200 dark:border-slate-700 rounded shadow-sm hover:border-slate-300 dark:hover:border-slate-600 hover:bg-slate-50 dark:hover:bg-slate-700 transition-colors disabled:opacity-50 disabled:pointer-events-none text-slate-700 dark:text-slate-300">{{ $t('btn.next') }}</button>
        </div>
      </div>
    </template>

    <!-- Create modal -->
    <div v-if="showCreate" class="fixed inset-0 bg-slate-900/50 backdrop-blur-sm flex items-center justify-center z-50 p-4">
      <div class="bg-white dark:bg-slate-900 rounded-lg border border-slate-200 dark:border-slate-800 shadow-xl p-6 w-full max-w-sm space-y-5">
        <h3 class="font-semibold text-lg text-slate-900 dark:text-white tracking-tight">{{ $t('teachers.modal.new.title') }}</h3>
        <div class="grid grid-cols-2 gap-4">
          <div>
            <label class="block text-xs font-semibold text-slate-500 dark:text-slate-400 uppercase tracking-wider mb-2">{{ $t('teachers.modal.first_name') }} <span class="text-rose-500">*</span></label>
            <input v-model="form.name" type="text" maxlength="100" class="input shadow-sm" :placeholder="$t('teachers.modal.first_name_placeholder')" />
          </div>
          <div>
            <label class="block text-xs font-semibold text-slate-500 dark:text-slate-400 uppercase tracking-wider mb-2">{{ $t('teachers.modal.last_name') }}</label>
            <input v-model="form.surname" type="text" maxlength="100" class="input shadow-sm" :placeholder="$t('teachers.modal.last_name_placeholder')" />
          </div>
        </div>
        <div>
          <label class="block text-xs font-semibold text-slate-500 dark:text-slate-400 uppercase tracking-wider mb-2">{{ $t('teachers.modal.password') }} <span class="text-rose-500">*</span></label>
          <input v-model="form.password" type="password" class="input shadow-sm" autocomplete="new-password" placeholder="••••••••" />
        </div>
        <p v-if="formError" class="text-sm font-medium text-rose-600 dark:text-rose-400">{{ formError }}</p>
        <div class="flex justify-end gap-3 pt-2">
          <button @click="closeModals" class="btn-secondary">{{ $t('btn.cancel') }}</button>
          <button @click="submitCreate" :disabled="saving" class="btn-primary">{{ saving ? $t('teachers.modal.new.btn_creating') : $t('teachers.modal.new.btn_create') }}</button>
        </div>
      </div>
    </div>

    <!-- Edit modal -->
    <div v-if="showEdit && editTarget" class="fixed inset-0 bg-slate-900/50 backdrop-blur-sm flex items-center justify-center z-50 p-4">
      <div class="bg-white dark:bg-slate-900 rounded-lg border border-slate-200 dark:border-slate-800 shadow-xl p-6 w-full max-w-sm space-y-5">
        <h3 class="font-semibold text-lg text-slate-900 dark:text-white tracking-tight">{{ $t('teachers.modal.edit.title', { name: displayName(editTarget) }) }}</h3>
        <div class="grid grid-cols-2 gap-4">
          <div>
            <label class="block text-xs font-semibold text-slate-500 dark:text-slate-400 uppercase tracking-wider mb-2">{{ $t('teachers.modal.first_name') }}</label>
            <input v-model="form.name" type="text" maxlength="100" class="input shadow-sm" />
          </div>
          <div>
            <label class="block text-xs font-semibold text-slate-500 dark:text-slate-400 uppercase tracking-wider mb-2">{{ $t('teachers.modal.last_name') }}</label>
            <input v-model="form.surname" type="text" maxlength="100" class="input shadow-sm" />
          </div>
        </div>
        <div>
          <label class="block text-xs font-semibold text-slate-500 dark:text-slate-400 uppercase tracking-wider mb-2">{{ $t('teachers.modal.edit.new_password') }} <span class="text-[10px] font-normal text-slate-400 dark:text-slate-500 lowercase">{{ $t('teachers.modal.edit.leave_blank') }}</span></label>
          <input v-model="form.password" type="password" class="input shadow-sm" autocomplete="new-password" placeholder="••••••••" />
        </div>
        <p v-if="formError" class="text-sm font-medium text-rose-600 dark:text-rose-400">{{ formError }}</p>
        <div class="flex justify-end gap-3 pt-2">
          <button @click="closeModals" class="btn-secondary">{{ $t('btn.cancel') }}</button>
          <button @click="submitEdit" :disabled="saving" class="btn-primary">{{ saving ? $t('btn.saving') : $t('btn.save_changes') }}</button>
        </div>
      </div>
    </div>

    <!-- Activity modal -->
    <div v-if="showActivity && activityTarget" class="fixed inset-0 bg-slate-900/50 backdrop-blur-sm flex items-center justify-center z-50 p-4">
      <div class="bg-white dark:bg-slate-900 rounded-lg border border-slate-200 dark:border-slate-800 shadow-xl p-6 w-full max-w-lg space-y-5">
        <div class="flex items-center justify-between border-b border-slate-100 dark:border-slate-800 pb-3">
          <h3 class="font-semibold text-slate-900 dark:text-white tracking-tight">{{ $t('teachers.activity.title', { name: displayName(activityTarget) }) }}</h3>
          <button @click="closeModals" class="text-slate-400 hover:text-slate-600 dark:hover:text-slate-200 transition-colors p-1" :title="$t('btn.close')">
            <svg xmlns="http://www.w3.org/2000/svg" class="h-5 w-5" fill="none" viewBox="0 0 24 24" stroke="currentColor"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M6 18L18 6M6 6l12 12" /></svg>
          </button>
        </div>
        <div v-if="activityLoading" class="space-y-3">
          <div v-for="i in 3" :key="i" class="skeleton h-8 w-full rounded-md shadow-sm"></div>
        </div>
        <div v-else-if="activity.length === 0" class="text-sm text-slate-500 dark:text-slate-400 italic text-center py-4 bg-slate-50 dark:bg-slate-800/50 rounded border border-slate-100 dark:border-slate-800">{{ $t('teachers.activity.empty') }}</div>
        <div v-else class="max-h-96 overflow-y-auto divide-y divide-slate-100 dark:divide-slate-800/50 pr-2">
          <div v-for="(item, i) in activity" :key="i" class="py-3 flex items-start gap-3">
            <span :class="typeDot(item.type)" class="mt-1.5 shrink-0 w-2 h-2 rounded-full ring-2 ring-white dark:ring-slate-900"></span>
            <div class="flex-1 min-w-0">
              <p class="text-sm font-medium text-slate-800 dark:text-slate-200">{{ activityDescription(item) }}</p>
              <p class="text-[10px] font-semibold text-slate-400 dark:text-slate-500 uppercase tracking-wider mt-1">{{ fmtDate(item.at) }}</p>
            </div>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { useTeacherPurge } from '../composables/useTeacherPurge'
import OverflowMenu from '../components/OverflowMenu.vue'
import { ref, computed, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import api from '../api'
import { useAuthStore } from '../stores/auth'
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

const { purgingTeacherId, purgeTeacher } = useTeacherPurge()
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
const { t } = useI18n()
const auth = useAuthStore()
const router = useRouter()
const canImpersonate = computed(() => auth.user?.role === 'dev' && !auth.impersonateUser)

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

function displayName(teacher: Teacher): string {
  if (teacher.name && teacher.surname) return `${teacher.name} ${teacher.surname}`
  return teacher.name ?? teacher.surname ?? t('teachers.script.unnamed')
}

function impersonate(teacher: Teacher) {
  if (!canImpersonate.value || !teacher.is_active) return
  auth.startImpersonating({ ...teacher, role: 'teacher' })
  void router.push('/')
}

function fmtDate(iso: string): string {
  return new Date(iso).toLocaleString()
}

function activityDescription(item: ActivityItem): string {
  if (item.type === 'student_created') {
    return t('teachers.activity.student_created', {name: activitySubject(item.description.replace(/^Created student /, ''))})
  }
  if (item.type === 'token_issued') {
    return t('teachers.activity.token_issued', {name: activitySubject(item.description.replace(/^Issued enrollment token for /, ''))})
  }
  if (item.type === 'block_added') {
    const studentMatch = item.description.match(/^Blocked (.+) for (.+)$/)
    if (studentMatch) {
      return t('teachers.activity.block_added_student', {domain: studentMatch[1], name: activitySubject(studentMatch[2])})
    }
    const globalMatch = item.description.match(/^Blocked (.+) globally$/)
    if (globalMatch) return t('teachers.activity.block_added_global', {domain: globalMatch[1]})
  }
  return t('teachers.activity.recorded')
}

function activitySubject(value: string): string {
  return value === '(unnamed)' ? t('teachers.script.unnamed') : value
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
    toast.add(t('teachers.script.err_load'))
  } finally {
    loading.value = false
  }
}

function openCreate() {
  form.value = { name: '', surname: '', password: '' }
  formError.value = ''
  showCreate.value = true
}

function openEdit(teacher: Teacher) {
  editTarget.value = teacher
  form.value = { name: teacher.name ?? '', surname: teacher.surname ?? '', password: '' }
  formError.value = ''
  showEdit.value = true
}

async function openActivity(teacher: Teacher) {
  activityTarget.value = teacher
  showActivity.value = true
  activityLoading.value = true
  activity.value = []
  try {
    const { data } = await api.get(`/dev/teachers/${teacher.id}/activity`)
    activity.value = data.data
  } catch (e: any) {
    toast.add(t('teachers.script.err_activity'))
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
  if (!form.value.name.trim()) { formError.value = t('teachers.script.err_name_req'); return }
  if (!form.value.password) { formError.value = t('teachers.script.err_pass_req'); return }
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
    formError.value = t('teachers.script.err_create')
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
    formError.value = t('teachers.script.err_save')
  } finally {
    saving.value = false
  }
}

async function toggleActive(teacher: Teacher) {
  const msgKey = teacher.is_active ? 'teachers.script.confirm_disable' : 'teachers.script.confirm_enable'
  if (!(await confirm.show(t(msgKey, { name: displayName(teacher) })))) return
  try {
    await api.put(`/dev/teachers/${teacher.id}`, { is_active: !teacher.is_active })
    await load()
  } catch (e: any) {
    toast.add(t('teachers.script.err_toggle'))
  }
}

async function deleteTeacher(teacher: Teacher) {
  if (await purgeTeacher(teacher, displayName(teacher))) {
    teachers.value = teachers.value.filter(item => item.id !== teacher.id)
    page.value = Math.min(page.value, Math.max(0, Math.ceil(teachers.value.length / PAGE_SIZE) - 1))
  }
}

onMounted(load)
</script>

<style scoped>
</style>
