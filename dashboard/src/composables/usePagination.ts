import {computed, ref, watch} from 'vue'

export function usePagination<T>(items: { value: T[] }, pageSize = 10) {
  const page = ref(0)

  watch(
    () => items.value,
    () => { page.value = 0 },
  )

  const paged = computed(() => {
    const start = page.value * pageSize
    return items.value.slice(start, start + pageSize)
  })

  const total = computed(() => items.value.length)

  const canPrev = computed(() => page.value > 0)
  const canNext = computed(() => (page.value + 1) * pageSize < items.value.length)

  function prev() { if (canPrev.value) page.value-- }
  function next() { if (canNext.value) page.value++ }

  const range = computed(() => {
    if (total.value === 0) return '0'
    const start = page.value * pageSize + 1
    const end = Math.min((page.value + 1) * pageSize, total.value)
    return `${start}–${end} of ${total.value}`
  })

  return { page, paged, total, canPrev, canNext, prev, next, range }
}
