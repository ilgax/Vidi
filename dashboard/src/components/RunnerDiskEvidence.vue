<template>
  <section class="rounded-lg bg-slate-100 p-4 dark:bg-slate-800 space-y-3">
    <h3 class="font-semibold">{{ incident.details?.runner_name }}</h3>
    <p class="text-sm">{{ $t(`incidents.runner_disk.${explanation}`) }}</p>
    <dl class="grid grid-cols-2 gap-2 text-sm">
      <dt>{{ $t('incidents.runner_disk.usage') }}</dt>
      <dd>{{ incident.details?.used_percent }}%</dd>
      <dt>{{ $t('incidents.runner_disk.free') }}</dt>
      <dd>{{ bytes(incident.details?.free_bytes) }}</dd>
      <dt>{{ $t('incidents.runner_disk.workspace') }}</dt>
      <dd>{{ bytes(incident.details?.runner_work_bytes) }}</dd>
      <dt>{{ $t('incidents.runner_disk.cleanup') }}</dt>
      <dd>{{ $t(`incidents.runner_disk.${cleanupStatus}`) }}</dd>
    </dl>
    <p class="text-xs">{{ $t('incidents.runner_disk.workspace_hint') }}</p>
  </section>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Incident } from '../incidents'

const props = defineProps<{ incident: Incident }>()
const { t, locale } = useI18n()
const explanation = computed(() => {
  if (props.incident.state === 'resolved') return 'resolved'
  if (Number(props.incident.details?.used_percent) < 80) return 'watch'
  return props.incident.severity === 'critical' ? 'critical' : 'warning'
})
const cleanupStatus = computed(() => {
  const status = props.incident.details?.cleanup_status
  return typeof status === 'string' && ['not_needed', 'succeeded', 'failed', 'job_active', 'guard_unavailable'].includes(status)
    ? status : 'unavailable'
})
function bytes(value: unknown) {
  if (typeof value !== 'number' || value < 0) return t('incidents.runner_disk.unavailable')
  return `${new Intl.NumberFormat(locale.value, { maximumFractionDigits: 2 }).format(value / 1024 ** 3)} GiB`
}
</script>
