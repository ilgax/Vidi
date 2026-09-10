<template>
  <div class="space-y-6">
    <h2 class="text-xl font-semibold text-slate-900 dark:text-white tracking-tight">{{ $t('impersonate.title') }}</h2>

    <div class="bg-white dark:bg-slate-900 p-5 rounded-md border border-slate-200 dark:border-slate-800 shadow-sm">
      <input
        v-model="search"
        type="search"
        :placeholder="$t('impersonate.search')"
        class="input w-full max-w-md shadow-sm"
      />
    </div>

    <div v-if="loading" class="space-y-3">
      <div class="skeleton h-8 w-48 rounded-md"></div>
      <div v-for="i in 4" :key="i" class="skeleton h-12 w-full rounded-md shadow-sm"></div>
    </div>

    <template v-else>
      <!-- Teachers -->
      <div v-if="filteredTeachers.length > 0" class="space-y-3">
        <h3 class="text-xs font-semibold text-slate-500 dark:text-slate-400 uppercase tracking-wider">{{ $t('impersonate.teachers') }}</h3>
        <div class="overflow-hidden bg-white dark:bg-slate-900 border border-slate-200 dark:border-slate-800 rounded-md shadow-sm">
          <table class="w-full text-sm text-left">
            <tbody class="divide-y divide-slate-100 dark:divide-slate-800/50">
              <tr v-for="u in filteredTeachers" :key="u.id" class="hover:bg-slate-50 dark:hover:bg-slate-800/40 transition-colors">
                <td class="px-5 py-3 font-medium text-slate-900 dark:text-slate-100">{{ displayName(u) }}</td>
                <td class="px-5 py-3 w-32">
                  <span :class="u.is_active ? 'badge-green' : 'badge-gray'">{{ u.is_active ? $t('impersonate.active') : $t('impersonate.disabled') }}</span>
                </td>
                <td class="px-5 py-3 text-right w-32">
                  <button
                    v-if="u.is_active && auth.impersonateUser?.id !== u.id"
                    @click="impersonate(u)"
                    class="text-xs font-medium text-blue-600 dark:text-blue-400 hover:text-blue-800 dark:hover:text-blue-300 transition-colors"
                  >
                    {{ $t('impersonate.btn_impersonate') }}
                  </button>
                  <button
                    v-else-if="!u.is_active && u.can_purge && auth.effectiveRole === 'dev'"
                    @click="deleteTeacher(u)"
                    :disabled="!!purgingTeacherId"
                    class="text-xs font-semibold text-rose-600 dark:text-rose-400 disabled:opacity-50"
                  >{{ purgingTeacherId === u.id ? $t('impersonate.purge.deleting') : $t('teachers.purge.button') }}</button>
                  <span v-else class="text-xs font-semibold text-slate-500 dark:text-slate-400">{{ u.is_active ? $t('impersonate.active') : $t('impersonate.disabled') }}</span>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>

      <!-- Students -->
      <div v-if="filteredStudents.length > 0" class="space-y-3 pt-2">
        <h3 class="text-xs font-semibold text-slate-500 dark:text-slate-400 uppercase tracking-wider">{{ $t('impersonate.students') }}</h3>
        <div class="overflow-hidden bg-white dark:bg-slate-900 border border-slate-200 dark:border-slate-800 rounded-md shadow-sm">
          <table class="w-full text-sm text-left">
            <tbody class="divide-y divide-slate-100 dark:divide-slate-800/50">
              <tr v-for="u in filteredStudents" :key="u.id" class="hover:bg-slate-50 dark:hover:bg-slate-800/40 transition-colors">
                <td class="px-5 py-3 font-medium text-slate-900 dark:text-slate-100">{{ displayName(u) }}</td>
                <td class="px-5 py-3 w-32">
                  <span :class="u.is_active ? 'badge-green' : 'badge-gray'">{{ u.is_active ? $t('impersonate.active') : $t('impersonate.disabled') }}</span>
                </td>
                <td class="px-5 py-3 text-right w-32">
                  <button
                    v-if="u.is_active && auth.impersonateUser?.id !== u.id"
                    @click="impersonate(u)"
                    class="text-xs font-medium text-blue-600 dark:text-blue-400 hover:text-blue-800 dark:hover:text-blue-300 transition-colors"
                  >
                    {{ $t('impersonate.btn_impersonate') }}
                  </button>
                  <button
                    v-else-if="!u.is_active && auth.effectiveRole === 'dev'"
                    @click="purgeStudent(u)"
                    :disabled="purgingStudentId === u.id"
                    class="text-xs font-semibold text-rose-600 dark:text-rose-400 hover:text-rose-800 dark:hover:text-rose-300 transition-colors disabled:opacity-50"
                  >
                    {{ purgingStudentId === u.id ? $t('impersonate.purge.deleting') : $t('impersonate.purge.button') }}
                  </button>
                  <span v-else class="text-xs font-semibold text-slate-500 dark:text-slate-400">{{ u.is_active ? $t('impersonate.active') : $t('impersonate.disabled') }}</span>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>

      <div v-if="filteredTeachers.length === 0 && filteredStudents.length === 0" class="text-sm text-slate-500 dark:text-slate-400 italic bg-white dark:bg-slate-900 p-6 rounded-md border border-slate-200 dark:border-slate-800 shadow-sm text-center">
        {{ $t('impersonate.empty', { search }) }}
      </div>
    </template>
  </div>
</template>

<script setup lang="ts">
import { useTeacherPurge } from '../composables/useTeacherPurge'
import { ref, computed, onMounted } from 'vue'
import { useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import api from '../api'
import { useAuthStore } from '../stores/auth'
import { useToast } from '../composables/useToast'
import { useConfirm } from '../composables/useConfirm'

interface UserSummary {
  id: string
  name: string | null
  surname: string | null
  role: string
  is_active: boolean
  student_count: number
  can_purge: boolean
}

const { purgingTeacherId, purgeTeacher } = useTeacherPurge()
const auth = useAuthStore()
const router = useRouter()
const toast = useToast()
const confirm = useConfirm()
const { t } = useI18n()
const users = ref<UserSummary[]>([])
const loading = ref(true)
const search = ref('')
const purgingStudentId = ref<string | null>(null)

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
  return u.name ?? u.surname ?? t('impersonate.script.unnamed')
}

function impersonate(u: UserSummary) {
  if (!u.is_active) return
  auth.startImpersonating(u)
  router.push('/')
}

async function deleteTeacher(u: UserSummary) {
  if (await purgeTeacher(u, displayName(u))) {
    users.value = users.value.filter(item => item.id !== u.id)
  }
}

async function purgeStudent(u: UserSummary) {
  const name = displayName(u)
  if (!(await confirm.show(
    t('impersonate.purge.confirm', { name }),
    t('impersonate.purge.button'),
  ))) return
  purgingStudentId.value = u.id
  try {
    await api.delete(`/teacher/students/${encodeURIComponent(u.id)}/purge`)
    users.value = users.value.filter((candidate) => candidate.id !== u.id)
    toast.add(t('impersonate.purge.success'))
  } catch {
    toast.add(t('impersonate.purge.error'))
  } finally {
    purgingStudentId.value = null
  }
}

onMounted(async () => {
  try {
    const { data } = await api.get('/dev/users')
    users.value = data.data
  } catch (e: any) {
    toast.add(t('impersonate.script.err_load'))
  } finally {
    loading.value = false
  }
})
</script>

<style scoped>
</style>
