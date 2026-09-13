<template>
  <section class="surface space-y-4" :aria-label="c.title">
    <div class="flex flex-wrap justify-between gap-3 items-center">
      <h2 class="font-semibold">{{ c.title }}</h2>
      <button class="btn-secondary" :disabled="!canInspect" @click="emit('request', 'database_policies', {})">{{ c.inspect }}</button>
    </div>
    <p class="text-sm text-slate-500 dark:text-slate-400">{{ c.help }}</p>
    <p v-if="!data" role="status">{{ c.empty }}</p>
    <template v-else>
      <p class="text-xs text-slate-500 dark:text-slate-400">{{ c.observed }}: {{ date(data.observed_at) }}</p>
      <p v-if="!fresh" role="status" class="text-amber-700 dark:text-amber-300">{{ c.stale }}</p>
      <p v-if="data.recovering || !data.table_supported" role="alert" class="text-amber-700 dark:text-amber-300">{{ c.unsupported }}</p>
      <p class="text-sm">{{ c.chunks }}: {{ data.total_chunks }} · {{ c.compressed }}: {{ data.compressed_chunks }}</p>
      <article v-for="policy in data.policies" :key="policy.kind" class="border-t border-slate-200 dark:border-slate-800 pt-4 space-y-3">
        <div class="flex flex-wrap justify-between gap-2"><h3 class="font-medium">{{ c.names[policy.kind] }}</h3><span class="text-sm">{{ policy.ready ? c.configured : c.needsRepair }}</span></div>
        <p class="text-sm">{{ c.contract[policy.kind] }}</p>
        <dl class="grid grid-cols-2 gap-x-4 gap-y-2 text-sm">
          <dt>{{ c.current }}</dt><dd>{{ policy.current_days == null ? c.unknown : policy.current_days + ' ' + c.days }}</dd>
          <dt>{{ c.schedule }}</dt><dd>{{ policy.current_schedule_seconds == null ? c.unknown : policy.current_schedule_seconds / 3600 + ' ' + c.hours }} · {{ policy.scheduled == null ? c.missing : policy.scheduled ? c.enabled : c.paused }}</dd>
          <dt>{{ c.eligible }}</dt><dd>{{ policy.kind === 'retention' ? data.retention_eligible : data.compression_eligible }}</dd>
          <dt>{{ c.job }}</dt><dd>{{ c.states[policy.job_state] }}</dd>
          <dt>{{ c.lastRun }}</dt><dd>{{ c.outcomes[policy.last_run] }}</dd>
          <dt>{{ c.lastStarted }}</dt><dd class="break-words">{{ date(policy.last_started_at) }}</dd>
          <dt>{{ c.lastSuccess }}</dt><dd class="break-words">{{ date(policy.last_success_at) }}</dd>
          <dt>{{ c.next }}</dt><dd class="break-words">{{ date(policy.next_start_at) }}</dd>
          <dt>{{ c.failures }}</dt><dd>{{ policy.total_failures }} / {{ policy.total_runs }}</dd>
        </dl>
        <p v-if="!policy.job_supported || policy.job_state === 'Running'" class="text-sm text-amber-700 dark:text-amber-300">{{ policy.job_state === 'Running' ? c.running : c.protected }}</p>
        <button class="btn-secondary" :disabled="!fresh || !canRepair || !policy.can_repair" @click="request(policy)">{{ c.repair }}</button>
      </article>
      <p class="text-xs text-slate-500 dark:text-slate-400">{{ c.boundary }}</p>
    </template>
  </section>
</template>

