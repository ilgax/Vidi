import {ref} from 'vue'
import {useToast} from './useToast'

export function useApi() {
  const loading = ref(false)
  const toast = useToast()

  async function call<T>(fn: () => Promise<T>, errorMsg?: string): Promise<T | null> {
    loading.value = true
    try {
      return await fn()
    } catch (e: any) {
      const msg = errorMsg || e?.response?.data?.detail || e?.message || 'Request failed'
      toast.add({ message: msg, type: 'error' })
      return null
    } finally {
      loading.value = false
    }
  }

  return { loading, call }
}
