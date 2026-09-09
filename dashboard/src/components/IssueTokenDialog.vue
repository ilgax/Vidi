<template>
  <div class="fixed inset-0 bg-slate-900/50 backdrop-blur-sm flex items-center justify-center z-50 p-4" @keydown.esc="cancel">
    <form ref="dialog" role="dialog" aria-modal="true" aria-labelledby="issue-token-title" :aria-busy="issuing" tabindex="-1" class="bg-white dark:bg-slate-900 rounded-lg border border-slate-200 dark:border-slate-800 shadow-xl p-6 w-full max-w-sm space-y-5" @submit.prevent="issueToken" @keydown.tab="trapFocus">
      <h3 id="issue-token-title" class="font-semibold text-lg text-slate-900 dark:text-white tracking-tight">{{ $t('tokens.modal.issue.title') }}</h3>
      <div>
        <label v-if="!studentId" for="issue-student" class="block text-xs font-semibold text-slate-500 dark:text-slate-400 uppercase tracking-wider mb-2">{{ $t('tokens.modal.issue.student') }}</label>
        <p v-if="studentId" class="font-medium text-slate-900 dark:text-slate-100">{{ studentName }}</p>
        <select v-else id="issue-student" v-model="selectedStudentId" required :disabled="issuing" class="input shadow-sm" autofocus>
          <option value="">{{ $t('tokens.modal.issue.select_student') }}</option>
          <option v-for="student in students" :key="student.id" :value="student.id">{{ [student.name, student.surname].filter(Boolean).join(' ') || $t('tokens.script.unnamed') }}</option>
        </select>
      </div>
      <div>
        <label for="issue-expiration" class="block text-xs font-semibold text-slate-500 dark:text-slate-400 uppercase tracking-wider mb-2">{{ $t('tokens.modal.issue.expires_in') }}</label>
        <input id="issue-expiration" v-model.number="expiresIn" type="number" min="1" max="10080" step="1" required :disabled="issuing" :autofocus="!!studentId" class="input shadow-sm" />
      </div>
      <p v-if="error" role="alert" class="text-sm font-medium text-rose-600 dark:text-rose-400">{{ error }}</p>
      <div class="flex justify-end gap-3 pt-2">
        <button type="button" :disabled="issuing" class="btn-secondary" @click="cancel">{{ $t('btn.cancel') }}</button>
        <button type="submit" :disabled="issuing || !effectiveStudentId || !validExpiration(expiresIn)" class="btn-primary">{{ issuing ? $t('tokens.modal.issue.btn_issuing') : $t('tokens.modal.issue.btn_issue') }}</button>
      </div>
    </form>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, onBeforeUnmount, ref } from 'vue'
import { useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import api from '../api'
import { validExpiration, type EnrollmentToken } from '../enrollmentToken'

const props = defineProps<{
  studentId?: string
  studentName?: string
  students?: { id: string; name: string | null; surname: string | null }[]
}>()
const emit = defineEmits<{ close: [] }>()
const router = useRouter()
const { t } = useI18n()
const selectedStudentId = ref('')
const effectiveStudentId = computed(() => props.studentId || selectedStudentId.value)
const expiresIn = ref(15)
const issuing = ref(false)
const error = ref('')
const dialog = ref<HTMLFormElement | null>(null)
let opener: HTMLElement | null = null

function focusable() {
  return Array.from(dialog.value?.querySelectorAll<HTMLElement>('input:not(:disabled), select:not(:disabled), button:not(:disabled)') ?? [])
}

function trapFocus(event: KeyboardEvent) {
  const controls = focusable()
  const first = controls[0]
  const last = controls[controls.length - 1]
  if (!first || (event.shiftKey && document.activeElement === first) || (!event.shiftKey && document.activeElement === last)) {
    event.preventDefault()
    ;(event.shiftKey ? last : first)?.focus()
  }
}

onMounted(() => {
  opener = document.activeElement instanceof HTMLElement ? document.activeElement : null
  focusable()[0]?.focus()
})
onBeforeUnmount(() => {
  if (opener?.isConnected) opener.focus()
})

function cancel() {
  if (!issuing.value) emit('close')
}

async function issueToken() {
  if (issuing.value || !effectiveStudentId.value || !validExpiration(expiresIn.value)) return
  issuing.value = true
  error.value = ''
  try {
    const { data } = await api.post<{ data: EnrollmentToken }>('/teacher/tokens', {
      student_id: effectiveStudentId.value,
      expires_in_minutes: expiresIn.value,
    })
    await router.push(`/tokens/${data.data.id}`)
    emit('close')
  } catch {
    error.value = t('tokens.script.err_issue')
  } finally {
    issuing.value = false
  }
}
</script>
