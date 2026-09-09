<template>
  <section class="attention-panel">
    <div class="attention-heading"><div><p class="eyebrow">{{ $t('console.priority_queue') }}</p><h3>{{ $t('incidents.attention') }}</h3></div><span class="attention-icon"><UiIcon name="bell" /></span></div>
    <p v-if="loading" role="status" class="attention-empty">{{ $t('incidents.loading') }}</p>
    <p v-else-if="error" role="alert" class="attention-empty text-rose-600">{{ $t('incidents.error') }}</p>
    <div v-else-if="!items.length" class="attention-empty"><span class="empty-check"><UiIcon name="check" /></span><strong>{{ $t('console.all_caught_up') }}</strong><p>{{ $t('incidents.empty') }}</p></div>
    <div v-else class="attention-items">
      <RouterLink v-for="i in items" :key="i.id" :to="'/alerts?incident=' + i.id" class="attention-item">
        <span class="incident-indicator" :class="'severity-' + i.severity"></span>
        <div><strong>{{ i.app_compliance ? $t('compliance.incident_title', { app: i.app_compliance.display_name }) : $t('incidents.types.' + i.type + '.title') }}</strong><span>{{ i.student_name }}<template v-if="i.device_name"> · {{ i.device_name }}</template></span><small>{{ $t('incidents.' + i.severity) }}<template v-if="i.acknowledged"> · {{ $t('incidents.acknowledged') }}</template></small></div><UiIcon name="chevron" />
      </RouterLink>
    </div>
    <RouterLink :to="{ path: '/alerts', query: { student_id: studentId, device_id: deviceId } }" class="attention-footer">{{ $t('console.review_alerts') }}<UiIcon name="arrow" /></RouterLink>
  </section>
</template>
<script setup lang="ts">
import UiIcon from './UiIcon.vue'
import { onMounted, onUnmounted, ref } from 'vue'
import api from '../api'
import { useWsStore } from '../stores/ws'
import { isAttention, mergeIncident, type Incident } from '../incidents'
const props = defineProps<{ studentId?: string; deviceId?: string }>(),
  items = ref<Incident[]>([]),
  error = ref(false),
  loading = ref(true),
  ws = useWsStore()
async function load() {
  error.value = false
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
  } finally {
    loading.value = false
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
