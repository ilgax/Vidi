import {startAuthentication} from '@simplewebauthn/browser'
import api from './api'

export interface DevSettings {
  dev_mode: boolean
  bypass_blocking: boolean
  stealth_mode: boolean
  hidden_packages: string[]
}
export interface DevState {
  device_id: string
  revision: number
  desired: DevSettings
  applied_revision: number
  actual: DevSettings | null
  reported_at: string | null
  apply_error: string
  status: 'pending' | 'synced' | 'error'
}
export interface Factor { id: string; legacy: boolean }
export interface DevPolicy { factors: string[]; available_factors: Factor[] }

// Each mounted controls panel owns its short elevation. Never persist a
// capability, and discard it when the login changes or the panel closes.
export function devElevation() {
  let token = ''
  let login = ''
  let expires = 0
  let generation = 0
  return {
    clear() { generation++; token = ''; login = ''; expires = 0 },
    async get() {
      const current = localStorage.getItem('token') || ''
      const attempt = generation
      const checkCurrent = () => {
        if (attempt !== generation || current !== (localStorage.getItem('token') || '')) throw new Error('Developer authorization cancelled')
      }
      if (token && login === current && Date.now() < expires - 5000) return token
      const begin = await api.post('/auth/passkey/elevation/begin')
      const credential = await startAuthentication(begin.data.data.options)
      checkCurrent()
      const complete = await api.post('/auth/passkey/elevation/complete', {
        session_key: begin.data.data.session_key, credential,
      })
      checkCurrent()
      token = complete.data.data.elevation
      login = localStorage.getItem('token') || ''
      expires = Date.parse(complete.data.data.expires_at)
      return token
    },
  }
}

export function devStateStatus(state: DevState): 'pending' | 'synced' | 'error' {
  if (state.apply_error) return 'error'
  const actual = state.actual
  if (!actual || state.applied_revision !== state.revision || !state.reported_at) return 'pending'
  return actual.dev_mode === state.desired.dev_mode &&
    actual.bypass_blocking === state.desired.bypass_blocking &&
    actual.stealth_mode === state.desired.stealth_mode &&
    [...actual.hidden_packages].sort().join('\n') === [...state.desired.hidden_packages].sort().join('\n')
    ? 'synced' : 'pending'
}
