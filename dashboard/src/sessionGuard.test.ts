import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createMemoryHistory, createRouter } from 'vue-router'

const { auth } = vi.hoisted(() => ({ auth: {
  token: 'saved-token' as string | null,
  user: null as { role: string } | null,
  effectiveRole: 'teacher',
  fetchMe: vi.fn(), fetchPasskeyStatus: vi.fn(), registerFcmToken: vi.fn(), logout: vi.fn(),
} }))
vi.mock('./stores/auth', () => ({ useAuthStore: () => auth }))
import { sessionGuard } from './sessionGuard'

function makeRouter() {
  const router = createRouter({ history: createMemoryHistory(), routes: [
    { path: '/', component: {} },
    { path: '/students/:id', component: {} },
    { path: '/teachers', component: {}, meta: { requiresRole: 'dev' } },
    { path: '/login', component: {}, meta: { public: true } },
    { path: '/session-unavailable', component: {}, meta: { public: true } },
  ] })
  router.beforeEach(sessionGuard)
  return router
}

describe('session restoration during an outage', () => {
  beforeEach(() => {
    auth.token = 'saved-token'
    auth.user = null
    auth.effectiveRole = 'teacher'
    auth.fetchMe.mockReset().mockImplementation(async () => { auth.user = { role: 'teacher' } })
    auth.fetchPasskeyStatus.mockReset().mockResolvedValue(undefined)
    auth.registerFcmToken.mockReset().mockResolvedValue(undefined)
    auth.logout.mockReset().mockImplementation(async () => { auth.token = null; auth.user = null })
  })

  it.each([503, 500, 429, undefined])('retains the token on %s and resumes the original page after recovery', async (status) => {
    const router = makeRouter()
    auth.fetchMe.mockRejectedValueOnce({ response: status ? { status } : undefined })
    await router.push('/students/123?tab=devices')
    expect(router.currentRoute.value.path).toBe('/session-unavailable')
    expect(router.currentRoute.value.query.next).toBe('/students/123?tab=devices')
    expect(auth.token).toBe('saved-token')
    expect(auth.logout).not.toHaveBeenCalled()
    expect(auth.user).toBeNull()
    await router.replace(String(router.currentRoute.value.query.next))
    expect(router.currentRoute.value.fullPath).toBe('/students/123?tab=devices')
  })

  it('still logs out a rejected session', async () => {
    const router = makeRouter()
    auth.fetchMe.mockRejectedValueOnce({ response: { status: 401 } })
    await router.push('/')
    expect(router.currentRoute.value.path).toBe('/login')
    expect(auth.token).toBeNull()
  })

  it('preserves teacher-only and developer-only access rules', async () => {
    const router = makeRouter()
    await router.push('/teachers')
    expect(router.currentRoute.value.path).toBe('/')
    auth.user = { role: 'student' }
    await router.push('/students/123')
    expect(router.currentRoute.value.path).toBe('/login')
  })

  it('does not lose the session when push registration fails', async () => {
    const router = makeRouter()
    auth.registerFcmToken.mockRejectedValueOnce(new Error('push unavailable'))
    await router.push('/')
    expect(auth.logout).not.toHaveBeenCalled()
    expect(router.currentRoute.value.path).toBe('/')
  })
})
