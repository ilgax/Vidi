import {onMounted, onUnmounted, ref} from 'vue'

export function useReducedMotion() {
  const reducedMotion = ref(false)
  let query: MediaQueryList | null = null

  const update = () => {
    reducedMotion.value = Boolean(query?.matches)
  }

  onMounted(() => {
    if (typeof window === 'undefined' || !window.matchMedia) return
    query = window.matchMedia('(prefers-reduced-motion: reduce)')
    update()
    query.addEventListener?.('change', update)
  })

  onUnmounted(() => {
    query?.removeEventListener?.('change', update)
  })

  return reducedMotion
}
