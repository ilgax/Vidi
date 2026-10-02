<template>
  <section class="bg-white dark:bg-slate-900 border border-slate-200 dark:border-slate-800 shadow-sm rounded-md p-6 space-y-5">
    <div class="space-y-1">
      <h3 class="section-title">{{ t('account.branding.title') }}</h3>
      <p class="text-xs font-medium text-slate-600 dark:text-slate-400 leading-relaxed">{{ t('account.branding.description') }}</p>
    </div>

    <p v-if="loading" class="text-sm text-slate-500" role="status">{{ t('account.branding.loading') }}</p>
    <template v-else-if="loadFailed">
      <p class="text-sm text-rose-600" role="alert">{{ t('account.branding.err_load') }}</p>
      <button type="button" class="btn-secondary" @click="load">{{ t('account.branding.retry') }}</button>
    </template>
    <div v-else class="space-y-3">
      <div v-for="slot in slots" :key="slot.kind" class="flex gap-4 rounded-md border border-slate-200 dark:border-slate-800 p-4">
        <div class="w-24 shrink-0 aspect-[683/1000] overflow-hidden rounded-lg border border-slate-200 dark:border-slate-800 bg-slate-50 dark:bg-slate-950/40">
          <img v-if="branding[slot.field]" :src="branding[slot.field] ?? undefined" :alt="t(`account.branding.${slot.key}.title`)" class="h-full w-full object-cover" />
          <div v-else class="flex h-full w-full flex-col items-center justify-center gap-1.5 px-2 text-center text-slate-400 dark:text-slate-500">
            <UiIcon name="image" />
            <span class="text-[11px] font-medium leading-tight">{{ t('account.branding.app_default') }}</span>
          </div>
        </div>
        <div class="flex min-w-0 flex-1 flex-col gap-3">
          <div class="space-y-1">
            <p class="text-sm font-semibold text-slate-900 dark:text-slate-100">{{ t(`account.branding.${slot.key}.title`) }}</p>
            <p v-if="te(`account.branding.${slot.key}.help`)" class="text-xs text-slate-500 dark:text-slate-400 leading-relaxed">{{ t(`account.branding.${slot.key}.help`) }}</p>
          </div>
          <input :ref="el => (inputs[slot.kind] = el as HTMLInputElement | null)" type="file" accept="image/png,image/jpeg,image/gif,image/webp" class="hidden" :aria-label="t(`account.branding.${slot.key}.title`)" @change="upload(slot.kind, $event)" />
          <div class="mt-auto flex flex-wrap gap-2">
            <button type="button" class="btn-secondary" :disabled="busy !== null" @click="inputs[slot.kind]?.click()">
              {{ busy === slot.kind ? t('account.branding.btn_uploading') : t(branding[slot.field] ? 'account.branding.btn_replace' : 'account.branding.btn_upload') }}
            </button>
            <button v-if="branding[slot.field]" type="button" class="btn-secondary" :disabled="busy !== null" @click="reset(slot.kind)">{{ t('account.branding.btn_reset') }}</button>
          </div>
        </div>
      </div>
    </div>
    <p class="text-xs text-slate-500 dark:text-slate-400">{{ t('account.branding.formats') }}</p>

    <div v-if="!loading && !loadFailed" class="space-y-2 border-t border-slate-100 dark:border-slate-800 pt-4">
      <p class="text-sm font-semibold text-slate-900 dark:text-slate-100">{{ t('account.branding.launcher.title') }}</p>
      <p class="text-xs text-slate-500 dark:text-slate-400 leading-relaxed">
        {{ branding.launcher_icon ? t('account.branding.launcher.custom', { key: branding.launcher_icon }) : t('account.branding.launcher.default') }}
      </p>
      <form v-if="canSetLauncherIcon" class="flex flex-wrap items-center gap-2" @submit.prevent="saveLauncherIcon()">
        <label for="branding-launcher-icon" class="sr-only">{{ t('account.branding.launcher.key_label') }}</label>
        <input id="branding-launcher-icon" v-model="launcherKey" type="text" maxlength="40" pattern="[a-z0-9_]{1,40}" class="input w-56" :placeholder="$t('account.branding.launcher.key_placeholder')" :disabled="busy !== null" />
        <button type="submit" class="btn-secondary" :disabled="busy !== null || !launcherKey || launcherKey === branding.launcher_icon">{{ t('account.branding.launcher.btn_save') }}</button>
        <button v-if="branding.launcher_icon" type="button" class="btn-secondary" :disabled="busy !== null" @click="saveLauncherIcon(null)">{{ t('account.branding.btn_reset') }}</button>
        <p class="w-full text-xs text-slate-500 dark:text-slate-400">{{ t('account.branding.launcher.dev_help') }}</p>
      </form>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../api'
