import type { NavigationGuard } from 'vue-router'
import api from './api'
import { useAuthStore } from './stores/auth'

const PUBLIC_REFERENCE = /^dvc_[0-9a-f]{32}$/
const DEVICE_ID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i

// Teachers address devices by their public dvc_ reference while developers
// work with internal IDs. A developer following a teacher-facing link is moved
// to the internal-ID URL so the page, its checks and live updates agree on one ID.
export const devicePublicReferenceGuard: NavigationGuard = async (to) => {
  const id = String(to.params.id ?? '')
  if (!PUBLIC_REFERENCE.test(id) || !/^\/(operations\/)?devices\//.test(to.path)) return
  const auth = useAuthStore()
  if (auth.user?.role !== 'dev' || auth.impersonateUser) return
  try {
    const r = await api.get(`/teacher/devices/${id}`)
    const internal = r.data?.data?.id
    if (typeof internal !== 'string' || !DEVICE_ID.test(internal)) return
    return { path: to.path.replace(id, internal), query: to.query, hash: to.hash, replace: true }
  } catch {
    // The page reports an unknown or unreachable device itself.
    return
  }
}
