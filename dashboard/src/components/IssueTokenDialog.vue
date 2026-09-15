<template>
  <div class="fixed inset-0 bg-slate-900/50 backdrop-blur-sm flex items-center justify-center z-50 p-4" @keydown.esc="cancel">
    <form ref="dialog" role="dialog" aria-modal="true" aria-labelledby="issue-token-title" :aria-busy="issuing" tabindex="-1" class="bg-white dark:bg-slate-900 rounded-lg border border-slate-200 dark:border-slate-800 shadow-xl p-6 w-full max-w-lg max-h-[90dvh] overflow-y-auto space-y-5" @submit.prevent="issueToken" @keydown.tab="trapFocus">
      <h3 id="issue-token-title" class="font-semibold text-lg text-slate-900 dark:text-white tracking-tight">{{ copy.enroll }}</h3>
      <div>
        <label v-if="!studentId" for="issue-student" class="block text-xs font-semibold text-slate-500 dark:text-slate-400 uppercase tracking-wider mb-2">{{ $t('tokens.modal.issue.student') }}</label>
        <p v-if="studentId" class="font-medium text-slate-900 dark:text-slate-100">{{ studentName }}</p>
        <select v-else id="issue-student" v-model="selectedStudentId" required :disabled="issuing" class="input shadow-sm" autofocus>
          <option value="">{{ $t('tokens.modal.issue.select_student') }}</option>
          <option v-for="student in students" :key="student.id" :value="student.id">{{ [student.name, student.surname].filter(Boolean).join(' ') || $t('tokens.script.unnamed') }}</option>
        </select>
      </div>
      <fieldset :disabled="issuing" class="space-y-2">
        <legend class="text-xs font-semibold text-slate-500 uppercase tracking-wider mb-2">{{ copy.platform }}</legend>
        <div class="flex flex-wrap gap-5">
          <label class="flex items-center gap-2 text-sm"><input v-model="targetPlatform" type="radio" name="target-platform" value="android" />{{ copy.android }}</label>
          <label class="flex items-center gap-2 text-sm"><input v-model="targetPlatform" type="radio" name="target-platform" value="ios" />{{ copy.ios }}</label>
        </div>
      </fieldset>
      <div>
        <label for="issue-expiration" class="block text-xs font-semibold text-slate-500 dark:text-slate-400 uppercase tracking-wider mb-2">{{ $t('tokens.modal.issue.expires_in') }}</label>
        <input id="issue-expiration" v-model.number="expiresIn" type="number" min="1" max="10080" step="1" required :disabled="issuing" :autofocus="!!studentId" class="input shadow-sm" />
      </div>
      <section v-if="developer && targetPlatform === 'ios'" class="space-y-3 border-t border-slate-200 dark:border-slate-800 pt-4">
        <h4 class="text-sm font-semibold">{{ copy.title }}</h4>
        <p v-if="dnsLoading" role="status" class="text-sm">{{ copy.loading }}</p>
        <p v-if="dnsError" role="alert" class="text-sm text-rose-600">{{ dnsError }}</p>
        <button v-if="dnsError" type="button" class="btn-secondary" @click="loadDNS">{{ copy.retry }}</button>
        <template v-if="dnsDefaults && dnsDraft">
          <p class="text-sm">{{ customized ? copy.custom : copy.default }}</p>
          <p v-if="!customized" class="text-xs text-slate-500">{{ copy.defaultHelp }}</p>
          <details>
            <summary class="cursor-pointer text-sm font-medium">{{ copy.customize }}</summary>
            <div class="space-y-4 mt-4">
              <IOSDNSConfigEditor :model-value="dnsDraft" :server-url="dnsDefaults.managed_server_url" :disabled="issuing" @update:model-value="dnsDraft = $event; customized = true" />
              <button type="button" class="btn-secondary" :disabled="issuing" @click="resetDNS">{{ copy.reset }}</button>
            </div>
          </details>
        </template>
      </section>
      <p v-if="error" role="alert" class="text-sm font-medium text-rose-600 dark:text-rose-400">{{ error }}</p>
      <div class="flex justify-end gap-3 pt-2">
        <button type="button" :disabled="issuing" class="btn-secondary" @click="cancel">{{ $t('btn.cancel') }}</button>
        <button type="submit" :disabled="issuing || !effectiveStudentId || !validExpiration(expiresIn) || (developer && targetPlatform === 'ios' && (!dnsDefaults || dnsLoading))" class="btn-primary">{{ issuing ? $t('tokens.modal.issue.btn_issuing') : $t('tokens.modal.issue.btn_issue') }}</button>
      </div>
    </form>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, onBeforeUnmount, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import api from '../api'
