<template>
  <div class="min-h-screen flex items-center justify-center bg-gray-50 dark:bg-gray-900">
    <div class="w-full max-w-sm bg-white dark:bg-gray-800 rounded-lg border border-gray-200 dark:border-gray-700 p-8 space-y-6">
      <h1 class="text-xl font-bold text-gray-900 dark:text-gray-100 text-center uppercase tracking-widest">Sayaç Kaç Net</h1>

      <form @submit.prevent="submit" class="space-y-4">
        <div>
          <label class="block text-sm font-medium text-gray-700 dark:text-gray-300 mb-1">Name</label>
          <input
            v-model="name"
            type="text"
            required
            autocomplete="username"
            class="w-full border border-gray-300 dark:border-gray-600 rounded px-3 py-2 text-sm bg-white dark:bg-gray-700 text-gray-900 dark:text-gray-100 focus:outline-none focus:ring-2 focus:ring-gray-400 dark:focus:ring-gray-500"
          />
        </div>
        <div>
          <label class="block text-sm font-medium text-gray-700 dark:text-gray-300 mb-1">Password</label>
          <input
            v-model="password"
            type="password"
            required
            autocomplete="current-password"
            class="w-full border border-gray-300 dark:border-gray-600 rounded px-3 py-2 text-sm bg-white dark:bg-gray-700 text-gray-900 dark:text-gray-100 focus:outline-none focus:ring-2 focus:ring-gray-400 dark:focus:ring-gray-500"
          />
        </div>

        <p v-if="error" class="text-sm text-red-600 dark:text-red-400">{{ error }}</p>

        <button
          type="submit"
          :disabled="loading || passkeyLoading"
          class="w-full bg-gray-900 dark:bg-gray-100 text-white dark:text-gray-900 text-sm font-medium rounded px-4 py-2 hover:bg-gray-700 dark:hover:bg-white disabled:opacity-50"
        >
          {{ loading ? 'Signing in…' : 'Sign in' }}
        </button>
      </form>

      <div class="flex items-center gap-3">
        <div class="flex-1 h-px bg-gray-200 dark:bg-gray-600" />
        <span class="text-xs text-gray-400 dark:text-gray-500">or</span>
        <div class="flex-1 h-px bg-gray-200 dark:bg-gray-600" />
      </div>

      <button
        @click="submitPasskey"
        :disabled="loading || passkeyLoading"
        class="w-full border border-gray-300 dark:border-gray-600 text-gray-700 dark:text-gray-300 text-sm font-medium rounded px-4 py-2 hover:bg-gray-50 dark:hover:bg-gray-700 disabled:opacity-50 flex items-center justify-center gap-2"
      >
        <svg v-if="!passkeyLoading" xmlns="http://www.w3.org/2000/svg" class="h-4 w-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
          <path stroke-linecap="round" stroke-linejoin="round" d="M15 7a2 2 0 1 1 0-4 2 2 0 0 1 0 4zm0 0v2m-6 4a6 6 0 0 1 6-6" />
          <path stroke-linecap="round" stroke-linejoin="round" d="M9 17H5a2 2 0 0 1-2-2v-2a2 2 0 0 1 2-2h4" />
        </svg>
        {{ passkeyLoading ? 'Waiting for authenticator…' : 'Sign in with passkey' }}
      </button>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref } from 'vue'
import { useRouter } from 'vue-router'
import { useAuthStore } from '../stores/auth'

const auth = useAuthStore()
const router = useRouter()

const name = ref('')
const password = ref('')
const loading = ref(false)
const passkeyLoading = ref(false)
const error = ref('')

async function submit() {
  loading.value = true
  error.value = ''
  try {
    await auth.login(name.value, password.value)
    if (auth.user?.role === 'student') {
      auth.logout()
      error.value = 'This dashboard is for teachers only.'
      return
    }
    await router.push('/')
  } catch {
    error.value = 'Invalid name or password.'
  } finally {
    loading.value = false
  }
}

async function submitPasskey() {
  passkeyLoading.value = true
  error.value = ''
  try {
    await auth.loginWithPasskey()
    if (auth.user?.role === 'student') {
      auth.logout()
      error.value = 'This dashboard is for teachers only.'
      return
    }
    await router.push('/')
  } catch (e: any) {
    if (e?.name === 'NotAllowedError') {
      error.value = 'Passkey sign-in was cancelled.'
    } else {
      error.value = 'Passkey sign-in failed. Try your password instead.'
    }
  } finally {
    passkeyLoading.value = false
  }
}
</script>
