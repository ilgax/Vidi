<template>
  <main class="min-h-screen flex items-center justify-center p-6">
    <section class="w-full max-w-md space-y-5 rounded-xl border border-slate-200 dark:border-slate-700 bg-white dark:bg-slate-900 p-6" aria-labelledby="session-title">
      <h1 id="session-title" class="text-xl font-semibold">{{ $t('login.unavailable_title') }}</h1>
      <p role="status" class="text-sm text-slate-600 dark:text-slate-300">{{ $t('login.unavailable_body') }}</p>
      <button class="btn-primary w-full" :disabled="retrying" @click="retry">{{ $t('login.retry_session') }}</button>
      <button class="btn-secondary w-full" :disabled="retrying" @click="signOut">{{ $t('app.logout') }}</button>
    </section>
  </main>
</template>

<script setup lang="ts">
import { ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useAuthStore } from '../stores/auth'

const route = useRoute()
const router = useRouter()
const auth = useAuthStore()
const retrying = ref(false)

async function retry() {
  retrying.value = true
  const next = route.query.next
  const target = typeof next === 'string' && next.startsWith('/') && !next.startsWith('//') && !next.startsWith('/session-unavailable') ? next : '/'
  try { await router.replace(target) } finally { retrying.value = false }
}

async function signOut() {
  retrying.value = true
  try {
    await auth.logout()
    await router.replace('/login')
  } finally { retrying.value = false }
}
</script>
