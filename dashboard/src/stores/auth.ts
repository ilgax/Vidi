import {startAuthentication, startRegistration} from '@simplewebauthn/browser'
import {defineStore} from 'pinia'
import {ref, computed} from 'vue'
import api from '../api'
import {requestFcmToken, revokeFcmToken} from '../firebase'
import {isPasskeyOriginCurrent} from '../passkeyOrigin'
import {storedTeacherImpersonationId} from '../impersonation'
import {useWsStore} from './ws'

interface User {
  id: string
  name: string | null
  surname: string | null
  role: string
  is_active: boolean
}

export interface PasskeyEntry {
  id: string
  name: string
  created_at: string
  last_used_at: string | null
  transports: string[]
  device_type: string | null
}

const ownAccount = { _skipImpersonate: true } as any

export const useAuthStore = defineStore('auth', () => {
  const user = ref<User | null>(null)
  const token = ref<string | null>(localStorage.getItem('token'))
  const hasPasskey = ref(false)

  const _savedImpersonate = localStorage.getItem('impersonate_user')
  let _parsedImpersonate: User | null = null
  try {
    _parsedImpersonate = _savedImpersonate ? JSON.parse(_savedImpersonate) : null
  } catch {
    _parsedImpersonate = null
  }
  if (_parsedImpersonate?.role !== 'teacher' || storedTeacherImpersonationId() === null) {
    _parsedImpersonate = null
    localStorage.removeItem('impersonate_id')
    localStorage.removeItem('impersonate_user')
  }
  const impersonateUser = ref<User | null>(_parsedImpersonate)
  const effectiveRole = computed(() => impersonateUser.value?.role ?? user.value?.role ?? '')

  function setToken(nextToken: string | null): void {
    token.value = nextToken
    if (nextToken) localStorage.setItem('token', nextToken)
    else localStorage.removeItem('token')
    if (typeof window !== 'undefined') window.dispatchEvent(new Event('vidi:media-asset-context'))
  }

  function startImpersonating(target: User): void {
    if (user.value?.role !== 'dev' || target.role !== 'teacher') return
    impersonateUser.value = target
    localStorage.setItem('impersonate_id', target.id)
    localStorage.setItem('impersonate_user', JSON.stringify(target))
    if (typeof window !== 'undefined') window.dispatchEvent(new Event('vidi:media-asset-context'))
    if (token.value) useWsStore().connect(token.value)
  }

  function stopImpersonating(): void {
    impersonateUser.value = null
    localStorage.removeItem('impersonate_id')
    localStorage.removeItem('impersonate_user')
    if (typeof window !== 'undefined') window.dispatchEvent(new Event('vidi:media-asset-context'))
    if (token.value) useWsStore().connect(token.value)
  }

  async function registerFcmToken(): Promise<void> {
    // Only register for teachers and devs — students don't receive push notifications.
    if (!user.value || user.value.role === 'student') return
    const fcmToken = await requestFcmToken()
    if (!fcmToken) return
    try {
      await api.put('/auth/fcm-token', { token: fcmToken })
      localStorage.setItem('fcm_token', fcmToken)
    } catch (e) {
      console.warn('[FCM] failed to register token with backend:', e)
    }
  }

  async function unregisterFcmToken(): Promise<void> {
    const fcmToken = localStorage.getItem('fcm_token')
    if (!fcmToken) {
      await revokeFcmToken()
      return
    }
    try {
      await api.delete('/auth/fcm-token', { data: { token: fcmToken } })
    } catch (e) {
      // Logout is local-session critical. An unavailable backend must not
      // leave the old JWT or account state in the browser.
      console.warn('[FCM] failed to unregister token during logout:', e)
    } finally {
      // Delete the local Firebase registration even when backend unregistration
      // failed. This stops background browser delivery for the old account.
      await revokeFcmToken()
      localStorage.removeItem('fcm_token')
    }
  }

  async function login(name: string, password: string): Promise<void> {
    // If a shared browser still has a registration from its previous account,
    // remove that exact token while the previous bearer is still available.
    await unregisterFcmToken()
    const form = new URLSearchParams({ username: name, password })
    const { data } = await api.post('/auth/login', form)
    setToken(data.access_token)
    await fetchMe()
    await fetchPasskeyStatus()
    await registerFcmToken()
  }

  async function loginWithPasskey(): Promise<void> {
    // Passkeys are domain-bound to the configured RP origin; never launch an
    // incompatible ceremony from another frontend hostname.
    if (!isPasskeyOriginCurrent()) {
      throw new Error('Passkeys are bound to the configured passkey origin')
    }
    await unregisterFcmToken()
    const beginResp = await api.post('/auth/passkey/auth/begin')
    const { options, session_key } = beginResp.data.data
    const credential = await startAuthentication(options)
    const completeResp = await api.post('/auth/passkey/auth/complete', { session_key, credential })
    setToken(completeResp.data.access_token)
    await fetchMe()
    await fetchPasskeyStatus()
    await registerFcmToken()
  }

  async function registerPasskey(name?: string): Promise<void> {
    if (!isPasskeyOriginCurrent()) {
      throw new Error('Passkeys are bound to the configured passkey origin')
    }
    const beginResp = await api.post('/auth/passkey/register/begin', undefined, ownAccount)
    const { options, session_key } = beginResp.data.data
    const credential = await startRegistration(options)
    await api.post('/auth/passkey/register/complete', { session_key, credential, name }, ownAccount)
    hasPasskey.value = true
  }

  async function updateAccount(payload: {
    current_password: string
    new_name?: string
    new_surname?: string
    new_password?: string
  }): Promise<void> {
    const { data } = await api.put('/auth/account', payload)
    user.value = data.data
  }

  async function deletePasskey(id: string, currentPassword: string): Promise<void> {
    await api.delete(`/auth/passkey/credentials/${encodeURIComponent(id)}`, {
      ...ownAccount, data: { current_password: currentPassword },
    })
  }

  async function renamePasskey(id: string, name: string): Promise<void> {
    await api.patch(`/auth/passkey/credentials/${encodeURIComponent(id)}`, { name }, ownAccount)
  }

  async function listPasskeys(): Promise<PasskeyEntry[]> {
    const { data } = await api.get('/auth/passkey/credentials', ownAccount)
    const entries: PasskeyEntry[] = data.data
    hasPasskey.value = entries.length > 0
    return entries
  }

  async function fetchPasskeyStatus(): Promise<void> {
    try {
      await listPasskeys()
    } catch {
      hasPasskey.value = false
    }
  }

  async function fetchMe(): Promise<void> {
    const { data } = await api.get('/auth/me', { _skipImpersonate: true, timeout: 10000 } as any)
    user.value = data.data
  }

  async function logout(): Promise<void> {
    await unregisterFcmToken()
    user.value = null
    setToken(null)
    hasPasskey.value = false
    impersonateUser.value = null
    localStorage.removeItem('impersonate_id')
    localStorage.removeItem('impersonate_user')
    // Tear down the shared WebSocket immediately so deactivated sessions
    // cannot keep receiving real-time student data.
    const wsStore = useWsStore()
    wsStore.disconnect()
  }

  return { user, token, hasPasskey, impersonateUser, effectiveRole, setToken, login, loginWithPasskey, registerPasskey, updateAccount, deletePasskey, renamePasskey, listPasskeys, fetchPasskeyStatus, fetchMe, logout, startImpersonating, stopImpersonating, registerFcmToken, unregisterFcmToken }
})
