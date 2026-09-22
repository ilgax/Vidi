import axios from 'axios'
import {clearRecoveryHints} from './composables/operationRecoveryHints'
import {vidiApiBaseUrl} from './vidiOrigin'
import {storedTeacherImpersonationId} from './impersonation'

declare module 'axios' {
  interface AxiosRequestConfig { _skipImpersonate?: boolean }
}

export const TOKEN_REFRESHED_EVENT = 'vidi:token-refreshed'

const api = axios.create({ baseURL: vidiApiBaseUrl() })

// Attach JWT and optional impersonation header on every request
api.interceptors.request.use((config) => {
  const token = localStorage.getItem('token')
  if (token) config.headers.Authorization = `Bearer ${token}`
  if (!(config as any)._skipImpersonate) {
    const impersonateId = storedTeacherImpersonationId()
    if (impersonateId) config.headers['X-Impersonate'] = impersonateId
  }
  return config
})

// Sliding session: swap token when backend sends a fresh one
api.interceptors.response.use(
  (r) => {
    const newToken = r.headers['x-new-token']
    if (newToken) {
      localStorage.setItem('token', newToken)
      window.dispatchEvent(new CustomEvent<string>(TOKEN_REFRESHED_EVENT, { detail: newToken }))
    }
    return r
  },
  (err) => {
    if (err.response?.status === 401) {
      clearRecoveryHints()
      localStorage.removeItem('token')
      localStorage.removeItem('impersonate_id')
      localStorage.removeItem('impersonate_user')
      if (window.location.pathname !== '/login') {
        window.location.href = '/login'
      }
    }
    return Promise.reject(err)
  },
)

export default api
