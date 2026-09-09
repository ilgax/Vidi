<template>
  <div v-if="showNav" class="app-shell">
    <a href="#workspace-main" class="skip-link">{{ $t('console.skip_content') }}</a>
    <aside class="desktop-sidebar"><WorkspaceNavigation /></aside>
    <dialog ref="mobileDialog" class="mobile-navigation-dialog" :aria-label="$t('console.navigation')" @close="mobileOpen = false" @click="($event.target === mobileDialog) && closeMobile()">
      <WorkspaceNavigation v-if="mobileOpen" mobile @navigate="closeMobile" />
    </dialog>
    <div class="workspace-main">
      <header class="workspace-topbar">
        <button class="icon-button mobile-menu-button" :aria-label="$t('app.open_navigation')" @click="openMobile"><UiIcon name="menu" /></button>
        <div class="workspace-breadcrumb"><span>{{ $t('console.workspace') }}</span><UiIcon name="chevron" /><strong>{{ currentPage }}</strong></div>
        <div class="topbar-actions">
          <div class="connection-status" role="status"><span class="status-dot" :class="'status-' + wsStore.status"></span><span>{{ $t('app.' + wsStore.status) }}</span><button v-if="wsStore.status === 'disconnected'" @click="auth.token && wsStore.connect(auth.token)">{{ $t('app.reconnect') }}</button></div>
          <CommandMenu />
        </div>
      </header>
      <div v-if="auth.impersonateUser" class="impersonation-banner">
        <span>{{ $t('app.impersonating') }} <strong>{{ impersonateName }}</strong> · {{ $t('app.roles.' + auth.impersonateUser.role) }}</span>
        <button @click="auth.stopImpersonating()">{{ $t('app.stop_impersonating') }} &times;</button>
      </div>
      <main id="workspace-main" tabindex="-1" class="workspace-content"><RouterView :key="`${auth.impersonateUser?.id ?? auth.user?.id}:${route.path}`" /></main>
    </div>
    <ToastContainer />
    <ConfirmModal />
  </div>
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
import WorkspaceNavigation from './components/WorkspaceNavigation.vue'
import CommandMenu from './components/CommandMenu.vue'
import UiIcon from './components/UiIcon.vue'
import { navigationForRole, matchesNavigation } from './navigation'
import { ref, computed, onMounted, onUnmounted, watch, nextTick } from 'vue'
import { useRoute, RouterLink, RouterView } from 'vue-router'
import {useI18n} from 'vue-i18n'
import { useAuthStore } from './stores/auth'
import { useWsStore } from './stores/ws'
import { TOKEN_REFRESHED_EVENT } from './api'
import { onForegroundMessage } from './firebase'
import { shouldDisplayForegroundNotification } from './fcmOwnership'
import ToastContainer from './components/ToastContainer.vue'
import ConfirmModal from './components/ConfirmModal.vue'

const auth = useAuthStore()
const wsStore = useWsStore()
const route = useRoute()
const {t, locale} = useI18n()
watch(locale, value => { document.documentElement.lang = value }, { immediate: true })
watch(() => [locale.value, auth.user?.id], async () => { if (auth.user) { try { await api.put('/teacher/incidents/locale', {locale:locale.value}) } catch { /* Older Core may still be rolling out. */ } } }, {immediate:true})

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

const mobileDialog = ref<HTMLDialogElement>()
const mobileOpen = ref(false)
async function openMobile() {
  mobileOpen.value = true
  await nextTick()
  mobileDialog.value?.showModal()
}
function closeMobile() {
  mobileDialog.value?.close()
  mobileOpen.value = false
}
watch(() => route.fullPath, closeMobile)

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
const currentPage = computed(() => {
  if (route.path.startsWith('/devices/')) return t('console.device_details')
  if (route.path.startsWith('/students/')) return t('console.student_details')
  if (route.path === '/account') return t('app.account')
  const item = navigationForRole(effectiveRole.value ?? '').find(item => matchesNavigation(route.path, item.path))
  return item ? t(item.label) : t('console.overview')
})
const impersonateName = computed(() => {
  const u = auth.impersonateUser
  if (!u) return ''
  if (u.name && u.surname) return `${u.name} ${u.surname}`
  return u.name ?? u.surname ?? '(unnamed)'
})


</script>


<style scoped>
.fcm-toast-enter-active, .fcm-toast-leave-active { transition: opacity .2s, transform .2s; }
.fcm-toast-enter-from, .fcm-toast-leave-to { opacity: 0; transform: translateY(12px); }
</style>
