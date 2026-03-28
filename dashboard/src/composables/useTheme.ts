import { ref, watchEffect } from 'vue'

// Module-level singleton so all components share one reactive state.
const prefersDark = window.matchMedia('(prefers-color-scheme: dark)').matches
const isDark = ref(
  localStorage.getItem('theme') === 'dark' ||
  (localStorage.getItem('theme') === null && prefersDark)
)

watchEffect(() => {
  document.documentElement.classList.toggle('dark', isDark.value)
  localStorage.setItem('theme', isDark.value ? 'dark' : 'light')
})

export function useTheme() {
  return {
    isDark,
    toggle: () => { isDark.value = !isDark.value },
  }
}
