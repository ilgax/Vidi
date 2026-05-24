<template>
  <div v-if="showNav" class="flex h-screen bg-gray-50 dark:bg-gray-900">
    <!-- Mobile overlay -->
    <div
      v-if="sidebarOpen"
      class="fixed inset-0 z-40 bg-black/50 lg:hidden"
      @click="sidebarOpen = false"
    ></div>

    <!-- Sidebar -->
    <aside
      class="fixed lg:static inset-y-0 left-0 z-50 w-56 lg:w-48 bg-white dark:bg-gray-800 border-r border-gray-200 dark:border-gray-700 flex flex-col shrink-0 transition-transform lg:translate-x-0"
      :class="sidebarOpen ? 'translate-x-0' : '-translate-x-full'"
    >
      <div class="px-4 py-4 border-b border-gray-200 dark:border-gray-700 flex items-center justify-between">
        <span class="font-bold text-gray-800 dark:text-gray-100 tracking-wider uppercase text-xs">Sayaç Kaç Net</span>
        <button @click="sidebarOpen = false" class="lg:hidden text-gray-400 hover:text-gray-600 dark:hover:text-gray-200">
          <svg xmlns="http://www.w3.org/2000/svg" class="h-5 w-5" fill="none" viewBox="0 0 24 24" stroke="currentColor">
            <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M6 18L18 6M6 6l12 12" />
          </svg>
        </button>
      </div>
      <nav class="flex-1 px-2 py-3 space-y-1">
        <RouterLink to="/" class="nav-link" @click="sidebarOpen = false">Overview</RouterLink>
        <RouterLink v-if="effectiveRole === 'dev'" to="/teachers" class="nav-link" @click="sidebarOpen = false">Teachers</RouterLink>
        <RouterLink v-if="effectiveRole === 'dev'" to="/impersonate" class="nav-link" @click="sidebarOpen = false">Impersonate</RouterLink>
        <RouterLink v-if="effectiveRole === 'dev'" to="/metrics" class="nav-link" @click="sidebarOpen = false">Metrics</RouterLink>
        <RouterLink to="/students" class="nav-link" @click="sidebarOpen = false">Students</RouterLink>
        <RouterLink to="/tokens" class="nav-link" @click="sidebarOpen = false">Tokens</RouterLink>
        <RouterLink to="/alerts" class="nav-link" @click="sidebarOpen = false">Alerts</RouterLink>
        <RouterLink to="/blocks" class="nav-link" @click="sidebarOpen = false">Blocks</RouterLink>
      </nav>
      <div class="px-4 py-3 border-t border-gray-200 dark:border-gray-700 text-xs text-gray-500 dark:text-gray-400">
        <span class="block truncate">{{ auth.user?.name }}{{ auth.user?.surname ? ' ' + auth.user.surname : '' }}</span>
        <RouterLink to="/account" class="block mt-2 text-gray-500 dark:text-gray-400 hover:text-gray-800 dark:hover:text-gray-100">Account</RouterLink>
        <button @click="handleLogout" class="block mt-2 text-red-500 hover:text-red-700 dark:hover:text-red-400">
          Log out
        </button>
        <div class="flex items-center justify-between mt-3">
          <div class="flex items-center gap-2">
            <span v-if="wsStore.status === 'connected'" class="h-2 w-2 rounded-full bg-green-500 animate-pulse" title="Connected"></span>
            <svg v-else-if="wsStore.status === 'connecting'" class="animate-spin h-3 w-3 text-yellow-500" xmlns="http://www.w3.org/2000/svg" fill="none" viewBox="0 0 24 24" title="Connecting">
              <circle class="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" stroke-width="4"></circle>
              <path class="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4zm2 5.291A7.962 7.962 0 014 12H0c0 3.042 1.135 5.824 3 7.938l3-2.647z"></path>
            </svg>
            <span v-else class="h-2 w-2 rounded-full bg-red-500" title="Disconnected"></span>
            <span class="text-xs text-gray-500 dark:text-gray-400 capitalize">{{ wsStore.status }}</span>
            <button v-if="wsStore.status === 'disconnected'" @click="auth.token && wsStore.connect(auth.token)" class="text-xs text-blue-500 hover:underline">Reconnect</button>
          </div>
          <button
            @click="toggle"
            class="flex items-center gap-1.5 text-gray-400 dark:text-gray-500 hover:text-gray-700 dark:hover:text-gray-300"
            :title="isDark ? 'Switch to light mode' : 'Switch to dark mode'"
          >
            <svg v-if="isDark" xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
              <circle cx="12" cy="12" r="4"/>
              <path d="M12 2v2M12 20v2M4.93 4.93l1.41 1.41M17.66 17.66l1.41 1.41M2 12h2M20 12h2M4.93 19.07l1.41-1.41M17.66 6.34l1.41-1.41"/>
            </svg>
            <svg v-else xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
              <path d="M21 12.79A9 9 0 1 1 11.21 3 7 7 0 0 0 21 12.79z"/>
            </svg>
          </button>
        </div>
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

      <!-- Mobile header -->
      <div class="lg:hidden flex items-center gap-3 px-4 py-2 border-b border-gray-200 dark:border-gray-700 bg-white dark:bg-gray-800">
        <button @click="sidebarOpen = true" class="text-gray-500 dark:text-gray-400 hover:text-gray-700 dark:hover:text-gray-200">
          <svg xmlns="http://www.w3.org/2000/svg" class="h-5 w-5" fill="none" viewBox="0 0 24 24" stroke="currentColor">
            <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M4 6h16M4 12h16M4 18h16" />
          </svg>
        </button>
        <span class="font-bold text-gray-800 dark:text-gray-100 text-xs tracking-wider uppercase">Sayaç Kaç Net</span>
      </div>

      <div class="p-6">
        <RouterView />
      </div>
    </main>

    <!-- Toast container -->
    <ToastContainer />

    <!-- Confirm dialog -->
    <ConfirmModal />
  </div>

  <!-- No nav on login page -->
  <RouterView v-else />

  <!-- FCM foreground notification toast -->
  <Transition name="fcm-toast">
    <div
      v-if="fcmToast"
      class="fixed bottom-5 right-5 z-40 max-w-sm bg-red-600 text-white rounded-lg shadow-lg px-4 py-3"
    >
      <p class="font-semibold text-sm">{{ fcmToast.title }}</p>
      <p class="text-xs mt-0.5 opacity-90">{{ fcmToast.body }}</p>
    </div>
  </Transition>
</template>

<script setup lang="ts">
import { ref, computed, onMounted, watch } from 'vue'
import { useRoute, useRouter, RouterLink, RouterView } from 'vue-router'
import { useAuthStore } from './stores/auth'
import { useWsStore } from './stores/ws'
import { useTheme } from './composables/useTheme'
import { onForegroundMessage } from './firebase'
import ToastContainer from './components/ToastContainer.vue'
import ConfirmModal from './components/ConfirmModal.vue'

const auth = useAuthStore()
const wsStore = useWsStore()
const route = useRoute()
const router = useRouter()
const { isDark, toggle } = useTheme()

// Drive the single shared WebSocket connection from here.
// When a token is available (login or page-refresh restore), connect.
// When it disappears (logout), the auth store already calls wsStore.disconnect().
watch(
  () => auth.token,
  (token) => {
    if (token) wsStore.connect(token)
  },
  { immediate: true },
)

const sidebarOpen = ref(false)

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
.fcm-toast-enter-active, .fcm-toast-leave-active { transition: all 0.3s ease; }
.fcm-toast-enter-from, .fcm-toast-leave-to { opacity: 0; transform: translateY(12px); }
</style>
