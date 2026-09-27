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

    <PasskeySettings />
    <DevAuthPolicy v-if="auth.user?.role === 'dev' && !auth.impersonateUser" />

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
import DevAuthPolicy from '../components/DevAuthPolicy.vue'
import PasskeySettings from '../components/PasskeySettings.vue'
import UiIcon from '../components/UiIcon.vue'
import { useRouter } from 'vue-router'
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAuthStore } from '../stores/auth'
import { useToast } from '../composables/useToast'
import { useLanguage, selectLocale } from '../composables/useLanguage'
import type { SupportedLocale } from '../composables/useLanguage'

const auth = useAuthStore()
const router = useRouter()
async function logout() {
  await auth.logout()
  await router.push('/login')
}
const toast = useToast()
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

</script>
