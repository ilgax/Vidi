<template>
  <section class="surface space-y-4">
    <h2 class="font-semibold">{{ c.title }}</h2>
    <p role="status" :class="attention ? 'text-amber-700 dark:text-amber-300' : 'text-slate-500'">{{ c.states[releases?.state ?? 'unavailable'] }}</p>
    <p v-if="attention" class="text-sm">{{ c.recoveryHelp }}</p>
    <div class="grid gap-4 sm:grid-cols-2">
      <div v-for="entry in bundles" :key="entry.label" class="min-w-0 space-y-1">
        <h3 class="text-sm text-slate-500">{{ entry.label }}</h3>
        <p class="font-medium">{{ entry.bundle?.release ?? c.unknown }}</p>
        <details v-if="entry.bundle"><summary class="text-sm">{{ c.identity }}</summary><dl class="text-xs space-y-1 mt-2"><dt>{{ c.bundle }}</dt><dd class="break-all font-mono">{{ entry.bundle.identity }}</dd><dt>{{ c.commit }}</dt><dd class="break-all font-mono">{{ entry.bundle.commit ?? c.unknown }}</dd></dl></details>
      </div>
    </div>
    <p v-if="releases?.last_success" class="text-sm">{{ c.success }}: {{ releases.last_success.release }} · {{ date(releases.last_success.finished_at) }}</p>
    <p v-else class="text-sm text-slate-500">{{ c.noSuccess }}</p>
    <p v-if="releases?.latest" class="text-sm">{{ c.latest }}: {{ releases.latest.release }} · {{ attemptState(releases.latest) }} · {{ date(releases.latest.started_at) }}</p>
    <p v-if="target" class="text-sm font-medium">{{ c.target }}: {{ target }}</p>
    <p class="text-xs text-slate-500">{{ c.scope }}</p>
    <details v-if="releases?.history?.length">
      <summary>{{ c.history }} ({{ releases.history.length }})</summary>
      <article v-for="attempt in releases.history" :key="attempt.started_at" class="border-t border-slate-200 dark:border-slate-800 mt-3 pt-3 space-y-2">
        <div class="flex flex-wrap justify-between gap-2"><strong>{{ attempt.release }} · {{ attemptState(attempt) }}</strong><span class="text-sm">{{ date(attempt.started_at) }}</span></div>
        <p v-if="attempt.resumes_started_at" class="text-sm">{{ c.resumes }}: {{ date(attempt.resumes_started_at) }}</p>
        <p class="text-xs break-all font-mono">{{ attempt.bundle }}</p>
        <div v-if="attempt.backup" class="text-sm space-y-1"><p>{{ c.backup }} · {{ date(attempt.backup.completed_at) }}</p><p class="break-all font-mono text-xs">{{ attempt.backup.snapshot_key }}</p><p class="text-xs text-slate-500">{{ c.backupHelp }}</p></div>
        <p v-else class="text-sm text-slate-500">{{ c.noBackup }}</p>
      </article>
    </details>
  </section>
</template>

<script setup lang="ts">
import {computed} from 'vue'
import {useI18n} from 'vue-i18n'
import type {ReleaseAttempt, ReleaseObservation} from '../operations'

