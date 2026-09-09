<template>
  <div class="max-w-lg space-y-6">
    <div class="flex items-center justify-between gap-4"><h2 class="text-xl font-semibold text-slate-900 dark:text-white tracking-tight">{{ $t('account.title') }}</h2><button type="button" class="btn-secondary" @click="logout"><UiIcon name="logout" />{{ $t('app.logout') }}</button></div>

    <!-- Name & Password -->
    <section class="bg-white dark:bg-slate-900 border border-slate-200 dark:border-slate-800 shadow-sm rounded-md p-6 space-y-5">
      <h3 class="text-sm font-semibold text-slate-700 dark:text-slate-300 uppercase tracking-wide border-b border-slate-100 dark:border-slate-800 pb-2">{{ $t('account.name_pass.title') }}</h3>

      <div class="grid grid-cols-2 gap-4 pt-1">
        <div>
          <label for="account-first-name" class="block text-xs font-semibold text-slate-500 dark:text-slate-400 uppercase tracking-wider mb-2">{{ $t('account.name_pass.first_name') }}</label>
          <input
            id="account-first-name"
            v-model="newName"
            type="text"
            :placeholder="auth.user?.name ?? ''"
            class="input shadow-sm w-full"
          />
        </div>
        <div>
          <label for="account-last-name" class="block text-xs font-semibold text-slate-500 dark:text-slate-400 uppercase tracking-wider mb-2">{{ $t('account.name_pass.last_name') }}</label>
          <input
            id="account-last-name"
            v-model="newSurname"
            type="text"
            :placeholder="auth.user?.surname ?? ''"
            class="input shadow-sm w-full"
          />
        </div>
      </div>

      <div>
        <label for="account-new-password" class="block text-xs font-semibold text-slate-500 dark:text-slate-400 uppercase tracking-wider mb-2">{{ $t('account.name_pass.new_password') }}</label>
        <input
          id="account-new-password"
          v-model="newPassword"
          type="password"
          :placeholder="$t('account.name_pass.leave_blank')"
          autocomplete="new-password"
          class="input shadow-sm w-full"
        />
      </div>

      <div>
        <label for="account-current-password" class="block text-xs font-semibold text-slate-500 dark:text-slate-400 uppercase tracking-wider mb-2">{{ $t('account.name_pass.current_password') }} <span class="text-[10px] font-normal text-slate-400 dark:text-slate-500 lowercase">{{ $t('account.name_pass.required') }}</span></label>
        <input
          id="account-current-password"
          v-model="currentPassword"
          type="password"
          autocomplete="current-password"
          class="input shadow-sm w-full"
        />
      </div>

      <p v-if="accountError" class="text-sm font-medium text-rose-600 dark:text-rose-400">{{ accountError }}</p>

      <button
        @click="saveAccount"
        :disabled="accountLoading || !currentPassword"
        class="btn-primary w-full py-2"
      >
        {{ accountLoading ? $t('account.name_pass.btn_saving') : $t('account.name_pass.btn_save') }}
      </button>
    </section>

    <!-- Passkey -->
    <section class="bg-white dark:bg-slate-900 border border-slate-200 dark:border-slate-800 shadow-sm rounded-md p-6 space-y-5">
      <h3 class="text-sm font-semibold text-slate-700 dark:text-slate-300 uppercase tracking-wide border-b border-slate-100 dark:border-slate-800 pb-2">{{ $t('account.passkey.title') }}</h3>

      <div v-if="passkeys.length" class="flex flex-col gap-3 pt-1">
        <div
          v-for="key in passkeys"
          :key="key.id"
          class="flex items-center justify-between rounded-md border border-slate-200 dark:border-slate-800 px-3 py-2"
        >
          <div class="flex items-center gap-2 min-w-0">
            <svg xmlns="http://www.w3.org/2000/svg" class="h-4 w-4 text-emerald-500 shrink-0" viewBox="0 0 20 20" fill="currentColor">
              <path fill-rule="evenodd" d="M10 18a8 8 0 100-16 8 8 0 000 16zm3.707-9.293a1 1 0 00-1.414-1.414L9 10.586 7.707 9.293a1 1 0 00-1.414 1.414l2 2a1 1 0 001.414 0l4-4z" clip-rule="evenodd" />
            </svg>
            <div class="min-w-0">
              <p class="text-sm font-medium text-slate-900 dark:text-slate-100 truncate">{{
                passkeyLabel(key)
              }}</p>
              <p class="text-[11px] text-slate-500 dark:text-slate-400">{{ t('account.passkey.registered') }}</p>
            </div>
          </div>
          <OverflowMenu :label="$t('refinement.actions_for', { name: t('account.passkey.title') })" :items="[{ id: 'delete', label: t('account.passkey.btn_remove'), destructive: true, disabled: passkeyLoading }]" @select="removePasskey(key.raw_id)" />
        </div>
      </div>

      <div v-else class="space-y-4 pt-1">
        <p class="text-xs font-medium text-slate-600 dark:text-slate-400 leading-relaxed">{{ $t('account.passkey.no_passkey') }}</p>
        <button
          @click="addPasskey"
          :disabled="passkeyLoading"
          class="btn-secondary w-full py-2 flex items-center justify-center gap-2"
        >
          <svg v-if="!passkeyLoading" xmlns="http://www.w3.org/2000/svg" class="h-4 w-4 text-slate-500" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
            <path stroke-linecap="round" stroke-linejoin="round" d="M15 7a2 2 0 1 1 0-4 2 2 0 0 1 0 4zm0 0v2m-6 4a6 6 0 0 1 6-6" />
            <path stroke-linecap="round" stroke-linejoin="round" d="M9 17H5a2 2 0 0 1-2-2v-2a2 2 0 0 1 2-2h4" />
          </svg>
          {{ passkeyLoading ? $t('account.passkey.btn_waiting') : $t('account.passkey.btn_register') }}
        </button>
      </div>

      <p v-if="passkeyError" class="text-sm font-medium text-rose-600 dark:text-rose-400">{{ passkeyError }}</p>
    </section>

    <!-- Language -->
    <section class="bg-white dark:bg-slate-900 border border-slate-200 dark:border-slate-800 shadow-sm rounded-md p-6 space-y-5">
      <h3 class="text-sm font-semibold text-slate-700 dark:text-slate-300 uppercase tracking-wide border-b border-slate-100 dark:border-slate-800 pb-2">{{ $t('account.language.title') }}</h3>

      <div class="pt-1">
        <p class="text-xs font-medium text-slate-600 dark:text-slate-400 leading-relaxed">{{ $t('account.language.description') }}</p>
        <select
          v-model="selectedLanguage"
          @change="changeLocale(selectedLanguage)"
          :aria-label="$t('account.language.title')"
          class="input shadow-sm w-full mt-3"
        >
          <option v-for="option in language.options" :key="option.value" :value="option.value">
            {{ option.label }}
          </option>
        </select>
      </div>
    </section>
  </div>
