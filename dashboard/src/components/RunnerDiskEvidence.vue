<template>
  <section class="rounded-lg bg-slate-100 p-4 dark:bg-slate-800 space-y-3">
    <h3 class="font-semibold">{{ incident.details?.runner_name }}</h3>
    <p class="text-sm">{{ $t(`incidents.runner_disk.${explanation}`) }}</p>
    <dl class="grid grid-cols-2 gap-2 text-sm">
      <dt>{{ $t('incidents.runner_disk.host') }}</dt>
      <dd>{{ incident.details?.hostname || $t('incidents.runner_disk.unavailable') }}</dd>
      <dt>{{ $t('incidents.runner_disk.mode') }}</dt>
      <dd>{{ hostMode }}</dd>
      <dt>{{ $t('incidents.runner_disk.usage') }}</dt>
      <dd>{{ incident.details?.used_percent }}%</dd>
      <dt>{{ $t('incidents.runner_disk.free') }}</dt>
      <dd>{{ bytes(incident.details?.free_bytes) }}</dd>
      <dt>{{ $t('incidents.runner_disk.workspace') }}</dt>
      <dd>{{ bytes(incident.details?.runner_work_bytes) }}</dd>
      <template v-for="item in metrics" :key="item.key">
        <dt>{{ $t(`incidents.runner_disk.${item.key}`) }}</dt>
        <dd>{{ bytes(item.value) }}</dd>
      </template>
      <dt>{{ $t('incidents.runner_disk.cleanup_level') }}</dt>
      <dd>{{ incident.details?.cleanup_level || $t('incidents.runner_disk.unavailable') }}</dd>
      <dt>{{ $t('incidents.runner_disk.cleanup') }}</dt>
      <dd>{{ $t(`incidents.runner_disk.${cleanupStatus}`) }}</dd>
      <dt>{{ $t('incidents.runner_disk.reclaimed') }}</dt>
      <dd>{{ bytes(incident.details?.cleanup_reclaimed_bytes) }}</dd>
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
  if (props.incident.severity === 'critical') return 'critical'
  return props.incident.severity === 'warning' ? 'warning' : 'watch'
})
const hostMode = computed(() => props.incident.details?.host_mode === 'dedicated'
  ? t('incidents.runner_disk.dedicated') : props.incident.details?.host_mode === 'shared'
    ? t('incidents.runner_disk.shared') : t('incidents.runner_disk.unavailable'))
const metrics = computed(() => [
  { key: 'toolcache', value: props.incident.details?.runner_toolcache_bytes },
  { key: 'update', value: props.incident.details?.runner_update_bytes },
  { key: 'docker', value: props.incident.details?.docker_total_bytes },
  { key: 'reclaimable', value: props.incident.details?.docker_reclaimable_bytes },
  { key: 'journal', value: props.incident.details?.journal_bytes },
])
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
