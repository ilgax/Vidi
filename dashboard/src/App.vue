<template>
  <div v-if="showNav" class="flex min-h-screen bg-slate-50 dark:bg-slate-900">
    <!-- Mobile overlay -->
    <div
      v-if="sidebarOpen"
      class="fixed inset-0 z-40 bg-slate-900/50 backdrop-blur-sm lg:hidden"
      @click="sidebarOpen = false"
    ></div>

    <!-- Sidebar -->
    <aside
      class="fixed inset-y-0 left-0 z-50 w-64 lg:sticky lg:top-0 lg:inset-y-auto lg:h-screen lg:w-56 bg-white dark:bg-slate-900 border-r border-slate-200 dark:border-slate-800 flex flex-col shrink-0 transition-transform lg:translate-x-0 shadow-lg lg:shadow-none"
      :class="sidebarOpen ? 'translate-x-0' : '-translate-x-full'"
    >
      <div class="px-5 py-5 border-b border-slate-200 dark:border-slate-800 flex items-center justify-between">
        <div class="flex items-center gap-2">
          <div class="w-7 h-7 rounded-lg bg-brand-600 flex items-center justify-center shadow-sm">
            <svg xmlns="http://www.w3.org/2000/svg" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="white" stroke-width="2.5" stroke-linecap="round" stroke-linejoin="round">
              <path d="M2 12s3-7 10-7 10 7 10 7-3 7-10 7-10-7-10-7z"/>
              <circle cx="12" cy="12" r="3"/>
            </svg>
          </div>
          <span class="font-bold text-slate-800 dark:text-slate-100 tracking-tight text-sm">Vidi</span>
        </div>
        <button @click="sidebarOpen = false" class="lg:hidden text-slate-400 hover:text-slate-600 dark:hover:text-slate-200" :aria-label="$t('app.close_navigation')">
          <svg xmlns="http://www.w3.org/2000/svg" class="h-5 w-5" fill="none" viewBox="0 0 24 24" stroke="currentColor">
            <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M6 18L18 6M6 6l12 12" />
          </svg>
        </button>
      </div>
      <nav class="flex-1 px-3 py-4 space-y-1">
        <RouterLink to="/" class="nav-link" @click="sidebarOpen = false">{{ $t('nav.home') }}</RouterLink>
        <RouterLink v-if="effectiveRole === 'dev'" to="/teachers" class="nav-link" @click="sidebarOpen = false">{{ $t('nav.teachers') }}</RouterLink>
        <RouterLink v-if="effectiveRole === 'dev'" to="/impersonate" class="nav-link" @click="sidebarOpen = false">{{ $t('nav.impersonate') }}</RouterLink>
        <RouterLink v-if="effectiveRole === 'dev'" to="/metrics" class="nav-link" @click="sidebarOpen = false">{{ $t('nav.metrics') }}</RouterLink>
        <RouterLink v-if="effectiveRole === 'dev'" to="/backups" class="nav-link" @click="sidebarOpen = false">{{ backupLabel }}</RouterLink>
        <RouterLink v-if="effectiveRole === 'dev'" to="/android-updates" class="nav-link" @click="sidebarOpen = false">{{ $t('nav.android_updates') }}</RouterLink>
        <RouterLink v-if="effectiveRole === 'dev'" to="/maintenance" class="nav-link" @click="sidebarOpen = false">{{ $t('home.maintenance.title') }}</RouterLink>
        <RouterLink to="/students" class="nav-link" @click="sidebarOpen = false">{{ $t('nav.students') }}</RouterLink>
        <RouterLink to="/tokens" class="nav-link" @click="sidebarOpen = false">{{ $t('nav.tokens') }}</RouterLink>
        <RouterLink to="/alerts" class="nav-link" @click="sidebarOpen = false">{{ $t('nav.alerts') }}<IncidentBadge audience="teacher" /></RouterLink>
        <RouterLink v-if="effectiveRole === 'dev'" to="/system-alerts" class="nav-link" @click="sidebarOpen = false">{{ $t('incidents.system') }}<IncidentBadge audience="dev" /></RouterLink>
        <RouterLink to="/blocks" class="nav-link" @click="sidebarOpen = false">{{ $t('nav.blocks') }}</RouterLink>
      </nav>
      <div class="px-5 py-4 border-t border-slate-200 dark:border-slate-800 text-xs text-slate-500 dark:text-slate-400">
        <span class="block truncate font-medium text-slate-700 dark:text-slate-300">{{ auth.user?.name }}{{ auth.user?.surname ? ' ' + auth.user.surname : '' }}</span>
        <RouterLink to="/account" class="block mt-2 text-slate-500 dark:text-slate-400 hover:text-brand-600 dark:hover:text-brand-400 transition-colors">{{ $t('app.account') }}</RouterLink>
        <button @click="handleLogout" class="block mt-2 text-slate-500 hover:text-rose-600 dark:hover:text-rose-400 transition-colors">
          {{ $t('app.logout') }}
        </button>
        <div class="flex items-center justify-between mt-4">
          <div class="flex items-center gap-2">
            <span v-if="wsStore.status === 'connected'" class="h-2 w-2 rounded-full bg-emerald-500 animate-pulse" :title="$t('app.connected')"></span>
            <svg v-else-if="wsStore.status === 'connecting'" class="animate-spin h-3 w-3 text-amber-500" xmlns="http://www.w3.org/2000/svg" fill="none" viewBox="0 0 24 24" :title="$t('app.connecting')">
              <circle class="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" stroke-width="4"></circle>
              <path class="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4zm2 5.291A7.962 7.962 0 014 12H0c0 3.042 1.135 5.824 3 7.938l3-2.647z"></path>
            </svg>
            <span v-else class="h-2 w-2 rounded-full bg-rose-500" :title="$t('app.disconnected')"></span>
            <span class="text-xs text-slate-500 dark:text-slate-400 capitalize font-medium">{{ $t('app.' + wsStore.status) }}</span>
            <button v-if="wsStore.status === 'disconnected'" @click="auth.token && wsStore.connect(auth.token)" class="text-[10px] uppercase tracking-wider font-bold text-blue-600 hover:underline">{{ $t('app.reconnect') }}</button>
          </div>
          <button
            @click="toggle"
            class="flex items-center justify-center h-6 w-6 rounded-full bg-slate-200 dark:bg-slate-700 text-slate-500 dark:text-slate-400 hover:text-slate-700 dark:hover:text-slate-200 transition-colors"
            :title="$t(isDark ? 'app.switch_to_light' : 'app.switch_to_dark')"
            :aria-label="$t(isDark ? 'app.switch_to_light' : 'app.switch_to_dark')"
          >
            <svg v-if="isDark" xmlns="http://www.w3.org/2000/svg" width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
              <circle cx="12" cy="12" r="4"/>
              <path d="M12 2v2M12 20v2M4.93 4.93l1.41 1.41M17.66 17.66l1.41 1.41M2 12h2M20 12h2M4.93 19.07l1.41-1.41M17.66 6.34l1.41-1.41"/>
            </svg>
            <svg v-else xmlns="http://www.w3.org/2000/svg" width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
              <path d="M21 12.79A9 9 0 1 1 11.21 3 7 7 0 0 0 21 12.79z"/>
            </svg>
          </button>
        </div>
      </div>
    </aside>

    <!-- Main content -->
    <main class="min-w-0 flex-1">
      <!-- Impersonation banner -->
      <div v-if="auth.impersonateUser" class="bg-amber-50 dark:bg-amber-900/30 border-b border-amber-200 dark:border-amber-800 px-6 py-3 flex flex-wrap gap-2 items-center justify-between text-sm shadow-sm">
        <span class="text-amber-800 dark:text-amber-300">
          <span class="font-bold uppercase tracking-wider text-[10px] mr-2 bg-amber-200 dark:bg-amber-800 px-1.5 py-0.5 rounded">{{ $t('app.impersonating') }}</span>
          <strong>{{ impersonateName }}</strong> ({{ $t('app.roles.' + auth.impersonateUser.role) }})
        </span>
        <button @click="auth.stopImpersonating()" class="text-amber-700 dark:text-amber-400 font-medium hover:text-amber-900 dark:hover:text-amber-200 text-xs transition-colors">
          {{ $t('app.stop_impersonating') }} &times;
        </button>
      </div>

      <!-- Mobile header -->
      <div class="lg:hidden flex items-center justify-between px-5 py-3 border-b border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900 shadow-sm sticky top-0 z-30">
        <span class="font-bold text-slate-800 dark:text-slate-100 text-sm tracking-tight">Vidi</span>
        <button @click="sidebarOpen = true" class="text-slate-500 dark:text-slate-400 hover:text-slate-700 dark:hover:text-slate-200 p-1" :aria-label="$t('app.open_navigation')">
          <svg xmlns="http://www.w3.org/2000/svg" class="h-6 w-6" fill="none" viewBox="0 0 24 24" stroke="currentColor">
            <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M4 6h16M4 12h16M4 18h16" />
          </svg>
        </button>
      </div>

      <div class="p-6 max-w-7xl mx-auto">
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
      class="fixed bottom-6 right-6 z-50 max-w-sm bg-slate-900 text-white rounded-xl shadow-xl border border-slate-700 px-5 py-4"
    >
      <p class="font-semibold text-sm">{{ fcmToast.title }}</p>
      <p class="text-sm mt-1 text-slate-300">{{ fcmToast.body }}</p>
      <RouterLink v-if="fcmToast.url" :to="fcmToast.url" class="text-sm underline">{{ $t('incidents.details') }}</RouterLink>
    </div>
  </Transition>
