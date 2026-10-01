import { createRouter, createWebHistory } from 'vue-router'
import { sessionGuard } from './sessionGuard'
import {legacyDeviceLocation} from './activityNavigation'
import { devicePublicReferenceGuard } from './devicePublicReference'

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
    { path: '/devices/:id/:section(overview|apps|protection|settings)?', component: () => import('./views/DeviceDetailView.vue') },
    { path: '/devices/:id/:legacy(media|network|blocks|screen-time)', redirect: to => ({path: '/activity/' + to.params.legacy, query: {...to.query, device_id: to.params.id}}) },
    { path: '/activity', redirect: to => ({path: '/activity/overview', query: to.query}) },
    { path: '/activity/:section(overview|screen-time|media|network|blocks)', component: () => import('./views/ActivityView.vue') },
    { path: '/operations/devices/:id', component: () => import('./views/InternalDeviceDetailView.vue'), meta: {requiresRole: 'dev'} },
    { path: '/teachers', component: () => import('./views/TeachersView.vue'), meta: { requiresRole: 'dev' } },
    { path: '/impersonate', redirect: '/teachers' },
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
router.beforeEach(devicePublicReferenceGuard)
router.beforeEach(to => to.path.startsWith('/devices/') ? legacyDeviceLocation(String(to.params.id), to.hash) : undefined)

export default router
