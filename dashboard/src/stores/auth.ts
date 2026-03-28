import { startAuthentication, startRegistration } from '@simplewebauthn/browser'
import { defineStore } from 'pinia'
import { ref } from 'vue'
import api from '../api'

interface User {
  id: string
  email: string
  role: string
  is_active: boolean
}

export const useAuthStore = defineStore('auth', () => {
  const user = ref<User | null>(null)
  const token = ref<string | null>(localStorage.getItem('token'))
  const hasPasskey = ref(false)

  async function login(email: string, password: string): Promise<void> {
    const form = new URLSearchParams({ username: email, password })
    const { data } = await api.post('/auth/login', form)
    token.value = data.access_token
    localStorage.setItem('token', data.access_token)
    await fetchMe()
    await fetchPasskeyStatus()
  }

  async function loginWithPasskey(): Promise<void> {
    const beginResp = await api.post('/auth/passkey/auth/begin')
    const { options, session_key } = beginResp.data.data
    const credential = await startAuthentication(options)
    const completeResp = await api.post('/auth/passkey/auth/complete', { session_key, credential })
    token.value = completeResp.data.access_token
    localStorage.setItem('token', completeResp.data.access_token)
    await fetchMe()
    await fetchPasskeyStatus()
  }

  async function registerPasskey(): Promise<void> {
    const beginResp = await api.post('/auth/passkey/register/begin')
    const options = beginResp.data.data
    const credential = await startRegistration(options)
    await api.post('/auth/passkey/register/complete', credential)
    hasPasskey.value = true
  }

  async function updateAccount(payload: {
    current_password: string
    new_email?: string
    new_password?: string
  }): Promise<void> {
    const { data } = await api.put('/auth/account', payload)
    user.value = data.data
  }

  async function deletePasskey(): Promise<void> {
    await api.delete('/auth/passkey/credentials')
    hasPasskey.value = false
  }

  async function fetchPasskeyStatus(): Promise<void> {
    try {
      const { data } = await api.get('/auth/passkey/credentials')
      hasPasskey.value = data.data.count > 0
    } catch {
      hasPasskey.value = false
    }
  }

  async function fetchMe(): Promise<void> {
    const { data } = await api.get('/auth/me')
    user.value = data.data
  }

  function logout(): void {
    user.value = null
    token.value = null
    hasPasskey.value = false
    localStorage.removeItem('token')
  }

  return { user, token, hasPasskey, login, loginWithPasskey, registerPasskey, updateAccount, deletePasskey, fetchPasskeyStatus, fetchMe, logout }
})
