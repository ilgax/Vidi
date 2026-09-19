<template>
  <section class="bg-white dark:bg-slate-900 border border-slate-200 dark:border-slate-800 shadow-sm rounded-md p-6 space-y-5">
    <div class="flex items-center justify-between gap-3 border-b border-slate-100 dark:border-slate-800 pb-2">
      <h3 class="text-sm font-semibold text-slate-700 dark:text-slate-300 uppercase tracking-wide">{{ t('account.passkey.title') }}</h3>
      <button v-if="passkeyAvailable" type="button" class="btn-secondary" :disabled="loading || loadFailed || passkeys.length >= 10" @click="open('add')">{{ t('account.passkey.add') }}</button>
      <a v-else :href="configuredPasskeyAccount" class="btn-secondary">{{ t('account.passkey.manage_on_domain', { host: configuredPasskeyHost }) }}</a>
    </div>
    <div class="rounded-md border border-slate-200 dark:border-slate-800 bg-slate-50 dark:bg-slate-950/40 px-3 py-2 space-y-1">
      <p class="text-xs font-semibold text-slate-500 dark:text-slate-400 uppercase tracking-wide">{{ t('account.passkey.domain_label') }}</p>
      <p id="passkey-domain" class="text-sm font-medium text-slate-900 dark:text-slate-100">{{ configuredPasskeyHost }}</p>
      <p class="text-xs text-slate-500 dark:text-slate-400">{{ t('account.passkey.domain_help', { host: configuredPasskeyHost }) }}</p>
      <p v-if="!passkeyAvailable" class="text-xs text-amber-700 dark:text-amber-400" role="status">{{ t('account.passkey.domain_other_origin', { host: configuredPasskeyHost }) }}</p>
    </div>
    <p v-if="loading" class="text-sm text-slate-500" role="status">{{ t('account.passkey.loading') }}</p>
    <div v-for="key in passkeys" :key="key.id" class="flex items-center justify-between gap-3 rounded-md border border-slate-200 dark:border-slate-800 px-3 py-2">
      <div class="min-w-0">
        <p class="text-sm font-medium text-slate-900 dark:text-slate-100 break-words">{{ key.name }}</p>
        <p class="text-xs text-slate-500 dark:text-slate-400">{{ t(key.last_used_at ? 'account.passkey.last_used' : 'account.passkey.added', { date: formatDate(key.last_used_at || key.created_at) }) }}</p>
      </div>
      <OverflowMenu :label="t('refinement.actions_for', { name: key.name })" :items="[
        { id: 'rename', label: t('account.passkey.rename'), disabled: busy },
        { id: 'remove', label: t('account.passkey.btn_remove'), destructive: true, disabled: busy },
      ]" @select="action => open(action as 'rename' | 'remove', key)" />
    </div>
    <p v-if="!loading && !loadFailed && !passkeys.length" class="text-sm text-slate-500">{{ t('account.passkey.no_passkey') }}</p>
    <p v-if="passkeys.length >= 10" class="text-sm text-slate-500">{{ t('account.passkey.limit') }}</p>
    <p v-if="error && !mode" class="text-sm text-rose-600" role="alert">{{ error }}</p>
    <button v-if="loadFailed" type="button" class="btn-secondary" @click="loadPasskeys">{{ t('account.passkey.retry') }}</button>

    <UiDialog v-if="mode" :label="dialogTitle" @close="close">
      <form class="space-y-5" @submit.prevent="submit">
        <h3 class="text-lg font-semibold text-slate-900 dark:text-white">{{ dialogTitle }}</h3>
        <template v-if="mode === 'remove'">
          <p class="text-sm text-slate-600 dark:text-slate-400">{{ t('account.passkey.confirm_remove_named', { name: selected?.name }) }}</p>
          <label class="block text-sm" for="passkey-password">{{ t('account.name_pass.current_password') }}</label>
          <input id="passkey-password" v-model="password" class="input w-full" type="password" autocomplete="current-password" maxlength="1024" required :disabled="busy" />
          <p class="text-xs text-slate-500">{{ t('account.passkey.password_help') }}</p>
        </template>
        <template v-else>
          <label class="block text-sm" for="passkey-name">{{ t('account.passkey.name') }}</label>
          <input id="passkey-name" v-model="name" class="input w-full" type="text" maxlength="100" :required="mode === 'rename'" :disabled="busy" :placeholder="$t('account.passkey.name_placeholder')" />
          <p class="text-xs text-slate-500">{{ t('account.passkey.name_help') }}</p>
        </template>
        <p v-if="error" class="text-sm text-rose-600" role="alert">{{ error }}</p>
        <div class="flex justify-end gap-2">
          <button type="button" class="btn-secondary" :disabled="busy" @click="close">{{ t('account.passkey.cancel') }}</button>
          <button type="submit" :class="mode === 'remove' ? 'btn-danger' : 'btn-primary'" :disabled="busy || (mode === 'rename' && !name.trim()) || (mode === 'remove' && !password)">{{ busy ? t('account.passkey.btn_waiting') : dialogTitle }}</button>
        </div>
      </form>
    </UiDialog>
  </section>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAuthStore, type PasskeyEntry } from '../stores/auth'