</template>

<script setup lang="ts">
import OverflowMenu from '../components/OverflowMenu.vue'
import UiIcon from '../components/UiIcon.vue'
import { useRouter } from 'vue-router'
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../api'
import { useAuthStore } from '../stores/auth'
import { useToast } from '../composables/useToast'
import { useConfirm } from '../composables/useConfirm'
import { useLanguage, selectLocale } from '../composables/useLanguage'
import type { SupportedLocale } from '../composables/useLanguage'

const auth = useAuthStore()
const router = useRouter()
async function logout() {
  await auth.logout()
  await router.push('/login')
}
const toast = useToast()
const confirm = useConfirm()
const language = useLanguage()
const { locale: selectedLanguage } = language
const { t } = useI18n()

function changeLocale(localeValue: SupportedLocale) {
  language.applyLocale(localeValue)
  selectLocale(localeValue, localStorage)
}
// ── Account ──────────────────────────────────────────────────────────────────
const newName = ref('')
const newSurname = ref('')
const newPassword = ref('')
const currentPassword = ref('')
const accountLoading = ref(false)
const accountError = ref('')

interface PasskeyEntry {
  id: string
  raw_id?: string
  aaguid: string
  created_at: string
}

const passkeyLoading = ref(false)
const passkeyError = ref('')
const passkeys = ref<PasskeyEntry[]>([])

function passkeyLabel(key: PasskeyEntry): string {
  if (key.raw_id) return key.raw_id
  return key.id
}

async function loadPasskeys(): Promise<void> {
  try {
    const { data } = await api.get('/auth/passkey/credentials')
    passkeys.value = Array.isArray(data.data) ? data.data : []
  } catch {
    passkeys.value = []
  }
}

onMounted(loadPasskeys)

async function saveAccount() {
  if (!currentPassword.value) return
  accountLoading.value = true
  accountError.value = ''
  try {
    await auth.updateAccount({
      current_password: currentPassword.value,
      new_name: newName.value || undefined,
      new_surname: newSurname.value || undefined,
      new_password: newPassword.value || undefined,
    })
    toast.add(t('account.script.msg_saved'), 'success')
    currentPassword.value = ''
    newName.value = ''
    newSurname.value = ''
    newPassword.value = ''
  } catch (e: any) {
    const detail = e?.response?.data?.detail
    if (e?.response?.status === 422 && detail === 'Current password is incorrect') {
      accountError.value = t('account.script.err_current_pass')
    } else {
      accountError.value = t('account.script.err_save')
    }
  } finally {
    accountLoading.value = false
  }
}

async function addPasskey() {
  passkeyLoading.value = true
  passkeyError.value = ''
  try {
    await auth.registerPasskey()
    toast.add(t('account.script.msg_passkey_reg'), 'success')
  } catch (e: any) {
    if (e?.name === 'NotAllowedError') {
      passkeyError.value = t('account.script.err_cancelled')
    } else {
      passkeyError.value = t('account.script.err_reg_fail')
    }
  } finally {
    passkeyLoading.value = false
  }
}

async function removePasskey(raw_id: string | undefined) {
  if (!(await confirm.show(t('account.script.confirm_remove'), t('account.script.btn_remove_confirm')))) return
  passkeyLoading.value = true
  passkeyError.value = ''
  try {
    if (raw_id) {
      await api.delete(`/auth/passkey/credentials/${encodeURIComponent(raw_id)}`)
    } else {
      await auth.deletePasskey()
    }
    await loadPasskeys()
    toast.add(t('account.script.msg_passkey_rem'), 'success')
  } catch {
    passkeyError.value = t('account.script.err_passkey_rem')
  } finally {
    passkeyLoading.value = false
  }
}
</script>
