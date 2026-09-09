<template>
  <span
    v-if="count"
    class="ml-2 rounded-full bg-rose-100 text-rose-700 dark:bg-rose-900/40 dark:text-rose-300 px-2 py-0.5 text-xs"
    :aria-label="`${count}`"
    >{{ count }}</span
  >
</template>
<script setup lang="ts">
import { ref, onMounted, onUnmounted, watch } from 'vue'
import api from '../api'
import { useWsStore } from '../stores/ws'
import { useAuthStore } from '../stores/auth'
const props = defineProps<{ audience: 'teacher' | 'dev' }>(),
  ws = useWsStore(),
  auth = useAuthStore(),
  count = ref(0)
let timer: ReturnType<typeof setTimeout> | undefined
async function load() {
  try {
    count.value = (await api.get('/teacher/incidents/counts')).data.data[
      props.audience
    ]
  } catch {
    count.value = 0
  }
}
function changed() {
  clearTimeout(timer)
  timer = setTimeout(() => void load(), 200)
}
ws.on('incident_updated', changed)
watch(
  () => [
    ws.status,
    auth.effectiveRole,
    auth.impersonateUser?.id,
    auth.user?.id,
  ],
  () => {
    count.value = 0
    changed()
  },
)
onMounted(load)
onUnmounted(() => {
  clearTimeout(timer)
  ws.off('incident_updated', changed)
})
</script>