</template>

<script setup lang="ts">
import api from './api'
import IncidentBadge from './components/IncidentBadge.vue'
import { ref, computed, onMounted, onUnmounted, watch } from 'vue'
import { useRoute, useRouter, RouterLink, RouterView } from 'vue-router'
import {useI18n} from 'vue-i18n'
import { useAuthStore } from './stores/auth'
import { useWsStore } from './stores/ws'
import { TOKEN_REFRESHED_EVENT } from './api'
import { useTheme } from './composables/useTheme'
import { onForegroundMessage } from './firebase'
import { shouldDisplayForegroundNotification } from './fcmOwnership'
import ToastContainer from './components/ToastContainer.vue'
import ConfirmModal from './components/ConfirmModal.vue'

const auth = useAuthStore()
const wsStore = useWsStore()
const route = useRoute()
const router = useRouter()
const {t, locale} = useI18n()
watch(() => [locale.value, auth.user?.id], async () => { if (auth.user) { try { await api.put('/teacher/incidents/locale', {locale:locale.value}) } catch { /* Older Core may still be rolling out. */ } } }, {immediate:true})
const { isDark, toggle } = useTheme()

function handleTokenRefreshed(event: Event): void {
  auth.setToken((event as CustomEvent<string>).detail)
}

watch(
  () => auth.token,
  (token) => {
    if (token) wsStore.connect(token)
  },
  { immediate: true },
)