import { useToast } from '../composables/useToast'
import { isPasskeyOriginCurrent, passkeyAccountUrl, passkeyHost } from '../passkeyOrigin'
import OverflowMenu from './OverflowMenu.vue'
import UiDialog from './UiDialog.vue'

const auth = useAuthStore()
const toast = useToast()
const { t, locale } = useI18n()
const passkeyAvailable = isPasskeyOriginCurrent()
const configuredPasskeyHost = passkeyHost()
const configuredPasskeyAccount = passkeyAccountUrl()
const passkeys = ref<PasskeyEntry[]>([])
const loading = ref(true)
const loadFailed = ref(false)
const busy = ref(false)
const error = ref('')
const mode = ref<'add' | 'rename' | 'remove' | null>(null)
const selected = ref<PasskeyEntry | null>(null)
const name = ref('')
const password = ref('')
const dialogTitle = computed(() => t(`account.passkey.${mode.value === 'remove' ? 'btn_remove' : mode.value || 'add'}`))

function formatDate(value: string): string {
  return new Intl.DateTimeFormat(locale.value, { dateStyle: 'medium', timeStyle: 'short' }).format(new Date(value))
}

async function loadPasskeys() {
  loading.value = true
  loadFailed.value = false
  error.value = ''
  try {
    passkeys.value = await auth.listPasskeys()
  } catch {
    loadFailed.value = true
    error.value = t('account.passkey.load_error')
  } finally {
    loading.value = false
  }
}

function open(action: 'add' | 'rename' | 'remove', key?: PasskeyEntry) {
  // Registration is a WebAuthn ceremony bound to the configured RP origin.
  if (action === 'add' && !passkeyAvailable) return
  selected.value = key || null
  name.value = action === 'rename' ? key?.name || '' : ''
  password.value = ''
  error.value = ''
  mode.value = action
}

function close() {
  if (busy.value) return
  mode.value = null
  password.value = ''
  error.value = ''
}

async function submit() {
  if (busy.value) return
  busy.value = true
  error.value = ''
  try {
    if (mode.value === 'add') await auth.registerPasskey(name.value.trim() || undefined)
    else if (mode.value === 'rename' && selected.value) await auth.renamePasskey(selected.value.id, name.value.trim())
    else if (mode.value === 'remove' && selected.value) await auth.deletePasskey(selected.value.id, password.value)
    toast.add(t('account.passkey.saved'), 'success')
    mode.value = null
    password.value = ''
    await loadPasskeys()
  } catch (cause: any) {
    const detail = cause?.response?.data?.detail
    const knownErrors: Record<string, string> = {
      'Current password is incorrect': 'account.script.err_current_pass',
      'You can register up to 10 passkeys': 'account.passkey.limit',
      'Passkey is already registered': 'account.passkey.duplicate',
      'Set a login name before removing your last passkey': 'account.passkey.last_method',
      'Passkey not found': 'account.passkey.not_found',
    }
    error.value = t(cause?.name === 'NotAllowedError' ? 'account.script.err_cancelled'
      : cause?.name === 'InvalidStateError' ? 'account.passkey.duplicate'
      : knownErrors[detail] || 'account.passkey.action_error')
  } finally {
    busy.value = false
    password.value = ''
  }
}

onMounted(loadPasskeys)
</script>
