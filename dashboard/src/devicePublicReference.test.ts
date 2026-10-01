import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createMemoryHistory, createRouter } from 'vue-router'

const { auth, get } = vi.hoisted(() => ({
  auth: { user: { role: 'dev' } as { role: string } | null, impersonateUser: null as object | null },
  get: vi.fn(),
}))
vi.mock('./stores/auth', () => ({ useAuthStore: () => auth }))
vi.mock('./api', () => ({ default: { get } }))
import { devicePublicReferenceGuard } from './devicePublicReference'

const ref = 'dvc_' + 'a'.repeat(32)
const internal = '6f1c2d3e-4a5b-4c6d-8e7f-0123456789ab'

function makeRouter() {
  const router = createRouter({ history: createMemoryHistory(), routes: [
    { path: '/', component: {} },
    { path: '/devices/:id/:section(overview|apps|protection|settings)?', component: {} },
    { path: '/operations/devices/:id', component: {} },
  ] })
  router.beforeEach(devicePublicReferenceGuard)
  return router
}

describe('developer device links by public reference', () => {
  beforeEach(() => {
    auth.user = { role: 'dev' }
    auth.impersonateUser = null
    get.mockReset().mockResolvedValue({ data: { data: { id: internal } } })
  })

  it.each([
    [`/operations/devices/${ref}`, `/operations/devices/${internal}`],
    [`/devices/${ref}/apps?tab=1#top`, `/devices/${internal}/apps?tab=1#top`],
  ])('opens %s at the internal device ID', async (from, to) => {
    const router = makeRouter()
    await router.push(from)
    expect(router.currentRoute.value.fullPath).toBe(to)
    expect(get).toHaveBeenCalledWith(`/teacher/devices/${ref}`)
  })

  it('leaves internal IDs, teachers and impersonation untouched', async () => {
    const router = makeRouter()
    await router.push(`/operations/devices/${internal}`)
    expect(router.currentRoute.value.path).toBe(`/operations/devices/${internal}`)
    auth.user = { role: 'teacher' }
    await router.push(`/devices/${ref}`)
    expect(router.currentRoute.value.path).toBe(`/devices/${ref}`)
    auth.user = { role: 'dev' }
    auth.impersonateUser = { role: 'teacher' }
    await router.push(`/devices/${ref}/apps`)
    expect(router.currentRoute.value.path).toBe(`/devices/${ref}/apps`)
    expect(get).not.toHaveBeenCalled()
  })

  it('keeps the reference when it cannot be resolved', async () => {
    get.mockRejectedValueOnce({ response: { status: 400 } })
    const router = makeRouter()
    await router.push(`/operations/devices/${ref}`)
    expect(router.currentRoute.value.path).toBe(`/operations/devices/${ref}`)
  })
})
