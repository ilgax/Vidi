<template>
  <section class="rounded-lg bg-slate-100 p-4 dark:bg-slate-800 space-y-3" :aria-label="c.title">
    <h3 class="font-semibold">{{ c.title }}</h3>
    <p class="text-sm">{{ ended ? c.ended : unavailable ? c.unavailable : incident.state === 'resolved' ? c.recovered : guidance }}</p>
    <dl class="grid grid-cols-2 gap-2 text-sm">
      <template v-if="details.host_id"><dt>{{ c.host }}</dt><dd class="break-all">{{ role }} · {{ details.host_id }}</dd></template>
      <template v-if="details.signal"><dt>{{ c.signal }}</dt><dd class="break-words">{{ signal }}</dd></template>
      <template v-if="typeof details.percent === 'number'"><dt>{{ c.usage }}</dt><dd>{{ unavailable ? '—' : details.percent.toFixed(1) + '%' }}</dd></template>
      <dt>{{ c.observed }}</dt><dd class="break-words">{{ observed }}</dd>
    </dl>
    <p class="text-sm">{{ action }}</p>
    <RouterLink to="/operations" class="btn-secondary inline-flex">{{ c.open }}</RouterLink>
    <p class="text-xs text-slate-500 dark:text-slate-400">{{ c.boundary }}</p>
  </section>
</template>

<script setup lang="ts">
import {computed} from 'vue'
import {RouterLink} from 'vue-router'
import {useI18n} from 'vue-i18n'
import type {Incident} from '../incidents'
const props = defineProps<{incident: Incident}>()
const {locale} = useI18n()
const details = computed(() => props.incident.details ?? {})
const ended = computed(() => details.value.monitoring_ended === true)
const unavailable = computed(() => props.incident.suppression_reason === 'evidence_unavailable' || details.value.status === 'unavailable')
const role = computed(() => details.value.host_role === 'verifier' ? c.value.verifier : c.value.production)
const observed = computed(() => {
  const value = details.value.observed_at ?? details.value.evidence_observed_at
  const date = typeof value === 'string' ? new Date(value) : null
  return date && Number.isFinite(date.getTime()) ? date.toLocaleString(locale.value) : '—'
})
const signal = computed(() => c.value.signals[String(details.value.signal)] ?? details.value.signal)
const guidance = computed(() => c.value.guidance[props.incident.type] ?? c.value.unavailable)
const action = computed(() => c.value.actions[props.incident.type] ?? c.value.actions.operations_health_unavailable)
const c = computed(() => locale.value === 'tr' ? {
  title: 'Sunucu sağlığı kanıtı', host: 'Sunucu', signal: 'Sinyal', usage: 'Kullanım', observed: 'Gözlem zamanı', production: 'Üretim', verifier: 'Doğrulayıcı', open: 'Operasyonları aç',
  ended: 'Bu sunucunun operasyon kaydı devre dışı bırakıldığı için izleme sona erdi. Bu, sağlıklı olduğu anlamına gelmez.',
  unavailable: 'Güncel kanıt kullanılamıyor. Önceki sorun çözülmüş sayılmadı.', recovered: 'Beş dakika boyunca yeni sağlıklı gözlemler alındı.',
  boundary: 'Eski ölçümler yeni bir çalışan sinyaliyle güncellenmez. Bu uyarı tek başına öğrenci etkisini veya tam bir sunucu kesintisini kanıtlamaz.',
  signals: {disk: 'Disk alanı', inodes: 'Dosya düğümleri', memory: 'Bellek', swap: 'Takas alanı', cpu: 'İşlemci', heartbeat: 'Çalışan bağlantısı', observations: 'Kaynak ölçümleri'} as Record<string, string>,
  guidance: {host_capacity_pressure: 'Kaynak kullanımı uyarı sınırına ulaştı.', host_service_failed: 'Servis durumu veya sağlık kontrolü hata bildirdi.', host_timer_failed: 'Yedekleme zamanlayıcısı, tanımı veya son işi dikkat gerektiriyor.', host_worker_stale: 'Beklenen çalışan bağlantısı veya kaynak ölçümü gecikti.'} as Record<string, string>,
  actions: {host_capacity_pressure: 'Operasyonlarda bu sunucunun Kaynaklar görünümünü ve servis günlüklerini inceleyin.', host_service_failed: 'Servisler ve günlükler görünümünde ilgili servisi inceleyin. Gerekirse mevcut sürümü uzlaştırmayı gözden geçirin.', host_timer_failed: 'Yedekler görünümünde zamanlayıcı tanımını ve son iş sonucunu inceleyin. Onarım için yeni bir inceleme gerekir.', host_worker_stale: 'Operasyonlarda sunucunun bağlantı ve son gözlem zamanlarını kontrol edin. Uzun bir işlem sürerken ölçümler eski kalabilir.', operations_health_unavailable: 'Bağımsız Operasyon adresini açıp üretim çalışanının bağlantısını kontrol edin. Ana uygulama kapalıysa bağımsız bildirim kanalı gereklidir.'} as Record<string, string>,
} : {
  title: 'Host health evidence', host: 'Host', signal: 'Signal', usage: 'Usage', observed: 'Observed', production: 'Production', verifier: 'Verifier', open: 'Open Operations',
  ended: 'Monitoring ended because this host registration was retired. This does not establish healthy recovery.',
  unavailable: 'Current evidence is unavailable. The earlier problem has not been marked recovered.', recovered: 'Fresh healthy observations continued for five minutes.',
  boundary: 'A worker heartbeat does not refresh older measurements. This warning alone does not prove student impact or a complete host outage.',
  signals: {disk: 'Disk space', inodes: 'File inodes', memory: 'Memory', swap: 'Swap space', cpu: 'CPU', heartbeat: 'Worker connection', observations: 'Resource measurements'} as Record<string, string>,
  guidance: {host_capacity_pressure: 'Resource usage reached its warning threshold.', host_service_failed: 'The service state or health check reported a failure.', host_timer_failed: 'The backup schedule, its definition or its last job needs attention.', host_worker_stale: 'An expected worker connection or resource observation is overdue.'} as Record<string, string>,
  actions: {host_capacity_pressure: 'Inspect this host in Operations Resources and review its service logs.', host_service_failed: 'Inspect the affected service in Services & logs. If needed, review reconciliation of the current release.', host_timer_failed: 'Inspect the timer definition and last job result in Backups. Repair requires a fresh review.', host_worker_stale: 'Check the host connection and last observation times in Operations. Measurements can become stale during a long-running operation.', operations_health_unavailable: 'Open the independent Operations address and check the production worker connection. The separate notification channel is needed when the main application is down.'} as Record<string, string>,
})
</script>