const sidebarOpen = ref(false)

const fcmToast = ref<{ title: string; body: string; url?:string } | null>(null)
let toastTimer: ReturnType<typeof setTimeout> | null = null

onForegroundMessage((payload) => {
  const recipientUserID = payload.data?.recipient_user_id
  if (!shouldDisplayForegroundNotification(auth.user?.id ?? null, recipientUserID)) return
  if (toastTimer) clearTimeout(toastTimer)
  fcmToast.value = {
    title: payload.notification?.title ?? t('app.notification_title'),
    body: payload.notification?.body ?? '',
    url: /^\/(alerts|system-alerts)\?incident=[0-9a-f-]{36}$/.test(payload.data?.url ?? '') ? payload.data?.url : undefined,
  }
  toastTimer = setTimeout(() => { fcmToast.value = null }, 6000)
})

onMounted(() => window.addEventListener(TOKEN_REFRESHED_EVENT, handleTokenRefreshed))
onUnmounted(() => window.removeEventListener(TOKEN_REFRESHED_EVENT, handleTokenRefreshed))

const showNav = computed(() => route.meta.public !== true && !!auth.user)
const effectiveRole = computed(() => auth.impersonateUser?.role ?? auth.user?.role)
const backupLabel = computed(() => locale.value === 'tr' ? 'Yedekler' : 'Backups')
const impersonateName = computed(() => {
  const u = auth.impersonateUser
  if (!u) return ''
  if (u.name && u.surname) return `${u.name} ${u.surname}`
  return u.name ?? u.surname ?? '(unnamed)'
})

async function handleLogout() {
  await auth.logout()
  router.push('/login')
}
</script>

<style scoped>
@reference "tailwindcss";
.nav-link {
  @apply block px-3 py-2 rounded-lg text-sm font-medium text-slate-600 dark:text-slate-400 hover:bg-slate-100 dark:hover:bg-slate-800 hover:text-slate-900 dark:hover:text-slate-200 transition-all;
}
:deep(.nav-link.router-link-active) {
  @apply bg-blue-50 dark:bg-blue-500/10 text-blue-700 dark:text-blue-400 font-semibold;
}
.fcm-toast-enter-active, .fcm-toast-leave-active { transition: all 0.3s ease; }
.fcm-toast-enter-from, .fcm-toast-leave-to { opacity: 0; transform: translateY(12px); }
</style>
