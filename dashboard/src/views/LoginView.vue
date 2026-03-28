<template>
  <div class="min-h-screen flex items-center justify-center bg-gray-50">
    <div class="w-full max-w-sm bg-white rounded-lg border border-gray-200 p-8 space-y-6">
      <h1 class="text-xl font-semibold text-gray-900 text-center">MiHRu</h1>

      <form @submit.prevent="submit" class="space-y-4">
        <div>
          <label class="block text-sm font-medium text-gray-700 mb-1">Email</label>
          <input
            v-model="email"
            type="email"
            required
            autocomplete="username"
            class="w-full border border-gray-300 rounded px-3 py-2 text-sm focus:outline-none focus:ring-2 focus:ring-gray-400"
          />
        </div>
        <div>
          <label class="block text-sm font-medium text-gray-700 mb-1">Password</label>
          <input
            v-model="password"
            type="password"
            required
            autocomplete="current-password"
            class="w-full border border-gray-300 rounded px-3 py-2 text-sm focus:outline-none focus:ring-2 focus:ring-gray-400"
          />
        </div>

        <p v-if="error" class="text-sm text-red-600">{{ error }}</p>

        <button
          type="submit"
          :disabled="loading || passkeyLoading"
          class="w-full bg-gray-900 text-white text-sm font-medium rounded px-4 py-2 hover:bg-gray-700 disabled:opacity-50"
        >
          {{ loading ? 'Signing in…' : 'Sign in' }}
        </button>
      </form>

      <div class="flex items-center gap-3">
        <div class="flex-1 h-px bg-gray-200" />
        <span class="text-xs text-gray-400">or</span>
        <div class="flex-1 h-px bg-gray-200" />
      </div>

      <button
        @click="submitPasskey"
        :disabled="loading || passkeyLoading"
        class="w-full border border-gray-300 text-gray-700 text-sm font-medium rounded px-4 py-2 hover:bg-gray-50 disabled:opacity-50 flex items-center justify-center gap-2"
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

const email = ref('')
const password = ref('')
const loading = ref(false)
const passkeyLoading = ref(false)
const error = ref('')

async function submit() {
  loading.value = true
  error.value = ''
  try {
    await auth.login(email.value, password.value)
    if (auth.user?.role === 'student') {
      auth.logout()
      error.value = 'This dashboard is for teachers only.'
      return
    }
    router.push('/')
  } catch {
    error.value = 'Invalid email or password.'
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
    router.push('/')
  } catch (e: any) {
    // NotAllowedError means user cancelled or no passkey was found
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
