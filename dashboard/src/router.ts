import { createRouter, createWebHistory } from 'vue-router'
import { sessionGuard } from './sessionGuard'
import { queueIOSInstalledAppsRefresh } from './deviceDetailAutoRefresh'

const router = createRouter({
  history: createWebHistory(),
  scrollBehavior(to, from, savedPosition) {
    if (savedPosition) return savedPosition
    if (to.hash) return { el: to.hash }
    if (to.path !== from.path) return { left: 0, top: 0 }
    return false
  },
  routes: [
    { path: '/recovery', component: () => import('./views/RecoveryView.vue'), meta: { public: true } },
    { path: '/operations', component: () => import('./views/OperationsView.vue'), meta: { requiresRole: 'dev' } },
    { path: '/operations/blackbox', component: () => import('./views/DeviceBlackboxView.vue'), meta: { requiresRole: 'dev' } },
    { path: '/operations/blackbox/device/:deviceId', component: () => import('./views/DeviceBlackboxView.vue'), meta: { requiresRole: 'dev' } },
    { path: '/operations/logs', component: () => import('./views/OperationsLogsView.vue'), meta: { requiresRole: 'dev' } },
    { path: '/login', component: () => import('./views/LoginView.vue'), meta: { public: true } },
    { path: '/session-unavailable', component: () => import('./views/SessionUnavailableView.vue'), meta: { public: true } },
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

router.beforeEach(sessionGuard)
router.afterEach((to, from) => {
  if (to.path === from.path) return
  const rawDeviceId = to.params.id
  const deviceId = Array.isArray(rawDeviceId) ? rawDeviceId[0] : rawDeviceId
  if (to.matched.some((route) => route.path === '/devices/:id') && deviceId) {
    queueIOSInstalledAppsRefresh(deviceId)
  }
})

export default router
