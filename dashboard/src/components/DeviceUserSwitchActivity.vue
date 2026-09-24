<template>
  <UserSwitchPanel
    :summary="summary"
    :loading="loading"
    :error="error"
    :now="now"
    @retry="load"
  />
</template>
<script setup lang="ts">
import { ref, onMounted, onUnmounted } from 'vue'
import api from '../api'
import UserSwitchPanel from './UserSwitchPanel.vue'
import {
  normalizeUserSwitchHistory,
  isUserSwitchSummaryForDevice,
  type UserSwitchHistory,
} from '../userSwitches'
import { useWsStore } from '../stores/ws'
const ws = useWsStore()
const props = defineProps<{ deviceId: string; since: string; until: string }>()
const summary = ref<UserSwitchHistory | null>(null),
  loading = ref(true),
  error = ref(false),
  now = ref(Date.now())
let disposed = false,
  fetching = false
let clock: ReturnType<typeof setInterval> | undefined
async function load() {
  if (fetching || disposed) return
  fetching = true
  loading.value = true
  try {
    const r = await api.get(
      `/teacher/devices/${props.deviceId}/user-switches`,
      { params: { since: props.since, until: props.until, limit: 100 } },
    )
    if (!disposed) {
      summary.value = normalizeUserSwitchHistory(r.data.data)
      error.value = false
    }
  } catch {
    if (!disposed) error.value = true
  } finally {
    fetching = false
    if (!disposed) loading.value = false
  }
}
function onSwitch(data: unknown) {
  if (isUserSwitchSummaryForDevice(data, props.deviceId)) void load()
}
onMounted(() => {
  void load()
  ws.on('android_user_switch', onSwitch, {device: props.deviceId})
  clock = setInterval(() => {
    now.value = Date.now()
  }, 30000)
})
onUnmounted(() => {
  disposed = true
  clearInterval(clock)
  ws.off('android_user_switch', onSwitch)
})
</script>
