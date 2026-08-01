import {ref} from 'vue'
import {useI18n} from 'vue-i18n'
import {useToast} from './useToast'

export function useApi() {
  const loading = ref(false)
  const toast = useToast()
  const {t} = useI18n()

  async function call<T>(fn: () => Promise<T>, errorMsg?: string): Promise<T | null> {
    loading.value = true
    try {
      return await fn()
    } catch (e: any) {
      const msg = errorMsg || t('app.request_failed')
      toast.add(msg, 'error')
      return null
    } finally {
      loading.value = false
    }
  }

  return { loading, call }
}
