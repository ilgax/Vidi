<template>
  <div class="login-page">
    <aside class="login-story"><div class="brand-lockup"><span class="brand-mark"><UiIcon name="eye" /></span><span class="brand-name">Vidi</span></div><div class="login-story-copy"><p class="eyebrow">{{ $t('console.control_center') }}</p><h2>{{ $t('console.login_headline') }}</h2><p>{{ $t('console.login_description') }}</p><div class="login-orbit" aria-hidden="true"><div class="orbit-center"><UiIcon name="eye" /></div><span class="orbit-node node-one"><UiIcon name="device" /></span><span class="orbit-node node-two"><UiIcon name="shield" /></span><span class="orbit-node node-three"><UiIcon name="globe" /></span></div></div><span class="login-story-footer">{{ $t('console.login_footer') }}</span></aside>
    <div class="login-form-side"><div class="login-form space-y-7">
      <div class="space-y-3">
        <div class="inline-flex items-center justify-center w-12 h-12 rounded-xl bg-brand-600 shadow-md">
          <svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="white" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <path d="M2 12s3-7 10-7 10 7 10 7-3 7-10 7-10-7-10-7z"/>
            <circle cx="12" cy="12" r="3"/>
          </svg>
        </div>
        <h1 class="text-xl font-bold text-slate-900 dark:text-white tracking-tight">{{ $t('console.welcome_back') }}</h1>
        <p class="text-xs text-slate-500 dark:text-slate-400">{{ $t('login.subtitle') }}</p>
      </div>

      <form @submit.prevent="submit" class="space-y-5">
        <div>
          <label for="login-name" class="block text-xs font-semibold text-slate-500 dark:text-slate-400 uppercase tracking-wider mb-2">{{ $t('login.name_label') }}</label>
          <input
            id="login-name"
            v-model="name"
            type="text"
            required
            maxlength="100"
            autocomplete="username"
            class="input shadow-sm w-full"
            :placeholder="$t('login.name_placeholder')"
          />
        </div>
        <div>
          <label for="login-password" class="block text-xs font-semibold text-slate-500 dark:text-slate-400 uppercase tracking-wider mb-2">{{ $t('login.password_label') }}</label>
          <input
            id="login-password"
            v-model="password"
            type="password"
            required
            autocomplete="current-password"
            class="input shadow-sm w-full"
            placeholder="••••••••"
          />
        </div>

        <p v-if="error" class="text-sm font-medium text-rose-600 dark:text-rose-400 bg-rose-50 dark:bg-rose-900/10 border border-rose-100 dark:border-rose-800/30 p-3 rounded-lg">{{ error }}</p>

        <button
          type="submit"
          :disabled="loading || passkeyLoading"
          class="w-full btn-primary py-2.5 text-sm"
        >
          {{ loading ? $t('login.btn_signing_in') : $t('login.btn_sign_in') }}
        </button>
      </form>

      <div class="flex items-center gap-3">
        <div class="flex-1 h-px bg-slate-200 dark:bg-slate-700" />
        <span class="text-[10px] font-bold text-slate-400 dark:text-slate-500 uppercase tracking-wider">{{ $t('login.or') }}</span>
        <div class="flex-1 h-px bg-slate-200 dark:bg-slate-700" />
      </div>

      <button
        v-if="passkeyAvailable"
        id="passkey-login"
        @click="submitPasskey"
        :disabled="loading || passkeyLoading"
        class="w-full btn-secondary py-2.5 text-sm flex items-center justify-center gap-2"
      >
        <svg v-if="!passkeyLoading" xmlns="http://www.w3.org/2000/svg" class="h-4 w-4 text-slate-500 dark:text-slate-400" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
          <path stroke-linecap="round" stroke-linejoin="round" d="M15 7a2 2 0 1 1 0-4 2 2 0 0 1 0 4zm0 0v2m-6 4a6 6 0 0 1 6-6" />
          <path stroke-linecap="round" stroke-linejoin="round" d="M9 17H5a2 2 0 0 1-2-2v-2a2 2 0 0 1 2-2h4" />
        </svg>
        <span v-if="passkeyLoading" class="inline-block h-4 w-4 border-2 border-slate-500 border-t-transparent rounded-full animate-spin"></span>
        {{ passkeyLoading ? $t('login.btn_passkey_waiting') : $t('login.btn_passkey') }}
      </button>
      <div v-else class="space-y-2">
        <a
          id="passkey-origin-link"
          :href="configuredPasskeyLogin"
          class="w-full btn-secondary py-2.5 text-sm flex items-center justify-center gap-2"
        >
          <svg xmlns="http://www.w3.org/2000/svg" class="h-4 w-4 text-slate-500 dark:text-slate-400" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
            <path stroke-linecap="round" stroke-linejoin="round" d="M15 7a2 2 0 1 1 0-4 2 2 0 0 1 0 4zm0 0v2m-6 4a6 6 0 0 1 6-6" />
            <path stroke-linecap="round" stroke-linejoin="round" d="M9 17H5a2 2 0 0 1-2-2v-2a2 2 0 0 1 2-2h4" />
          </svg>
          {{ $t('login.passkey_other_domain', { host: configuredPasskeyHost }) }}
        </a>
        <p class="text-xs text-slate-500 dark:text-slate-400">{{ $t('login.passkey_other_domain_help', { host: configuredPasskeyHost }) }}</p>
      </div>
    </div></div>
  </div>
</template>

<script setup lang="ts">
import UiIcon from '../components/UiIcon.vue'
import { ref } from 'vue'
import { useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { useAuthStore } from '../stores/auth'
import { isPasskeyOriginCurrent, passkeyHost, passkeyLoginUrl } from '../passkeyOrigin'

const auth = useAuthStore()
const router = useRouter()
const { t } = useI18n()

const name = ref('')
const password = ref('')
const loading = ref(false)
const passkeyLoading = ref(false)
const error = ref('')
const passkeyAvailable = isPasskeyOriginCurrent()
const configuredPasskeyHost = passkeyHost()
const configuredPasskeyLogin = passkeyLoginUrl()

async function submit() {
  loading.value = true
  error.value = ''
  try {
    await auth.login(name.value, password.value)
    if (auth.user?.role === 'student') {
      await auth.logout()
      error.value = t('login.script.err_teacher_only')
      return
    }
    await router.push('/')
  } catch (e: any) {
    if (auth.token && !auth.user && e.response?.status !== 401) {
      await router.replace({ path: '/session-unavailable', query: { next: '/' } })
    } else {
      error.value = t(e.response?.status === 401 ? 'login.script.err_invalid' : 'login.unavailable_title')
    }
  } finally {
    loading.value = false
  }
}

async function submitPasskey() {
  // Passkeys are bound to the configured relying-party origin. Never start a
  // ceremony that the browser and RP are guaranteed to reject.
  if (!passkeyAvailable) return
  passkeyLoading.value = true
  error.value = ''
  try {
    await auth.loginWithPasskey()
    if (auth.user?.role === 'student') {
      await auth.logout()
      error.value = t('login.script.err_teacher_only')
      return
    }
    await router.push('/')
  } catch (e: any) {
    if (auth.token && !auth.user && e.response?.status !== 401) {
      await router.replace({ path: '/session-unavailable', query: { next: '/' } })
    } else if (e?.name === 'NotAllowedError') {
      error.value = t('login.script.err_passkey_cancel')
    } else {
      error.value = t('login.script.err_passkey_fail')
    }
  } finally {
    passkeyLoading.value = false
  }
}
</script>
