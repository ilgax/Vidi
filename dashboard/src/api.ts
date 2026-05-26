import axios from 'axios'

const api = axios.create({ baseURL: '/api' })

// Attach JWT and optional impersonation header on every request
api.interceptors.request.use((config) => {
  const token = localStorage.getItem('token')
  if (token) config.headers.Authorization = `Bearer ${token}`
  if (!(config as any)._skipImpersonate) {
    const impersonateId = localStorage.getItem('impersonate_id')
    if (impersonateId) config.headers['X-Impersonate'] = impersonateId
  }
  return config
})

// On 401 redirect to login
api.interceptors.response.use(
  (r) => r,
  (err) => {
    if (err.response?.status === 401) {
      localStorage.removeItem('token')
      localStorage.removeItem('impersonate_id')
      localStorage.removeItem('impersonate_user')
      window.location.href = '/login'
    }
    return Promise.reject(err)
  },
)

export default api
