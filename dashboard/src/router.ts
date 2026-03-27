import { createRouter, createWebHistory } from 'vue-router'
import { useAuthStore } from './stores/auth'

const router = createRouter({
  history: createWebHistory(),
  routes: [
    { path: '/login', component: () => import('./views/LoginView.vue'), meta: { public: true } },
    { path: '/', component: () => import('./views/StudentsView.vue') },
    { path: '/students/:id', component: () => import('./views/StudentDetailView.vue') },
    { path: '/blocks', component: () => import('./views/BlocksView.vue') },
    { path: '/:pathMatch(.*)*', redirect: '/' },
  ],
})

router.beforeEach(async (to) => {
  const auth = useAuthStore()

  // Try to restore session if we have a token but no user yet
  if (auth.token && !auth.user) {
    try {
      await auth.fetchMe()
    } catch {
      auth.logout()
    }
  }

  if (!to.meta.public && !auth.user) {
    return '/login'
  }

  if (to.path === '/login' && auth.user) {
    return '/'
  }
})

export default router
