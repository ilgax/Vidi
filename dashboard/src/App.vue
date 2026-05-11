<template>
  <div v-if="showNav" class="flex h-screen bg-gray-50 dark:bg-gray-900">
    <!-- Sidebar -->
    <aside class="w-48 bg-white dark:bg-gray-800 border-r border-gray-200 dark:border-gray-700 flex flex-col shrink-0">
      <div class="px-4 py-4 border-b border-gray-200 dark:border-gray-700">
        <span class="font-bold text-gray-800 dark:text-gray-100 tracking-wider uppercase text-xs">Sayaç Kaç Net</span>
      </div>
      <nav class="flex-1 px-2 py-3 space-y-1">
        <RouterLink to="/" class="nav-link">Overview</RouterLink>
        <RouterLink v-if="effectiveRole === 'dev'" to="/teachers" class="nav-link">Teachers</RouterLink>
        <RouterLink v-if="effectiveRole === 'dev'" to="/impersonate" class="nav-link">Impersonate</RouterLink>
        <RouterLink v-if="effectiveRole === 'dev'" to="/metrics" class="nav-link">Metrics</RouterLink>
        <RouterLink to="/students" class="nav-link">Students</RouterLink>
        <RouterLink to="/tokens" class="nav-link">Tokens</RouterLink>
        <RouterLink to="/alerts" class="nav-link">Alerts</RouterLink>
        <RouterLink to="/blocks" class="nav-link">Blocks</RouterLink>
      </nav>
      <div class="px-4 py-3 border-t border-gray-200 dark:border-gray-700 text-xs text-gray-500 dark:text-gray-400">
        <span class="block truncate">{{ auth.user?.name }}{{ auth.user?.surname ? ' ' + auth.user.surname : '' }}</span>
        <RouterLink to="/account" class="block mt-2 text-gray-500 dark:text-gray-400 hover:text-gray-800 dark:hover:text-gray-100">Account</RouterLink>
        <button @click="handleLogout" class="block mt-2 text-red-500 hover:text-red-700 dark:hover:text-red-400">
          Log out
        </button>
        <button
          @click="toggle"
          class="flex items-center gap-1.5 mt-3 text-gray-400 dark:text-gray-500 hover:text-gray-700 dark:hover:text-gray-300"
        >
          <!-- Sun icon (shown in dark mode — click to go light) -->
          <svg v-if="isDark" xmlns="http://www.w3.org/2000/svg" width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
            <circle cx="12" cy="12" r="4"/>
            <path d="M12 2v2M12 20v2M4.93 4.93l1.41 1.41M17.66 17.66l1.41 1.41M2 12h2M20 12h2M4.93 19.07l1.41-1.41M17.66 6.34l1.41-1.41"/>
          </svg>
          <!-- Moon icon (shown in light mode — click to go dark) -->
          <svg v-else xmlns="http://www.w3.org/2000/svg" width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
            <path d="M21 12.79A9 9 0 1 1 11.21 3 7 7 0 0 0 21 12.79z"/>
          </svg>
          {{ isDark ? 'Light mode' : 'Dark mode' }}
        </button>
      </div>
    </aside>

    <!-- Main content -->
    <main class="flex-1 overflow-y-auto">
      <!-- Impersonation banner -->
      <div v-if="auth.impersonateUser" class="bg-yellow-100 dark:bg-yellow-900/40 border-b border-yellow-300 dark:border-yellow-700 px-6 py-2 flex items-center justify-between text-sm">
        <span class="text-yellow-800 dark:text-yellow-300">
          Impersonating <strong>{{ impersonateName }}</strong> ({{ auth.impersonateUser.role }})
          — all API calls use their identity
        </span>
        <button @click="auth.stopImpersonating()" class="text-yellow-700 dark:text-yellow-400 underline hover:no-underline text-xs">
          Stop impersonating
        </button>
      </div>
      <div class="p-6">
        <RouterView />
      </div>
    </main>
  </div>

  <!-- No nav on login page -->
  <RouterView v-else />

  <!-- FCM foreground notification toast -->
  <Transition name="toast">
    <div
      v-if="fcmToast"
      class="fixed bottom-5 right-5 z-50 max-w-sm bg-red-600 text-white rounded-lg shadow-lg px-4 py-3"
    >
      <p class="font-semibold text-sm">{{ fcmToast.title }}</p>
      <p class="text-xs mt-0.5 opacity-90">{{ fcmToast.body }}</p>
    </div>
  </Transition>
</template>

<script setup lang="ts">
import { computed, ref, onMounted } from 'vue'
import { useRoute, useRouter, RouterLink, RouterView } from 'vue-router'
import { useAuthStore } from './stores/auth'
import { useTheme } from './composables/useTheme'
import { onForegroundMessage } from './firebase'

const auth = useAuthStore()
const route = useRoute()
const router = useRouter()
const { isDark, toggle } = useTheme()

// Simple foreground notification toast
const fcmToast = ref<{ title: string; body: string } | null>(null)
let toastTimer: ReturnType<typeof setTimeout> | null = null

onForegroundMessage((payload) => {
  if (toastTimer) clearTimeout(toastTimer)
  fcmToast.value = {
    title: payload.notification?.title ?? 'Sayaç Kaç Net Alert',
    body: payload.notification?.body ?? '',
  }
  toastTimer = setTimeout(() => { fcmToast.value = null }, 6000)
})

onMounted(() => {})

const showNav = computed(() => route.meta.public !== true && !!auth.user)
const effectiveRole = computed(() => auth.impersonateUser?.role ?? auth.user?.role)
const impersonateName = computed(() => {
  const u = auth.impersonateUser
  if (!u) return ''
  if (u.name && u.surname) return `${u.name} ${u.surname}`
  return u.name ?? u.surname ?? '(unnamed)'
})

function handleLogout() {
  auth.logout()
  router.push('/login')
}
</script>

<style scoped>
@reference "tailwindcss";
.nav-link {
  @apply block px-3 py-2 rounded text-sm text-gray-600 dark:text-gray-300 hover:bg-gray-100 dark:hover:bg-gray-700 hover:text-gray-900 dark:hover:text-gray-100;
}
:deep(.nav-link.router-link-active) {
  @apply bg-gray-100 dark:bg-gray-700 text-gray-900 dark:text-gray-100 font-medium;
}
.toast-enter-active, .toast-leave-active { transition: all 0.3s ease; }
.toast-enter-from, .toast-leave-to { opacity: 0; transform: translateY(12px); }
</style>