const props = defineProps<{releases?: ReleaseObservation}>()
const {locale} = useI18n()
const en = {
  title: 'Host release history', current: 'Current runtime bundle', previous: 'Previous saved bundle',
  identity: 'View identity', bundle: 'Bundle digest', commit: 'Source commit', unknown: 'Unknown',
  success: 'Last successful deployment', noSuccess: 'No successful deployment receipt available.', latest: 'Latest attempt',
  target: 'Recovery target', history: 'Recent attempts', resumes: 'Resumes interrupted attempt', backup: 'Pre-deployment backup uploaded and verified',
  noBackup: 'No new backup receipt recorded for this attempt.', backupHelp: 'Physical backup, encryption checksum and signature checks passed. Isolated restore evidence is shown under Backups.',
  recoveryHelp: 'Recovery uses the recorded local bundle and deployment checks. An interrupted attempt keeps its original uncertain outcome in history.',
  scope: 'This reports the selected host. A saved previous bundle is not proof that its schema is safe to restore. Deployment receipts do not replace live service checks.',
  states: {idle: 'No deployment in progress.', running: 'Deployment is running. Bundle details will refresh when its lock is released.', interrupted: 'Deployment interrupted; outcome unknown.', recovery_required: 'Deployment needs recovery.', inconsistent: 'Runtime bundle and active release disagree. Recovery is blocked until the host records are consistent.', unavailable: 'Release receipts unavailable.'} as Record<string, string>,
  outcomes: {activating: 'Activating', deploying: 'Deploying', interrupted: 'Interrupted; outcome unknown', succeeded: 'Succeeded', failed: 'Failed'} as Record<string, string>,
}
const tr: typeof en = {
  title: 'Sunucu sürüm geçmişi', current: 'Geçerli çalışma zamanı paketi', previous: 'Önceki kayıtlı paket',
  identity: 'Kimliği göster', bundle: 'Paket özeti', commit: 'Kaynak commit', unknown: 'Bilinmiyor',
  success: 'Son başarılı dağıtım', noSuccess: 'Başarılı dağıtım kaydı yok.', latest: 'Son deneme',
  target: 'Kurtarma hedefi', history: 'Son denemeler', resumes: 'Devam ettirilen yarım kalmış deneme', backup: 'Dağıtım öncesi yedek yüklendi ve doğrulandı',
  noBackup: 'Bu deneme için yeni bir yedek kaydı yok.', backupHelp: 'Fiziksel yedek, şifreli dosya özeti ve imza kontrolleri geçti. İzole geri yükleme sonucu Yedekler bölümündedir.',
  recoveryHelp: 'Kurtarma, kayıtlı yerel paketi ve dağıtım kontrollerini kullanır. Yarım kalmış denemenin belirsiz sonucu geçmişte korunur.',
  scope: 'Seçili sunucunun kayıtlarını gösterir. Önceki paketin kayıtlı olması, şemasının güvenle geri yüklenebileceğini kanıtlamaz. Dağıtım kayıtları canlı servis kontrollerinin yerini almaz.',
  states: {idle: 'Devam eden dağıtım yok.', running: 'Dağıtım çalışıyor. Kilit bırakıldığında paket ayrıntıları yenilenir.', interrupted: 'Dağıtım yarım kaldı; sonuç bilinmiyor.', recovery_required: 'Dağıtım kurtarma gerektiriyor.', inconsistent: 'Paket ile etkin sürüm uyuşmuyor. Sunucu kayıtları tutarlı olana kadar kurtarma engellenir.', unavailable: 'Sürüm kayıtları alınamıyor.'},
  outcomes: {activating: 'Etkinleştiriliyor', deploying: 'Dağıtılıyor', interrupted: 'Yarım kaldı; sonuç bilinmiyor', succeeded: 'Başarılı', failed: 'Başarısız'},
}
const c = computed(() => locale.value === 'tr' ? tr : en)
const attention = computed(() => ['interrupted', 'recovery_required', 'inconsistent'].includes(props.releases?.state ?? ''))
const target = computed(() => ['interrupted', 'recovery_required'].includes(props.releases?.state ?? '') ? props.releases?.latest?.release : props.releases?.current?.release)
const bundles = computed(() => [{label: c.value.current, bundle: props.releases?.current}, {label: c.value.previous, bundle: props.releases?.previous}])
function date(value?: number) { return value == null ? c.value.unknown : new Date(value * 1000).toLocaleString(locale.value) }
function attemptState(attempt: ReleaseAttempt) { return c.value.outcomes[attempt.status] ?? c.value.unknown }
</script>
