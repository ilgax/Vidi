<template>
  <div class="students-page space-y-6">
    <div class="flex flex-wrap items-center justify-between gap-4">
      <div><p class="eyebrow">{{ $t('console.people_and_devices') }}</p><h2 class="page-title">{{ $t('students.title') }}<span v-if="!loading" class="title-count">{{ students.length }}</span></h2><p class="page-description">{{ $t('console.students_description') }}</p></div>
      <div class="flex gap-2">
        <button @click="openGroups" class="btn-secondary whitespace-nowrap">{{ groupCopy.manage }}</button>
        <button @click="showCreate = true" class="btn-primary whitespace-nowrap"><UiIcon name="plus" />{{ $t('console.add_student') }}</button>
      </div>
    </div>

    <div class="filter-toolbar">
      <input
        v-model="search"
        type="search"
        :placeholder="$t('students.filter.search_placeholder')"
        :aria-label="$t('students.filter.search_placeholder')"
        class="input w-full max-w-md shadow-sm"
      />
      <select :aria-label="groupCopy.groups" v-model="groupFilter" class="input w-full sm:w-52 shadow-sm">
        <option value="all">{{ groupCopy.all }}</option>
        <option value="ungrouped">{{ groupCopy.ungrouped }}</option>
        <option v-for="group in groups" :key="group.id" :value="group.id">{{ group.name }}</option>
      </select>
      <select v-if="isDev" v-model="ownerFilter" class="input w-full sm:w-52" :aria-label="ownerCopy.owner"><option value="">{{ ownerCopy.all }}</option><option v-for="owner in owners" :key="owner.id" :value="owner.id">{{ displayName(owner) }}</option></select>
    </div>

    <div v-if="loading" class="space-y-3">
      <div class="skeleton h-4 w-32 rounded-md"></div>
      <div v-for="i in 5" :key="i" class="skeleton h-12 w-full rounded-md shadow-sm"></div>
    </div>
    <div v-else-if="students.length === 0" class="text-sm text-slate-500 dark:text-slate-400 italic bg-white dark:bg-slate-900 p-6 rounded-md border border-slate-200 dark:border-slate-800 shadow-sm text-center">{{ $t('students.empty.no_students') }}</div>
    <div v-else-if="filtered.length === 0" class="text-sm text-slate-500 dark:text-slate-400 italic bg-white dark:bg-slate-900 p-6 rounded-md border border-slate-200 dark:border-slate-800 shadow-sm text-center">{{ groupCopy.noMatch }}</div>

    <template v-else>
      <div class="overflow-x-auto bg-white dark:bg-slate-900 border border-slate-200 dark:border-slate-800 rounded-md shadow-sm">
        <table class="w-full text-sm text-left">
          <thead class="bg-slate-50 dark:bg-slate-800/50 text-slate-500 dark:text-slate-400 text-xs uppercase tracking-wider font-semibold border-b border-slate-200 dark:border-slate-700/50">
            <tr>
              <th class="px-5 py-3">{{ $t('students.columns.name') }}</th>
              <th v-if="isDev" class="px-5 py-3">{{ ownerCopy.owner }}</th>
              <th class="px-5 py-3">{{ groupCopy.groups }}</th>
              <th class="px-5 py-3 w-32">{{ $t('students.columns.status') }}</th>
              <th class="px-5 py-3 text-right w-24">{{ $t('students.columns.actions') }}</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-slate-100 dark:divide-slate-800/50">
            <tr v-for="s in paged" :key="s.id" class="even:bg-slate-50/50 dark:even:bg-slate-800/20 hover:bg-slate-50 dark:hover:bg-slate-800/40 transition-colors">
              <td class="px-5 py-3">
                <RouterLink :to="`/students/${s.id}`" class="student-name-link">
                  <span class="student-avatar">{{ displayName(s).split(' ').map(part => part[0]).slice(0, 2).join('') }}</span>{{ displayName(s) }}
                </RouterLink>
              </td>
              <td v-if="isDev" class="px-5 py-3">{{ ownerName(s.created_by) }}</td>
              <td class="px-5 py-3">
                <div v-if="groupsForStudent(s.id).length" class="flex flex-wrap gap-1.5">
                  <span v-for="group in groupsForStudent(s.id)" :key="group.id" class="badge-gray">{{ group.name }}</span>
                </div>
                <span v-else class="text-xs text-slate-400 dark:text-slate-500">{{ groupCopy.ungrouped }}</span>
              </td>
              <td class="px-5 py-3">
                <span :class="s.is_active ? 'badge-green' : 'badge-gray'">
                  {{ s.is_active ? $t('students.status.active') : $t('students.status.inactive') }}
                </span>
              </td>
              <td class="px-5 py-3 text-right">
                <OverflowMenu :label="$t('refinement.actions_for', { name: displayName(s) })" :items="studentActions(s)" @select="action => action === 'purge' ? purgeStudent(s) : deleteStudent(s.id)" />
              </td>
            </tr>
          </tbody>
        </table>
      </div>

      <div v-if="filtered.length > PAGE_SIZE" class="flex items-center justify-between text-xs font-medium text-slate-500 dark:text-slate-400 px-1 pt-2">
        <span>{{ $t('home.live.showing', { start: page * PAGE_SIZE + 1, end: Math.min((page + 1) * PAGE_SIZE, filtered.length), total: filtered.length }) }}</span>
        <div class="flex gap-2">
          <button @click="page--" :disabled="page === 0" class="px-3 py-1 bg-white dark:bg-slate-800 border border-slate-200 dark:border-slate-700 rounded shadow-sm hover:border-slate-300 dark:hover:border-slate-600 hover:bg-slate-50 dark:hover:bg-slate-700 transition-colors disabled:opacity-50 disabled:pointer-events-none text-slate-700 dark:text-slate-300">{{ $t('btn.prev') }}</button>
          <button @click="page++" :disabled="(page + 1) * PAGE_SIZE >= filtered.length" class="px-3 py-1 bg-white dark:bg-slate-800 border border-slate-200 dark:border-slate-700 rounded shadow-sm hover:border-slate-300 dark:hover:border-slate-600 hover:bg-slate-50 dark:hover:bg-slate-700 transition-colors disabled:opacity-50 disabled:pointer-events-none text-slate-700 dark:text-slate-300">{{ $t('btn.next') }}</button>
        </div>
      </div>
    </template>

    <div v-if="showGroups" class="fixed inset-0 bg-slate-900/50 backdrop-blur-sm flex items-center justify-center z-50 p-4">
      <div class="bg-white dark:bg-slate-900 rounded-lg border border-slate-200 dark:border-slate-800 shadow-xl p-6 w-full max-w-3xl space-y-5 max-h-[85vh] overflow-y-auto">
        <div class="flex items-center justify-between gap-4">
          <div>
            <h3 class="font-semibold text-lg text-slate-900 dark:text-white tracking-tight">{{ groupCopy.manage }}</h3>
            <p class="text-sm text-slate-500 dark:text-slate-400 mt-1">{{ groupCopy.cosmeticHelp }}</p>
          </div>
          <button @click="showGroups = false" class="btn-secondary">{{ groupCopy.close }}</button>
        </div>

        <div class="flex gap-2">
          <input v-model="newGroupName" class="input flex-1" maxlength="80" :placeholder="groupCopy.newName" @keyup.enter="createGroup" />
          <button class="btn-primary" :disabled="groupSaving || !newGroupName.trim()" @click="createGroup">{{ groupCopy.create }}</button>
        </div>

        <div v-if="groups.length === 0" class="text-sm text-slate-500 dark:text-slate-400 border border-dashed border-slate-300 dark:border-slate-700 rounded-md p-5 text-center">{{ groupCopy.none }}</div>

        <div v-for="group in groups" :key="group.id" class="border border-slate-200 dark:border-slate-800 rounded-md p-4 space-y-4">
          <div class="flex flex-wrap gap-2 items-center">
            <input v-model="group.name" class="input flex-1 min-w-48" maxlength="80" />
            <button class="btn-secondary" :disabled="groupSaving" @click="saveGroupName(group)">{{ groupCopy.rename }}</button>
            <OverflowMenu :label="$t('refinement.actions_for', { name: group.name })" :items="[{ id: 'delete', label: groupCopy.delete, destructive: true, disabled: groupSaving }]" @select="deleteGroup(group)" />
          </div>
          <div class="grid sm:grid-cols-2 gap-2 max-h-56 overflow-y-auto pr-1">
            <label v-for="student in students" :key="student.id" class="flex items-center gap-2 px-3 py-2 rounded-md bg-slate-50 dark:bg-slate-800/50 text-sm text-slate-700 dark:text-slate-300">
              <input type="checkbox" :checked="group.member_ids.includes(student.id)" @change="toggleGroupMember(group, student.id)" />
              <span>{{ displayName(student) }}</span>
            </label>
          </div>
          <div class="flex justify-end">
            <button class="btn-primary" :disabled="groupSaving" @click="saveGroupMembers(group)">{{ groupCopy.saveMembers }}</button>
          </div>
        </div>
      </div>
    </div>

    <div v-if="showCreate" class="fixed inset-0 bg-slate-900/50 backdrop-blur-sm flex items-center justify-center z-50 p-4">
      <div class="bg-white dark:bg-slate-900 rounded-lg border border-slate-200 dark:border-slate-800 shadow-xl p-6 w-full max-w-sm space-y-5">
        <h3 class="font-semibold text-lg text-slate-900 dark:text-white tracking-tight">{{ $t('students.modal.title') }}</h3>
        <div class="grid grid-cols-2 gap-4">
          <div>
            <label class="block text-xs font-semibold text-slate-500 dark:text-slate-400 uppercase tracking-wider mb-2">{{ $t('students.modal.first_name') }}</label>
            <input v-model="newName" type="text" class="input shadow-sm" :placeholder="$t('students.modal.first_name_placeholder')" />
          </div>
          <div>
            <label class="block text-xs font-semibold text-slate-500 dark:text-slate-400 uppercase tracking-wider mb-2">{{ $t('students.modal.last_name') }}</label>
            <input v-model="newSurname" type="text" class="input shadow-sm" :placeholder="$t('students.modal.last_name_placeholder')" />
          </div>
        </div>
        <p v-if="createError" class="text-sm font-medium text-rose-600 dark:text-rose-400">{{ createError }}</p>
        <div class="flex justify-end gap-3 pt-2">
          <button @click="showCreate = false" :disabled="creating" class="btn-secondary">{{ $t('btn.cancel') }}</button>
          <button @click="createStudent" :disabled="creating" class="btn-primary">
            {{ creating ? $t('students.modal.btn_creating') : $t('students.modal.btn_create') }}
          </button>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import OverflowMenu from '../components/OverflowMenu.vue'
