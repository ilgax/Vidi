<template>
  <div v-if="showNav" class="app-shell" :class="{ 'sidebar-hidden': sidebarHidden }">
    <a href="#workspace-main" class="skip-link">{{ $t('console.skip_content') }}</a>
    <aside v-show="!sidebarHidden" id="desktop-navigation" class="desktop-sidebar"><WorkspaceNavigation ref="desktopNavigation" @collapse="hideSidebar" @search="commandMenu?.open()" /></aside>
    <dialog ref="mobileDialog" class="mobile-navigation-dialog" :aria-label="$t('console.navigation')" @close="mobileOpen = false" @click="($event.target === mobileDialog) && closeMobile()">
      <WorkspaceNavigation v-if="mobileOpen" mobile @navigate="closeMobile" @search="commandMenu?.open()" />
    </dialog>
    <div class="workspace-main">
      <button v-if="sidebarHidden" ref="sidebarOpener" class="icon-button navigation-launcher desktop-navigation-launcher" :aria-label="$t('app.show_sidebar')" :title="$t('app.show_sidebar')" aria-controls="desktop-navigation" :aria-expanded="false" @click="showSidebar"><UiIcon name="panel-open" /></button>
      <header class="mobile-topbar">
        <RouterLink to="/" class="brand-lockup"><span class="brand-mark"><UiIcon name="eye" /></span><span class="brand-name">Vidi</span></RouterLink>
        <button class="icon-button mobile-menu-button" :aria-label="$t('app.open_navigation')" :aria-expanded="mobileOpen" @click="openMobile"><UiIcon name="menu" /></button>
      </header>
      <div v-if="auth.impersonateUser" class="impersonation-banner">
        <span>{{ $t('app.impersonating') }} <strong>{{ impersonateName }}</strong> · {{ $t('app.roles.' + auth.impersonateUser.role) }}</span>
        <button @click="auth.stopImpersonating()">{{ $t('app.stop_impersonating') }} &times;</button>
      </div>
      <main id="workspace-main" tabindex="-1" class="workspace-content"><RouterView v-slot="{ Component }"><Transition name="page" mode="out-in"><component :is="Component" :key="routerViewKey" /></Transition></RouterView></main>
    </div>
    <CommandMenu ref="commandMenu" @open="closeMobile" />
    <ToastContainer />
    <ConfirmModal />
  </div>
  <RouterView v-else />

  <!-- FCM foreground notification toast -->
  <Transition name="fcm-toast">
    <div
      v-if="fcmToast"
      class="fixed bottom-6 right-6 z-50 max-w-sm rounded-2xl bg-slate-900 px-5 py-4 text-white shadow-lg dark:bg-slate-100 dark:text-slate-900"
    >
      <p class="font-semibold text-sm">{{ fcmToast.title }}</p>
      <p class="mt-1 text-sm opacity-80">{{ fcmToast.body }}</p>
      <RouterLink v-if="fcmToast.url" :to="fcmToast.url" class="text-sm underline">{{ $t('incidents.details') }}</RouterLink>
    </div>
  </Transition>
</template>


<script setup lang="ts">
import api from './api'
import {invalidateRefreshScope} from './composables/useRefreshResource'
import WorkspaceNavigation from './components/WorkspaceNavigation.vue'
import CommandMenu from './components/CommandMenu.vue'
import UiIcon from './components/UiIcon.vue'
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
const ownershipRevision = ref(0)
function ownershipChanged() { invalidateRefreshScope(); ownershipRevision.value++; fcmToast.value = null; wsStore.resetPendingCount() }
wsStore.on('student_transferred', ownershipChanged)
onUnmounted(() => wsStore.off('student_transferred', ownershipChanged))
const route = useRoute()
const recoveryRoute = computed(() => route.path === '/recovery' || (!route.name && window.location.pathname === '/recovery'))
const {t, locale} = useI18n()
watch(locale, value => { document.documentElement.lang = value }, { immediate: true })
watch(() => [locale.value, auth.user?.id, recoveryRoute.value], async () => { if (auth.user && !recoveryRoute.value) { try { await api.put('/teacher/incidents/locale', {locale:locale.value}) } catch { /* Older Core may still be rolling out. */ } } }, {immediate:true})

function handleTokenRefreshed(event: Event): void {
  auth.setToken((event as CustomEvent<string>).detail)
}

watch(
  () => [auth.token, recoveryRoute.value] as const,
  ([token, recovery]) => {
    if (recovery) wsStore.disconnect()
    else if (token) wsStore.connect(token)
    else wsStore.disconnect()
  },
  { immediate: true },
)

const mobileDialog = ref<HTMLDialogElement>()
const mobileOpen = ref(false)
const commandMenu = ref<InstanceType<typeof CommandMenu>>()
const desktopNavigation = ref<InstanceType<typeof WorkspaceNavigation>>()
const sidebarOpener = ref<HTMLButtonElement>()
const sidebarHidden = ref(false)
try { sidebarHidden.value = localStorage.getItem('vidi.sidebar.hidden') === 'true' } catch { /* Storage is optional. */ }
watch(sidebarHidden, value => { try { localStorage.setItem('vidi.sidebar.hidden', String(value)) } catch { /* Storage is optional. */ } })
async function hideSidebar() {
  sidebarHidden.value = true
  await nextTick()
  sidebarOpener.value?.focus({preventScroll: true})
}
async function showSidebar() {
  sidebarHidden.value = false
  await nextTick()
  desktopNavigation.value?.focusToggle()
}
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
  if (recoveryRoute.value) return
  const recipientUserID = payload.data?.recipient_user_id
  if (!shouldDisplayForegroundNotification(auth.user?.id ?? null, recipientUserID)) return
  if (toastTimer) clearTimeout(toastTimer)
  fcmToast.value = {
    title: payload.notification?.title ?? t('app.notification_title'),
    body: payload.notification?.body ?? '',
    url: /^\/(?:(?:alerts|system-alerts)\?incident=[0-9a-f-]{36}|blocks\?tab=requests&request=[0-9a-f-]{36})$/.test(payload.data?.url ?? '') ? payload.data?.url : undefined,
  }
  toastTimer = setTimeout(() => { fcmToast.value = null }, 6000)
})

onMounted(() => window.addEventListener(TOKEN_REFRESHED_EVENT, handleTokenRefreshed))
onUnmounted(() => window.removeEventListener(TOKEN_REFRESHED_EVENT, handleTokenRefreshed))

const showNav = computed(() => route.meta.public !== true && !!auth.user)
const routerViewKey = computed(() => {
  const identity = auth.impersonateUser?.id ?? auth.user?.id
  const page = route.path.startsWith('/devices/') ? `/devices/${route.params.id}` : route.path
  return `${identity}:${page}:${ownershipRevision.value}`
})
const impersonateName = computed(() => {
  const u = auth.impersonateUser
  if (!u) return ''
  if (u.name && u.surname) return `${u.name} ${u.surname}`
  return u.name ?? u.surname ?? '(unnamed)'
})


</script>


<style scoped>
.fcm-toast-enter-active, .fcm-toast-leave-active { transition: opacity .35s var(--ease), transform .35s var(--ease); }
.fcm-toast-enter-from, .fcm-toast-leave-to { opacity: 0; transform: translateY(12px); }
</style>
