<template>
  <div class="max-w-lg space-y-8">
    <h1 class="text-lg font-semibold text-gray-900 dark:text-gray-100">Account</h1>

    <!-- Name & Password -->
    <section class="bg-white dark:bg-gray-800 border border-gray-200 dark:border-gray-700 rounded-lg p-6 space-y-4">
      <h2 class="text-sm font-medium text-gray-700 dark:text-gray-300">Name & Password</h2>

      <div class="grid grid-cols-2 gap-3">
        <div>
          <label class="block text-sm text-gray-600 dark:text-gray-400 mb-1">Name</label>
          <input
            v-model="newName"
            type="text"
            :placeholder="auth.user?.name ?? ''"
            class="w-full border border-gray-300 dark:border-gray-600 rounded px-3 py-2 text-sm bg-white dark:bg-gray-700 text-gray-900 dark:text-gray-100 focus:outline-none focus:ring-2 focus:ring-gray-400"
          />
        </div>
        <div>
          <label class="block text-sm text-gray-600 dark:text-gray-400 mb-1">Surname</label>
          <input
            v-model="newSurname"
            type="text"
            :placeholder="auth.user?.surname ?? ''"
            class="w-full border border-gray-300 dark:border-gray-600 rounded px-3 py-2 text-sm bg-white dark:bg-gray-700 text-gray-900 dark:text-gray-100 focus:outline-none focus:ring-2 focus:ring-gray-400"
          />
        </div>
      </div>

      <div>
        <label class="block text-sm text-gray-600 dark:text-gray-400 mb-1">New password</label>
        <input
          v-model="newPassword"
          type="password"
          placeholder="Leave blank to keep current"
          autocomplete="new-password"
          class="w-full border border-gray-300 dark:border-gray-600 rounded px-3 py-2 text-sm bg-white dark:bg-gray-700 text-gray-900 dark:text-gray-100 focus:outline-none focus:ring-2 focus:ring-gray-400"
        />
      </div>

      <div>
        <label class="block text-sm text-gray-600 dark:text-gray-400 mb-1">Current password <span class="text-gray-400 dark:text-gray-500">(required to save)</span></label>
        <input
          v-model="currentPassword"
          type="password"
          autocomplete="current-password"
          class="w-full border border-gray-300 dark:border-gray-600 rounded px-3 py-2 text-sm bg-white dark:bg-gray-700 text-gray-900 dark:text-gray-100 focus:outline-none focus:ring-2 focus:ring-gray-400"
        />
      </div>

      <p v-if="accountError" class="text-sm text-red-600 dark:text-red-400">{{ accountError }}</p>
      <p v-if="accountSuccess" class="text-sm text-green-600 dark:text-green-400">{{ accountSuccess }}</p>

      <button
        @click="saveAccount"
        :disabled="accountLoading || !currentPassword"
        class="bg-gray-900 dark:bg-gray-100 text-white dark:text-gray-900 text-sm font-medium rounded px-4 py-2 hover:bg-gray-700 dark:hover:bg-white disabled:opacity-50"
      >
        {{ accountLoading ? 'Saving…' : 'Save changes' }}
      </button>
    </section>

    <!-- Passkey -->
    <section class="bg-white dark:bg-gray-800 border border-gray-200 dark:border-gray-700 rounded-lg p-6 space-y-4">
      <h2 class="text-sm font-medium text-gray-700 dark:text-gray-300">Passkey</h2>

      <div v-if="auth.hasPasskey" class="flex items-center justify-between">
        <div>
          <p class="text-sm text-gray-800 dark:text-gray-200">Passkey registered</p>
          <p class="text-xs text-gray-400 dark:text-gray-500 mt-0.5">You can sign in without a password on this device.</p>
        </div>
        <button
          @click="removePasskey"
          :disabled="passkeyLoading"
          class="text-sm text-red-500 hover:text-red-700 dark:hover:text-red-400 disabled:opacity-50"
        >
          {{ passkeyLoading ? 'Deleting…' : 'Delete' }}
        </button>
      </div>

      <div v-else class="space-y-3">
        <p class="text-sm text-gray-500 dark:text-gray-400">No passkey registered. Add one to sign in with biometrics or your device PIN.</p>
        <button
          @click="addPasskey"
          :disabled="passkeyLoading"
          class="bg-gray-900 dark:bg-gray-100 text-white dark:text-gray-900 text-sm font-medium rounded px-4 py-2 hover:bg-gray-700 dark:hover:bg-white disabled:opacity-50"
        >
          {{ passkeyLoading ? 'Waiting for authenticator…' : 'Register passkey' }}
        </button>
      </div>

      <p v-if="passkeyError" class="text-sm text-red-600 dark:text-red-400">{{ passkeyError }}</p>
      <p v-if="passkeySuccess" class="text-sm text-green-600 dark:text-green-400">{{ passkeySuccess }}</p>
    </section>
  </div>
</template>

<script setup lang="ts">
import { ref } from 'vue'
import { useAuthStore } from '../stores/auth'

const auth = useAuthStore()

// ── Account ──────────────────────────────────────────────────────────────────
const newName = ref('')
const newSurname = ref('')
const newPassword = ref('')
const currentPassword = ref('')
const accountLoading = ref(false)
const accountError = ref('')
const accountSuccess = ref('')

async function saveAccount() {
  if (!currentPassword.value) return
  accountLoading.value = true
  accountError.value = ''
  accountSuccess.value = ''
  try {
    await auth.updateAccount({
      current_password: currentPassword.value,
      new_name: newName.value || undefined,
      new_surname: newSurname.value || undefined,
      new_password: newPassword.value || undefined,
    })
    accountSuccess.value = 'Changes saved.'
    currentPassword.value = ''
    newName.value = ''
    newSurname.value = ''
    newPassword.value = ''
  } catch (e: any) {
    const detail = e?.response?.data?.detail
    if (e?.response?.status === 422 && detail === 'Current password is incorrect') {
      accountError.value = 'Current password is incorrect.'
    } else {
      accountError.value = 'Could not save changes.'
    }
  } finally {
    accountLoading.value = false
  }
}

// ── Passkey ───────────────────────────────────────────────────────────────────
const passkeyLoading = ref(false)
const passkeyError = ref('')
const passkeySuccess = ref('')

async function addPasskey() {
  passkeyLoading.value = true
  passkeyError.value = ''
  passkeySuccess.value = ''
  try {
    await auth.registerPasskey()
    passkeySuccess.value = 'Passkey registered.'
  } catch (e: any) {
    if (e?.name === 'NotAllowedError') {
      passkeyError.value = 'Cancelled.'
    } else {
      passkeyError.value = e?.message ?? 'Registration failed.'
    }
  } finally {
    passkeyLoading.value = false
  }
}

async function removePasskey() {
  passkeyLoading.value = true
  passkeyError.value = ''
  passkeySuccess.value = ''
  try {
    await auth.deletePasskey()
    passkeySuccess.value = 'Passkey removed.'
  } catch {
    passkeyError.value = 'Could not delete passkey.'
  } finally {
    passkeyLoading.value = false
  }
}
</script>