import UiIcon from '../components/UiIcon.vue'
import { ref, computed, onMounted, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { useAuthStore } from '../stores/auth'
import api from '../api'
import { useToast } from '../composables/useToast'
import { useConfirm } from '../composables/useConfirm'

interface Student {
  id: string
  name: string | null
  surname: string | null
  is_active: boolean
  created_by: string | null
}

interface StudentGroup {
  id: string
  name: string
  member_ids: string[]
}

const PAGE_SIZE = 15
const router = useRouter()
const route = useRoute()
const auth = useAuthStore()
const isDev = computed(() => auth.user?.role === 'dev' && !auth.impersonateUser)
const owners = ref<{ id: string; name: string | null; surname: string | null }[]>([])
const ownerFilter = computed({ get: () => typeof route.query.teacher === 'string' ? route.query.teacher : '', set: teacher => { void router.replace({ query: { ...route.query, teacher: teacher || undefined } }) } })
const ownerCopy = computed(() => locale.value === 'tr' ? { owner: 'Sorumlu', all: 'Tüm sorumlular', unknown: 'Bilinmiyor' } : { owner: 'Owner', all: 'All owners', unknown: 'Unknown' })
function ownerName(id: string | null) { const owner = owners.value.find(item => item.id === id); return owner ? displayName(owner) : ownerCopy.value.unknown }
const students = ref<Student[]>([])
const groups = ref<StudentGroup[]>([])
const search = ref('')
const groupFilter = ref('all')
const page = ref(0)
const toast = useToast()
const confirm = useConfirm()
const { t, locale } = useI18n()

const groupCopy = computed(() => locale.value === 'tr' ? {
  manage: 'Grupları yönet', all: 'Tüm gruplar', ungrouped: 'Grupsuz', noMatch: 'Bu filtrelerle eşleşen öğrenci yok.', groups: 'Gruplar',
  cosmeticHelp: 'Gruplar yalnızca paneli düzenler. Politika uygulamaz veya kaydı değiştirmez.', close: 'Kapat', newName: 'Yeni grup adı', create: 'Grup oluştur',
  none: 'Henüz grup yok.', rename: 'Yeniden adlandır', delete: 'Sil', saveMembers: 'Üyeleri kaydet', createFailed: 'Grup oluşturulamadı', renameFailed: 'Grup yeniden adlandırılamadı',
  membersFailed: 'Grup üyeleri kaydedilemedi', deleteFailed: 'Grup silinemedi', deleteConfirm: (name: string) => `“${name}” grubu silinsin mi? Öğrenciler silinmez.`,
} : {
  manage: 'Manage groups', all: 'All groups', ungrouped: 'Ungrouped', noMatch: 'No students match these filters.', groups: 'Groups',
  cosmeticHelp: 'Groups only organize the dashboard. They do not apply policies or change enrollment.', close: 'Close', newName: 'New group name', create: 'Create group',
  none: 'No groups yet.', rename: 'Rename', delete: 'Delete', saveMembers: 'Save members', createFailed: 'Could not create group', renameFailed: 'Could not rename group',
  membersFailed: 'Could not save group members', deleteFailed: 'Could not delete group', deleteConfirm: (name: string) => `Delete group “${name}”? Students will not be deleted.`,
})

function groupsForStudent(studentId: string): StudentGroup[] {
  return groups.value.filter(group => group.member_ids.includes(studentId))
}

const filtered = computed(() => {
  const q = search.value.trim().toLowerCase()
  return students.value.filter(student => {
    if (isDev.value && ownerFilter.value && student.created_by !== ownerFilter.value) return false
    if (q && !displayName(student).toLowerCase().includes(q)) return false
    if (groupFilter.value === 'ungrouped') return groupsForStudent(student.id).length === 0
    if (groupFilter.value !== 'all') {
      return groups.value.some(group => group.id === groupFilter.value && group.member_ids.includes(student.id))
    }
    return true
  })
})

const paged = computed(() => {
  const start = page.value * PAGE_SIZE
  return filtered.value.slice(start, start + PAGE_SIZE)
})

watch([search, groupFilter, ownerFilter], () => { page.value = 0 })

function displayName(s: { name: string | null; surname: string | null }): string {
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
const purging = ref<string | null>(null)
const showGroups = ref(false)
const newGroupName = ref('')
const groupSaving = ref(false)

async function load() {
  loading.value = true
  try {
    const [studentResponse, groupResponse, teacherResponse] = await Promise.all([
      api.get('/teacher/students'),
      api.get('/teacher/student-groups'),
      isDev.value ? api.get('/dev/teachers', { _skipImpersonate: true }) : Promise.resolve(null),
    ])
    students.value = studentResponse.data.data
    groups.value = groupResponse.data.data
    if (teacherResponse) owners.value = [...teacherResponse.data.data, ...(auth.user ? [auth.user] : [])]
  } catch (e: any) {
    toast.add(t('students.script.err_load'))
  } finally {
    loading.value = false
  }
}

function openGroups() {
  newGroupName.value = ''
  showGroups.value = true
}

async function createGroup() {
  const name = newGroupName.value.trim()
  if (!name) return
  groupSaving.value = true
  try {
    const { data } = await api.post('/teacher/student-groups', { name })
    groups.value.push(data.data)
    groups.value.sort((a, b) => a.name.localeCompare(b.name))
    newGroupName.value = ''
  } catch (e: any) {
    toast.add(e?.response?.data?.detail || groupCopy.value.createFailed)
  } finally {
    groupSaving.value = false
  }
}

async function saveGroupName(group: StudentGroup) {
  const name = group.name.trim()
  if (!name) return
  groupSaving.value = true
  try {
    const { data } = await api.put(`/teacher/student-groups/${group.id}`, { name })
    Object.assign(group, data.data)
    groups.value.sort((a, b) => a.name.localeCompare(b.name))
  } catch (e: any) {
    toast.add(e?.response?.data?.detail || groupCopy.value.renameFailed)
  } finally {
    groupSaving.value = false
  }
}

function toggleGroupMember(group: StudentGroup, studentId: string) {
  if (group.member_ids.includes(studentId)) {
    group.member_ids = group.member_ids.filter(id => id !== studentId)
  } else {
    group.member_ids = [...group.member_ids, studentId]
  }
}

async function saveGroupMembers(group: StudentGroup) {
  groupSaving.value = true
  try {
    const { data } = await api.put(`/teacher/student-groups/${group.id}/members`, {
      student_ids: group.member_ids,
    })
    Object.assign(group, data.data)
  } catch (e: any) {
    toast.add(e?.response?.data?.detail || groupCopy.value.membersFailed)
    await load()
  } finally {
    groupSaving.value = false
  }
}

async function deleteGroup(group: StudentGroup) {
  if (!(await confirm.show(groupCopy.value.deleteConfirm(group.name)))) return
  groupSaving.value = true
  try {
    await api.delete(`/teacher/student-groups/${group.id}`)
    groups.value = groups.value.filter(item => item.id !== group.id)
    if (groupFilter.value === group.id) groupFilter.value = 'all'
  } catch (e: any) {
    toast.add(e?.response?.data?.detail || groupCopy.value.deleteFailed)
  } finally {
    groupSaving.value = false
  }
}

async function createStudent() {
  if (creating.value) return
  creating.value = true
  createError.value = ''
  try {
    const { data } = await api.post<{ data: Student }>('/teacher/students', {
      role: 'student',
      name: newName.value || null,
      surname: newSurname.value || null,
    })
    showCreate.value = false
    newName.value = ''
    newSurname.value = ''
    await router.push(`/students/${data.data.id}`)
  } catch (e: any) {
    createError.value = t('students.script.err_create')
  } finally {
    creating.value = false
  }
}

function studentActions(student: Student) {
  if (isDev.value && !student.is_active) {
    return [{ id: 'purge', label: purging.value === student.id ? t('students.purge.deleting') : t('students.purge.button'), destructive: true, disabled: purging.value !== null }]
  }
  return [{ id: 'delete', label: t('btn.delete'), destructive: true, disabled: deleting.value === student.id }]
}

async function purgeStudent(student: Student) {
  if (purging.value || student.is_active) return
  const name = displayName(student)
  if (!(await confirm.show(t('students.purge.confirm', { name }), t('students.purge.button')))) return
  purging.value = student.id
  try {
    await api.delete(`/teacher/students/${encodeURIComponent(student.id)}/purge`)
    await load()
  } catch {
    toast.add(t('students.purge.error'))
  } finally {
    purging.value = null
  }
}

async function deleteStudent(id: string) {
  if (!(await confirm.show(t('students.script.confirm_delete')))) return
  deleting.value = id
  try {
    await api.delete(`/teacher/students/${id}`)
    await load()
  } catch (e: any) {
    toast.add(t('students.script.err_delete'))
  } finally {
    deleting.value = null
  }
}

onMounted(load)
</script>

<style scoped>
</style>