<script setup lang="ts">
import {computed} from 'vue'
import {useI18n} from 'vue-i18n'
import type {Operation} from '../operations'
import type {DatabasePolicy, DatabasePolicySnapshot} from '../databasePolicies'
const props = defineProps<{operation?: Operation; now: number; revision: string; online: boolean; canInspect: boolean; canRepair: boolean}>()
const emit = defineEmits<{request: [action: string, args: Record<string, unknown>, subject?: string]}>()
const {locale} = useI18n()
const data = computed<DatabasePolicySnapshot | undefined>(() => props.operation?.status === 'succeeded' && props.operation.result.data?.available === true ? props.operation.result.data : undefined)
const fresh = computed(() => !!data.value && props.online && data.value.host_revision === props.revision && props.now >= data.value.inspected_at && props.now - data.value.inspected_at <= 60)
const en = {
  title: 'DNS log retention & compression', inspect: 'Inspect policies', help: 'Restore the shipped policy for DNS logs. Retention applies to whole time partitions; it is not an exact per-row deletion deadline.',
  empty: 'Inspect policies to load current evidence. Missing or failed inspections do not establish healthy maintenance.', observed: 'Observed', stale: 'This review expired or the host changed. Inspect again before repairing.', unsupported: 'The database is recovering or its table layout is unsupported. Repair is unavailable.',
  chunks: 'Time partitions', compressed: 'Compressed', configured: 'Policy configured', needsRepair: 'Policy needs attention',
  current: 'Current age threshold', schedule: 'Current schedule', days: 'days', hours: 'hours', eligible: 'Partitions eligible under shipped policy', enabled: 'Enabled', paused: 'Paused', missing: 'Missing',
  job: 'Job state', lastRun: 'Last job result', lastStarted: 'Last job started', lastSuccess: 'Last successful finish', next: 'Next scheduled start', failures: 'Failed / total runs', unknown: 'Unknown',
  running: 'A job is running. Wait for its result and inspect again.', protected: 'Custom or unsupported job ownership or validation requires a dedicated migration.', repair: 'Review policy repair',
  boundary: 'Repair schedules the next job for about one minute later and retains its failure history. A configured policy does not prove that a job succeeded or disk space was reclaimed.',
  names: {compression: 'Compression', retention: 'Retention'},
  contract: {compression: 'Compress partitions older than 7 days, checked every 12 hours. Group by device and order by query time.', retention: 'Delete whole partitions older than 30 days, checked every 24 hours. Deleted history cannot be restored through this action.'},
  states: {Running: 'Running', Scheduled: 'Scheduled', Paused: 'Paused', Unknown: 'Unknown'}, outcomes: {Success: 'Succeeded', Failed: 'Failed', Unknown: 'Unknown / not yet observed'},
}
const tr: typeof en = {
  title: 'DNS günlüğü saklama ve sıkıştırma', inspect: 'İlkeleri incele', help: 'DNS günlükleri için uygulamanın ilkesini geri yükleyin. Saklama bütün zaman bölümlerine uygulanır; her satır için kesin silinme zamanı değildir.',
  empty: 'Güncel kanıt için ilkeleri inceleyin. Eksik veya başarısız inceleme, bakımın sağlıklı olduğunu göstermez.', observed: 'Gözlem', stale: 'İncelemenin süresi doldu veya sunucu değişti. Onarımdan önce yeniden inceleyin.', unsupported: 'Veritabanı kurtarılıyor veya tablo düzeni desteklenmiyor. Onarım kullanılamıyor.',
  chunks: 'Zaman bölümleri', compressed: 'Sıkıştırılan', configured: 'İlke yapılandırıldı', needsRepair: 'İlke dikkat gerektiriyor',
  current: 'Geçerli yaş sınırı', schedule: 'Geçerli zamanlama', days: 'gün', hours: 'saat', eligible: 'Uygulamanın ilkesine uygun bölümler', enabled: 'Etkin', paused: 'Duraklatıldı', missing: 'Eksik',
  job: 'İş durumu', lastRun: 'Son iş sonucu', lastStarted: 'Son iş başlangıcı', lastSuccess: 'Son başarılı bitiş', next: 'Sonraki planlı başlangıç', failures: 'Başarısız / toplam işler', unknown: 'Bilinmiyor',
  running: 'Bir iş çalışıyor. Sonucunu bekleyip yeniden inceleyin.', protected: 'Özel veya desteklenmeyen iş sahipliği ya da doğrulama için ayrı bir geçiş gerekir.', repair: 'İlke onarımını incele',
  boundary: 'Onarım sonraki işi yaklaşık bir dakika sonrasına planlar ve hata geçmişini korur. Yapılandırılmış ilke, işin başarılı olduğunu veya disk alanının boşaldığını kanıtlamaz.',
  names: {compression: 'Sıkıştırma', retention: 'Saklama'},
  contract: {compression: '7 günden eski bölümler her 12 saatte kontrol edilerek sıkıştırılır. Cihaza göre gruplanır ve sorgu zamanına göre sıralanır.', retention: '30 günden eski bütün bölümler her 24 saatte kontrol edilerek silinir. Silinen geçmiş bu işlemle geri getirilemez.'},
  states: {Running: 'Çalışıyor', Scheduled: 'Planlandı', Paused: 'Duraklatıldı', Unknown: 'Bilinmiyor'}, outcomes: {Success: 'Başarılı', Failed: 'Başarısız', Unknown: 'Bilinmiyor / henüz gözlenmedi'},
}
const c = computed(() => locale.value === 'tr' ? tr : en)
function date(value: number | null) { return value == null ? c.value.unknown : new Date(value * 1000).toLocaleString(locale.value) }
function request(policy: DatabasePolicy) {
  if (!data.value || !fresh.value || !props.canRepair || !policy.can_repair) return
  const current = policy.current_days == null ? c.value.unknown : `${policy.current_days} ${c.value.days}`
  emit('request', 'repair_database_policy', {inspection_id: data.value.inspection_id, policy: policy.kind}, `${c.value.names[policy.kind]} · ${current} → ${policy.days} ${c.value.days} · ${c.value.eligible}: ${policy.kind === 'retention' ? data.value.retention_eligible : data.value.compression_eligible}`)
}
</script>
