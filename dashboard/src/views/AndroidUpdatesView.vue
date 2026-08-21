<template>
  <div class="space-y-6">
    <div class="flex flex-wrap items-center justify-between gap-4">
      <div>
        <h2 class="text-xl font-semibold tracking-tight text-slate-900 dark:text-white">{{ $t('android_updates.title') }}</h2>
        <p class="mt-1 max-w-2xl text-sm text-slate-500 dark:text-slate-400">{{ $t('android_updates.description') }}</p>
      </div>
      <button
        type="button"
        class="btn-secondary"
        :disabled="loading"
        @click="loadPolicy"
      >{{ $t('btn.refresh') }}</button>
    </div>

    <section class="space-y-6 rounded-md border border-slate-200 bg-white p-6 shadow-sm dark:border-slate-800 dark:bg-slate-900">
      <div v-if="loading" class="space-y-4">
        <div class="skeleton h-5 w-56 rounded-md"></div>
        <div class="skeleton h-12 w-full rounded-md"></div>
        <div class="skeleton h-5 w-64 rounded-md"></div>
      </div>

      <div v-else-if="loadError" class="space-y-3" role="alert">
        <p class="text-sm font-medium text-rose-600 dark:text-rose-400">{{ loadError }}</p>
        <button type="button" class="btn-secondary" @click="loadPolicy">{{ $t('btn.retry') }}</button>
      </div>

      <template v-else-if="policy">
        <div class="space-y-2 border-b border-slate-100 pb-5 dark:border-slate-800">
          <p class="text-xs font-semibold uppercase tracking-wider text-slate-500 dark:text-slate-400">{{ $t('android_updates.latest.label') }}</p>
          <p v-if="policy.latest_release !== null && policy.latest_version_code !== null" class="text-2xl font-bold tabular-nums text-slate-900 dark:text-white">
            {{ policy.latest_release }} <span class="text-base font-semibold text-slate-500 dark:text-slate-400">({{ policy.latest_version_code }})</span>
          </p>
          <p v-else class="text-sm font-medium text-slate-600 dark:text-slate-300">{{ $t('android_updates.latest.unknown') }}</p>
          <p class="text-xs text-slate-500 dark:text-slate-400">{{ $t('android_updates.latest.automatic') }}</p>
        </div>

        <div class="space-y-3">
          <div>
            <label for="android-minimum-version" class="block text-xs font-semibold uppercase tracking-wider text-slate-500 dark:text-slate-400">{{ $t('android_updates.minimum.label') }}</label>
            <p class="mt-1 text-sm text-slate-600 dark:text-slate-300">{{ $t('android_updates.minimum.description') }}</p>
          </div>
          <input
            id="android-minimum-version"
            v-model="minimumInput"
            type="number"
            min="0"
            step="1"
            inputmode="numeric"
            class="input w-full max-w-xs shadow-sm"
            :aria-describedby="'android-minimum-help'"
          />
          <p v-if="validationError" id="android-minimum-help" class="text-sm font-medium text-rose-600 dark:text-rose-400" role="alert">{{ validationError }}</p>
          <p v-else id="android-minimum-help" class="text-sm leading-relaxed text-slate-600 dark:text-slate-300">{{ $t(summary.key, summary.params) }}</p>
        </div>

        <p v-if="saveError" class="text-sm font-medium text-rose-600 dark:text-rose-400" role="alert">{{ saveError }}</p>
        <div class="flex justify-end border-t border-slate-100 pt-5 dark:border-slate-800">
          <button
            type="button"
            class="btn-primary"
            :disabled="saving || !canSave"
            @click="savePolicy"
          >{{ saving ? $t('btn.saving') : $t('btn.save') }}</button>
        </div>
      </template>
    </section>
  </div>
</template>

<script setup lang="ts">
import {computed, onMounted, ref} from 'vue'
import {useI18n} from 'vue-i18n'
import api from '../api'
import {androidPolicySummary, type AndroidUpdatePolicyData, validateAndroidMinimum} from '../androidUpdatePolicy'
import {useConfirm} from '../composables/useConfirm'
import {useToast} from '../composables/useToast'

const {t} = useI18n()
const confirm = useConfirm()
const toast = useToast()
const policy = ref<AndroidUpdatePolicyData | null>(null)
const minimumInput = ref<string | number>('0')
const loading = ref(true)
const saving = ref(false)
const loadError = ref('')
const saveError = ref('')

const currentMinimum = computed(() => policy.value?.minimum_version_code ?? 0)
const latestVersionCode = computed(() => policy.value?.latest_version_code ?? null)
const validation = computed(() => validateAndroidMinimum(String(minimumInput.value), latestVersionCode.value))
const validationError = computed(() => {
  const error = validation.value.error
  if (!error) return ''
  return t(`android_updates.validation.${error}`)
})
const summary = computed(() => androidPolicySummary(latestVersionCode.value, validation.value.value ?? currentMinimum.value))
const canSave = computed(() => validation.value.error === null && validation.value.value !== currentMinimum.value)

function normalizePolicy(value: unknown): AndroidUpdatePolicyData | null {
  if (!value || typeof value !== 'object') return null
  const raw = value as Record<string, unknown>
  const latestRelease = raw.latest_release === null || typeof raw.latest_release === 'string' ? raw.latest_release : null
  const latestVersionCode = raw.latest_version_code === null || (typeof raw.latest_version_code === 'number' && Number.isSafeInteger(raw.latest_version_code) && raw.latest_version_code >= 0)
    ? raw.latest_version_code
    : null
  const minimumVersionCode = raw.minimum_version_code
  if (typeof minimumVersionCode !== 'number' || !Number.isSafeInteger(minimumVersionCode) || minimumVersionCode < 0) return null
  return {
    latest_release: latestRelease as string | null,
    latest_version_code: latestVersionCode as number | null,
    minimum_version_code: minimumVersionCode,
  }
}

async function loadPolicy(): Promise<void> {
  loading.value = true
  loadError.value = ''
  saveError.value = ''
  try {
    const {data} = await api.get('/teacher/android-update-policy')
    const next = normalizePolicy(data?.data)
    if (!next) throw new Error('invalid policy response')
    policy.value = next
    minimumInput.value = String(next.minimum_version_code)
  } catch {
    loadError.value = t('android_updates.script.err_load')
  } finally {
    loading.value = false
  }
}

async function savePolicy(): Promise<void> {
  const nextMinimum = validation.value.value
  if (nextMinimum === null || validation.value.error !== null || nextMinimum === currentMinimum.value) return

  if (nextMinimum > currentMinimum.value) {
    const confirmed = await confirm.show(
      t('android_updates.confirm.message', {from: currentMinimum.value, to: nextMinimum}),
      t('android_updates.confirm.ok'),
      t('btn.cancel'),
    )
    if (!confirmed) return
  }

  saving.value = true
  saveError.value = ''
  try {
    const {data} = await api.put('/teacher/android-update-policy', {minimum_version_code: nextMinimum})
    const next = normalizePolicy(data?.data)
    if (!next) throw new Error('invalid policy response')
    policy.value = next
    minimumInput.value = String(next.minimum_version_code)
    toast.add(t('android_updates.script.saved'), 'success')
  } catch {
    saveError.value = t('android_updates.script.err_save')
  } finally {
    saving.value = false
  }
}

onMounted(loadPolicy)
</script>
