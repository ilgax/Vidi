import type { NavigationGuard } from 'vue-router'
import { useAuthStore } from './stores/auth'

export const sessionGuard: NavigationGuard = async (to) => {
  const auth = useAuthStore()
  // This page contains no account data and must remain reachable during an outage.
  if (to.path === '/session-unavailable' || to.path === '/recovery') return

  if (auth.token && !auth.user) {
    try {
      await auth.fetchMe()
    } catch (error: any) {
      if (error.response?.status === 401) {
        await auth.logout()
      } else {
        return { path: '/session-unavailable', query: { next: to.fullPath } }
      }
    }
    if (auth.user) {
      await auth.fetchPasskeyStatus()
      // Push registration must not invalidate an authenticated session.
      void auth.registerFcmToken().catch(() => {})
    }
  }

  if (!to.meta.public && !auth.user) return '/login'
  if (auth.user?.role === 'student') {
    await auth.logout()
    return '/login'
  }
  if (to.meta.requiresRole === 'dev' && auth.effectiveRole !== 'dev') return '/'
  if (to.path.startsWith('/operations') && auth.impersonateUser) return '/'
  if (to.path === '/login' && auth.user) return '/'
}