import { useToast } from '../composables/useToast'
import { useAuthStore } from '../stores/auth'
import UiIcon from './UiIcon.vue'

type BrandingKind = 'home-image' | 'lock-image' | 'app-block-image'
type BrandingField = 'home_image_url' | 'lock_image_url' | 'app_block_image_url'
interface Branding { home_image_url: string | null; lock_image_url: string | null; app_block_image_url: string | null; launcher_icon: string | null }

const slots: { kind: BrandingKind; key: string; field: BrandingField }[] = [
  { kind: 'home-image', key: 'home_image', field: 'home_image_url' },
  { kind: 'lock-image', key: 'lock_image', field: 'lock_image_url' },
  { kind: 'app-block-image', key: 'app_block_image', field: 'app_block_image_url' },
]

const { t, te } = useI18n()
const toast = useToast()
const branding = reactive<Branding>({ home_image_url: null, lock_image_url: null, app_block_image_url: null, launcher_icon: null })
const auth = useAuthStore()
// Launcher icons ship inside the app, so only a developer acting as the
// teacher may point their branding at one.
const canSetLauncherIcon = computed(() => auth.user?.role === 'dev' && !!auth.impersonateUser)
const launcherKey = ref('')
const inputs: Record<string, HTMLInputElement | null> = {}
const loading = ref(true)
const loadFailed = ref(false)
const busy = ref<BrandingKind | 'launcher-icon' | null>(null)

function apply(data: Branding) {
  branding.launcher_icon = data.launcher_icon ?? null
  launcherKey.value = data.launcher_icon ?? ''
  branding.home_image_url = data.home_image_url
  branding.lock_image_url = data.lock_image_url
  branding.app_block_image_url = data.app_block_image_url
}

async function load() {
  loading.value = true
  loadFailed.value = false
  try {
    const { data } = await api.get('/teacher/branding')
    apply(data.data)
  } catch {
    loadFailed.value = true
  } finally {
    loading.value = false
  }
}

async function upload(kind: BrandingKind, event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  // Reset immediately so selecting the same file again still emits change.
  input.value = ''
  if (!file || busy.value) return
  const formData = new FormData()
  formData.append('file', file)
  busy.value = kind
  try {
    const { data } = await api.post(`/teacher/branding/${kind}`, formData)
    apply(data.data)
    toast.add(t('account.branding.msg_saved'), 'success')
  } catch (e: any) {
    toast.add(t(e?.response?.status === 400 ? 'account.branding.err_invalid' : 'account.branding.err_upload'))
  } finally {
    busy.value = null
  }
}

async function reset(kind: BrandingKind) {
  if (busy.value) return
  busy.value = kind
  try {
    const { data } = await api.delete(`/teacher/branding/${kind}`)
    apply(data.data)
    toast.add(t('account.branding.msg_reset'), 'success')
  } catch {
    toast.add(t('account.branding.err_reset'))
  } finally {
    busy.value = null
  }
}

async function saveLauncherIcon(value?: string | null) {
  const key = value === undefined ? launcherKey.value.trim() : value
  if (busy.value) return
  busy.value = 'launcher-icon'
  try {
    const { data } = await api.put('/teacher/branding/launcher-icon', { key })
    apply(data.data)
    toast.add(t(key ? 'account.branding.launcher.msg_saved' : 'account.branding.msg_reset'), 'success')
  } catch {
    toast.add(t('account.branding.launcher.err_save'))
  } finally {
    busy.value = null
  }
}

onMounted(load)
</script>
