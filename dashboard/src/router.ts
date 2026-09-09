import { createRouter, createWebHistory } from 'vue-router'
import { useAuthStore } from './stores/auth'

const router = createRouter({
  history: createWebHistory(),
  scrollBehavior(to, from, savedPosition) {
    if (savedPosition) return savedPosition
    if (to.hash) return { el: to.hash }
    if (to.path !== from.path) return { left: 0, top: 0 }
    return false
  },
  routes: [
    { path: '/login', component: () => import('./views/LoginView.vue'), meta: { public: true } },
    { path: '/', component: () => import('./views/HomeView.vue') },
    { path: '/students', component: () => import('./views/StudentsView.vue') },
    { path: '/students/:id', component: () => import('./views/StudentDetailView.vue') },
    { path: '/devices/:id', component: () => import('./views/DeviceDetailView.vue') },
    { path: '/teachers', component: () => import('./views/TeachersView.vue'), meta: { requiresRole: 'dev' } },
    { path: '/impersonate', component: () => import('./views/ImpersonateView.vue'), meta: { requiresRole: 'dev' } },
    { path: '/metrics', component: () => import('./views/MetricsView.vue'), meta: { requiresRole: 'dev' } },
    { path: '/backups', component: () => import('./views/BackupsView.vue'), meta: { requiresRole: 'dev' } },
    { path: '/android-updates', component: () => import('./views/AndroidUpdatesView.vue'), meta: { requiresRole: 'dev' } },
    { path: '/maintenance', component: () => import('./views/MaintenanceView.vue'), meta: { requiresRole: 'dev' } },
    { path: '/tokens', component: () => import('./views/TokensView.vue') },
    { path: '/tokens/:id', component: () => import('./views/TokenDetailView.vue') },
    { path: '/alerts', component: () => import('./views/IncidentsView.vue') },
    { path: '/system-alerts', component: () => import('./views/IncidentsView.vue'), meta: { requiresRole: 'dev' } },
    { path: '/blocks', component: () => import('./views/BlocksView.vue') },
    { path: '/account', component: () => import('./views/AccountView.vue') },
    { path: '/:pathMatch(.*)*', redirect: '/' },
  ],
})

router.beforeEach(async (to) => {
  const auth = useAuthStore()

  // Try to restore session if we have a token but no user yet
  if (auth.token && !auth.user) {
    try {
      await auth.fetchMe()
      await auth.fetchPasskeyStatus()
      await auth.registerFcmToken()
    } catch {
      await auth.logout()
    }
  }

  if (!to.meta.public && !auth.user) {
    return '/login'
  }

  if (auth.user?.role === 'student') {
    await auth.logout()
    return '/login'
  }

  if (to.meta.requiresRole === 'dev' && auth.effectiveRole !== 'dev') {
    return '/'
  }

  if (to.path === '/login' && auth.user) {
    return '/'
  }
})

export default router
