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

  async function login(email: string, password: string): Promise<void> {
    const form = new URLSearchParams({ username: email, password })
    const { data } = await api.post('/auth/login', form)
    token.value = data.access_token
    localStorage.setItem('token', data.access_token)
    await fetchMe()
  }

  async function fetchMe(): Promise<void> {
    const { data } = await api.get('/auth/me')
    user.value = data.data
  }

  function logout(): void {
    user.value = null
    token.value = null
    localStorage.removeItem('token')
  }

  return { user, token, login, fetchMe, logout }
})
