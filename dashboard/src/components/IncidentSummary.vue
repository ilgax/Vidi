<template>
  <section class="card p-4 space-y-3">
    <h3 class="font-semibold">{{ $t('incidents.attention') }}</h3>
    <p v-if="error" class="text-sm text-rose-600">
      {{ $t('incidents.error') }}
    </p>
    <p v-else-if="!items.length" class="text-sm text-slate-500">
      {{ $t('incidents.empty') }}
    </p>
    <RouterLink
      v-for="i in items"
      :key="i.id"
      :to="`/alerts?incident=${i.id}`"
      class="block text-sm text-blue-600"
      >{{ i.app_compliance ? $t('compliance.incident_title', { app: i.app_compliance.display_name }) : $t(`incidents.types.${i.type}.title`) }} · {{ i.student_name }} ·
      {{ $t(`incidents.${i.severity}`)
      }}<span v-if="i.acknowledged">
        · {{ $t('incidents.acknowledged') }}</span
      ></RouterLink
    ><RouterLink
      :to="{
        path: '/alerts',
        query: { student_id: studentId, device_id: deviceId },
      }"
      class="text-sm text-blue-600"
      >{{ $t('home.alerts.view_all') }}</RouterLink
    >
  </section>
</template>
<script setup lang="ts">
import { onMounted, onUnmounted, ref } from 'vue'
import api from '../api'
import { useWsStore } from '../stores/ws'
import { isAttention, mergeIncident, type Incident } from '../incidents'
const props = defineProps<{ studentId?: string; deviceId?: string }>(),
  items = ref<Incident[]>([]),
  error = ref(false),
  ws = useWsStore()
async function load() {
  try {
    items.value = (
      await api.get('/teacher/incidents', {
        params: {
          view: 'attention',
          student_id: props.studentId,
          device_id: props.deviceId,
          limit: 5,
        },
      })
    ).data.data.items
  } catch {
    error.value = true
  }
}
async function update(data: unknown) {
  const id = (data as { id?: string })?.id
  if (!id) return
  try {
    const i: Incident = (await api.get(`/teacher/incidents/${id}`)).data.data
      .incident
    if (
      (props.studentId && i.student_id !== props.studentId) ||
      (props.deviceId && i.device_id !== props.deviceId)
    )
      return
    if (!isAttention(i)) {
      items.value = items.value.filter((v) => v.id !== id)
      return
    }
    items.value = items.value.some((v) => v.id === id)
      ? mergeIncident(items.value, i)
      : [i, ...items.value].slice(0, 5)
  } catch {
    /* Other-audience events are not accessible. */
  }
}
ws.on('incident_updated', update)
onMounted(load)
onUnmounted(() => ws.off('incident_updated', update))
</script>
