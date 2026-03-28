<template>
  <div class="max-w-lg space-y-8">
    <h1 class="text-lg font-semibold text-gray-900">Account</h1>

    <!-- Email & Password -->
    <section class="bg-white border border-gray-200 rounded-lg p-6 space-y-4">
      <h2 class="text-sm font-medium text-gray-700">Email & Password</h2>

      <div>
        <label class="block text-sm text-gray-600 mb-1">New email</label>
        <input
          v-model="newEmail"
          type="email"
          :placeholder="auth.user?.email"
          autocomplete="email"
          class="w-full border border-gray-300 rounded px-3 py-2 text-sm focus:outline-none focus:ring-2 focus:ring-gray-400"
        />
      </div>

      <div>
        <label class="block text-sm text-gray-600 mb-1">New password</label>
        <input
          v-model="newPassword"
          type="password"
          placeholder="Leave blank to keep current"
          autocomplete="new-password"
          class="w-full border border-gray-300 rounded px-3 py-2 text-sm focus:outline-none focus:ring-2 focus:ring-gray-400"
        />
      </div>

      <div>
        <label class="block text-sm text-gray-600 mb-1">Current password <span class="text-gray-400">(required to save)</span></label>
        <input
          v-model="currentPassword"
          type="password"
          autocomplete="current-password"
          class="w-full border border-gray-300 rounded px-3 py-2 text-sm focus:outline-none focus:ring-2 focus:ring-gray-400"
        />
      </div>

      <p v-if="accountError" class="text-sm text-red-600">{{ accountError }}</p>
      <p v-if="accountSuccess" class="text-sm text-green-600">{{ accountSuccess }}</p>

      <button
        @click="saveAccount"
        :disabled="accountLoading || !currentPassword"
        class="bg-gray-900 text-white text-sm font-medium rounded px-4 py-2 hover:bg-gray-700 disabled:opacity-50"
      >
        {{ accountLoading ? 'Saving…' : 'Save changes' }}
      </button>
    </section>

    <!-- Passkey -->
    <section class="bg-white border border-gray-200 rounded-lg p-6 space-y-4">
      <h2 class="text-sm font-medium text-gray-700">Passkey</h2>

      <div v-if="auth.hasPasskey" class="flex items-center justify-between">
        <div>
          <p class="text-sm text-gray-800">Passkey registered</p>
          <p class="text-xs text-gray-400 mt-0.5">You can sign in without a password on this device.</p>
        </div>
        <button
          @click="removePasskey"
          :disabled="passkeyLoading"
          class="text-sm text-red-500 hover:text-red-700 disabled:opacity-50"
        >
          {{ passkeyLoading ? 'Deleting…' : 'Delete' }}
        </button>
      </div>

      <div v-else class="space-y-3">
        <p class="text-sm text-gray-500">No passkey registered. Add one to sign in with biometrics or your device PIN.</p>
        <button
          @click="addPasskey"
          :disabled="passkeyLoading"
          class="bg-gray-900 text-white text-sm font-medium rounded px-4 py-2 hover:bg-gray-700 disabled:opacity-50"
        >
          {{ passkeyLoading ? 'Waiting for authenticator…' : 'Register passkey' }}
        </button>
      </div>

      <p v-if="passkeyError" class="text-sm text-red-600">{{ passkeyError }}</p>
      <p v-if="passkeySuccess" class="text-sm text-green-600">{{ passkeySuccess }}</p>
    </section>
  </div>
</template>

<script setup lang="ts">
import { ref } from 'vue'
import { useAuthStore } from '../stores/auth'

const auth = useAuthStore()

// ── Account ──────────────────────────────────────────────────────────────────
const newEmail = ref('')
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
      new_email: newEmail.value || undefined,
      new_password: newPassword.value || undefined,
    })
    accountSuccess.value = 'Changes saved.'
    currentPassword.value = ''
    newPassword.value = ''
    if (newEmail.value) newEmail.value = ''
  } catch (e: any) {
    const detail = e?.response?.data?.detail
    if (e?.response?.status === 422 && detail === 'Current password is incorrect') {
      accountError.value = 'Current password is incorrect.'
    } else if (detail === 'Email already in use') {
      accountError.value = 'That email is already taken.'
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