import IOSDNSConfigEditor from './IOSDNSConfigEditor.vue'
import {cloneDNS, dnsCopy, dnsValidationError, type IOSDNSConfig, type IOSDNSDefaults} from '../iosDnsConfig'
import { validExpiration, type EnrollmentToken } from '../enrollmentToken'

const props = defineProps<{
  developer?: boolean
  studentId?: string
  studentName?: string
  students?: { id: string; name: string | null; surname: string | null }[]
}>()
const emit = defineEmits<{ close: [] }>()
const router = useRouter()
const { t, locale } = useI18n()
const copy = computed(() => dnsCopy(locale.value))
const targetPlatform = ref<'android' | 'ios'>('android')
const dnsDefaults = ref<IOSDNSDefaults | null>(null)
const dnsDraft = ref<IOSDNSConfig | null>(null)
const customized = ref(false), dnsLoading = ref(false), dnsError = ref('')
async function loadDNS() {
  dnsLoading.value = true; dnsError.value = ''
  try { const {data} = await api.get('/teacher/ios-dns-config'); dnsDefaults.value = data.data; resetDNS() }
  catch { dnsError.value = copy.value.failed } finally { dnsLoading.value = false }
}
function resetDNS() {
  if (dnsDefaults.value) dnsDraft.value = cloneDNS(dnsDefaults.value.config)
  customized.value = false
}
watch(targetPlatform, platform => { if (props.developer && platform === 'ios' && !dnsDefaults.value) void loadDNS() })
const selectedStudentId = ref('')
const effectiveStudentId = computed(() => props.studentId || selectedStudentId.value)
const expiresIn = ref(15)
const issuing = ref(false)
const error = ref('')
const dialog = ref<HTMLFormElement | null>(null)
let opener: HTMLElement | null = null

function focusable() {
  return Array.from(dialog.value?.querySelectorAll<HTMLElement>('input:not(:disabled), select:not(:disabled), button:not(:disabled), summary, textarea:not(:disabled)') ?? []).filter(el => {
    if (el instanceof HTMLInputElement && el.type === 'radio' && !el.checked) return false
    for (let parent = el.parentElement; parent && parent !== dialog.value; parent = parent.parentElement) {
      if (parent.tagName === 'DETAILS' && !parent.hasAttribute('open') && parent.firstElementChild !== el) return false
    }
    return true
  })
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
  if (props.developer && targetPlatform.value === 'ios' && (!dnsDefaults.value || dnsLoading.value)) return
  issuing.value = true
  error.value = ''
  try {
    const { data } = await api.post<{ data: EnrollmentToken }>('/teacher/tokens', {
      student_id: effectiveStudentId.value,
      target_platform: targetPlatform.value,
      ...(props.developer && targetPlatform.value === 'ios' && customized.value ? {ios_dns_config: dnsDraft.value} : {}),
      expires_in_minutes: expiresIn.value,
    })
    await router.push(`/tokens/${data.data.id}`)
    emit('close')
  } catch (cause) {
    error.value = dnsValidationError(cause, t('tokens.script.err_issue'))
  } finally {
    issuing.value = false
  }
}
</script>
