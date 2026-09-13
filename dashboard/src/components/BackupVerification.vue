<template>
  <section class="surface space-y-3">
    <h2 class="font-semibold">{{ c.title }}</h2>
    <p class="text-sm text-slate-500">{{ c.help }}</p>
    <p v-if="!verification?.available" role="status">{{ c.unavailable }}</p>
    <template v-else>
      <p :class="overdue || verification.latest?.status === 'failed' ? 'text-amber-700 dark:text-amber-300' : ''">{{ c.latest }}: {{ latestState }}</p>
      <p v-if="verification.latest" class="text-sm">{{ c.started }}: {{ date(verification.latest.started_at) }} · {{ c.stage }}: {{ stage(verification.latest.stage) }}</p>
      <p v-if="verification.latest?.completed_at" class="text-sm">{{ c.duration }}: {{ Math.max(0, verification.latest.completed_at - verification.latest.started_at) }} s</p>
    </template>
    <template v-if="verification?.last_success?.report">
      <p class="font-medium">{{ c.success }}: {{ date(verification.last_success.completed_at) }}</p>
      <p v-if="overdue" role="status" class="text-amber-700 dark:text-amber-300">{{ c.overdue }}</p>
      <p class="font-mono text-xs break-all">{{ verification.last_success.report.snapshot_key }}</p>
      <dl class="grid gap-2 sm:grid-cols-2 text-sm"><div><dt class="text-slate-500">{{ c.release }}</dt><dd>{{ verification.last_success.report.release ?? c.unavailable }}</dd></div><div><dt class="text-slate-500">{{ c.schemas }}</dt><dd>{{ verification.last_success.report.schema.alembic ?? '?' }} / {{ verification.last_success.report.schema.nanomdm ?? '?' }}</dd></div></dl>
      <p class="text-sm">{{ c.checks }}</p>
    </template>
    <p v-else>{{ c.noSuccess }}</p>
  </section>
</template>
<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { OperationsHost } from '../operations'
const props = defineProps<{ verification: OperationsHost['observation']['backup_verification']; now: number }>()
const { locale } = useI18n()
const c = computed(() => locale.value === 'tr' ? {
  title: 'İzole geri yükleme testi', help: 'Ayrı doğrulama sunucusu şifreli yedeği geçici bir veritabanına yükler. Üretim verileri değiştirilmez.', unavailable: 'Doğrulama kaydı alınamıyor', latest: 'Son deneme', started: 'Başladı', stage: 'Aşama', duration: 'Süre', success: 'Son başarılı geri yükleme', overdue: 'Başarılı doğrulama güncel değil. Haftalık test zamanlamasını kontrol edin.', release: 'Yedekteki sürüm', schemas: 'Uygulama / NanoMDM şeması', checks: 'İmzalı yedek materyali açıldı; veritabanları, şema sürümleri, temel tablolar ve yabancı anahtar durumu kontrol edildi.', noSuccess: 'Başarılı izole geri yükleme kanıtı henüz yok.', running: 'Çalışıyor', failed: 'Başarısız', succeeded: 'Başarılı', interrupted: 'Süre aşıldı; sonuç belirsiz',
  stages: { initializing: 'Hazırlık', pull: 'İmajları indir', materialize: 'Yedeği doğrula ve aç', start_database: 'Geçici veritabanını başlat', validate_database: 'Veritabanını doğrula', cleanup: 'Geçici verileri temizle', complete: 'Tamamlandı' } as Record<string, string>,
} : {
  title: 'Isolated restore test', help: 'The separate verifier restores an encrypted backup into a disposable database. Production data is unchanged.', unavailable: 'Verification receipt unavailable', latest: 'Latest attempt', started: 'Started', stage: 'Stage', duration: 'Duration', success: 'Last successful restore', overdue: 'Successful verification is overdue. Check the weekly test schedule.', release: 'Backed-up release', schemas: 'Application / NanoMDM schema', checks: 'Signed backup material was restored; databases, schema versions, critical tables and foreign-key state were checked.', noSuccess: 'No successful isolated restore evidence yet.', running: 'Running', failed: 'Failed', succeeded: 'Succeeded', interrupted: 'Time limit exceeded; outcome unknown',
  stages: { initializing: 'Prepare', pull: 'Download images', materialize: 'Verify and extract backup', start_database: 'Start disposable database', validate_database: 'Validate database', cleanup: 'Remove disposable data', complete: 'Complete' } as Record<string, string>,
})
const overdue = computed(() => { const time = props.verification?.last_success?.completed_at; return !time || time > props.now || props.now - time > 8 * 86400 })
const latestState = computed(() => { const latest = props.verification?.latest; return !latest ? c.value.unavailable : latest.status === 'running' && props.now - latest.started_at > 4 * 3600 ? c.value.interrupted : c.value[latest.status] })
function date(value: number | null) { return value ? new Date(value * 1000).toLocaleString(locale.value) : c.value.unavailable }
function stage(value: string) { return c.value.stages[value] ?? c.value.unavailable }
</script>
