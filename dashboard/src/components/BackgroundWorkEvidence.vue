<template>
  <section class="rounded-lg bg-slate-100 p-4 dark:bg-slate-800 space-y-3" :aria-label="c.title">
    <h3 class="font-semibold">{{ c.title }}</h3>
    <p v-if="unavailable" class="text-sm text-amber-700 dark:text-amber-300">{{ c.unavailable }}</p>
    <p v-else class="text-sm">{{ incident.state === 'resolved' ? c.recovered : queue === 'repair_expiry' ? c.expiry : c.push }}</p>
    <dl class="grid grid-cols-2 gap-2 text-sm">
      <dt>{{ c.count }}</dt><dd>{{ unavailable ? '—' : count }}</dd>
      <dt>{{ c.age }}</dt><dd>{{ unavailable ? '—' : age }}</dd>
      <dt>{{ c.observed }}</dt><dd class="break-words">{{ observed }}</dd>
    </dl>
    <p class="text-sm">{{ c.action }}</p>
    <p class="text-xs text-slate-500 dark:text-slate-400">{{ c.boundary }}</p>
  </section>
</template>

<script setup lang="ts">
import {computed} from 'vue'
import {useI18n} from 'vue-i18n'
import type {Incident} from '../incidents'
const props = defineProps<{incident: Incident}>()
const {locale} = useI18n()
const queue = computed(() => props.incident.details?.queue)
const unavailable = computed(() => props.incident.suppression_reason === 'evidence_unavailable' || props.incident.details?.clock_evidence_unavailable === true)
const count = computed(() => {
  const value = props.incident.details?.overdue_count
  return typeof value === 'number' && Number.isSafeInteger(value) && value >= 0 ? value : '—'
})
const age = computed(() => {
  const seconds = props.incident.details?.oldest_age_seconds
  return typeof seconds === 'number' && Number.isFinite(seconds) && seconds >= 0 ? `${Math.floor(seconds / 60)} ${locale.value === 'tr' ? 'dk' : 'min'}` : '—'
})
const observed = computed(() => {
  const value = props.incident.details?.observed_at
  const date = typeof value === 'string' ? new Date(value) : null
  return date && Number.isFinite(date.getTime()) ? date.toLocaleString(locale.value) : '—'
})
const c = computed(() => locale.value === 'tr' ? {
  title: 'Geciken arka plan işleri', count: 'Geciken iş sayısı', age: 'En uzun bekleme', observed: 'Son gözlem',
  push: 'Bildirim işleri, planlanan sonraki denemelerinden en az beş dakika sonra hâlâ işlenmemiş.',
  expiry: 'Onarım işleri, süre aşımı çalışanının sınırını geçmiş. Bu, sunucudaki işleme gecikmesini gösterir.',
  recovered: 'İş kuyruğu beş dakika boyunca normal durumda gözlemlendi.',
  unavailable: 'Güncel kuyruk kanıtı kullanılamıyor. Önceki sorun çözülmüş sayılmadı.',
  action: 'Operasyonlar panosunda Core servisinin günlüklerini inceleyin. Gerekirse mevcut sürümü uzlaştırma işlemini gözden geçirin.',
  boundary: 'Gelecekteki denemeler ve normal cihaz yanıtı bekleyişleri gecikme sayılmaz. Kuyruğun düzelmesi, bildirimin cihaza ulaştığını veya cihazın onarıldığını kanıtlamaz.',
} : {
  title: 'Delayed background work', count: 'Overdue jobs', age: 'Longest wait', observed: 'Observed',
  push: 'Notification jobs remain unprocessed at least five minutes after their scheduled next attempt.',
  expiry: 'Repair jobs remain past the expiry worker’s deadline. This shows a delay in server processing.',
  recovered: 'The work queue was observed healthy for five minutes.',
  unavailable: 'Current queue evidence is unavailable. The earlier problem has not been marked recovered.',
  action: 'Inspect the Core service logs in Operations. If needed, review reconciliation of the current release.',
  boundary: 'Future retries and normal device-response waits do not count as backlog. Queue recovery does not prove notification delivery to a device or successful device repair.',
})
</script>
