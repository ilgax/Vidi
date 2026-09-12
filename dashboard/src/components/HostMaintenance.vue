<template>
  <section class="surface space-y-4">
    <h2 class="font-semibold">{{ c.title }}</h2>
    <p class="text-sm text-slate-500">{{ c.help }}</p>
    <p v-if="!data" role="status">{{ c.unavailable }}</p>
    <template v-else>
      <p v-if="!fresh" role="status" class="text-amber-700 dark:text-amber-300">{{ c.stale }}</p>
      <div class="grid gap-4 sm:grid-cols-2">
        <div><p class="text-xs text-slate-500">{{ c.os }}</p><p class="font-medium">{{ data.supported ? data.os : c.unsupported }}</p></div>
        <div><p class="text-xs text-slate-500">{{ c.rebootRequired }}</p><p class="font-medium">{{ data.reboot_required == null ? c.unknown : data.reboot_required ? c.required : c.notRequired }}</p></div>
      </div>
      <p v-if="data.supported" class="text-sm" role="status">{{ c.coordination }}: {{ c.coordinationStates[fresh ? data.update_coordination ?? 'unavailable' : 'unavailable'] }}</p>
      <p v-if="data.receipt_unavailable" role="alert" class="text-amber-700 dark:text-amber-300">{{ c.receiptUnavailable }}</p>
      <div v-if="data.current" class="border-t border-slate-200 dark:border-slate-800 pt-4 space-y-3" aria-live="polite">
        <div class="flex flex-wrap justify-between gap-2"><h3 class="font-medium">{{ data.current.window_skipped ? c.windowSkipped : c.stages[data.current.stage] }}</h3><span class="text-sm text-slate-500">{{ date(data.current.updated) }}</span></div>
        <p v-if="data.current.stage === 'recovery_required'" class="text-amber-700 dark:text-amber-300">{{ c.recoverHelp }}</p>
        <p class="text-sm">{{ c.release }}: {{ data.current.release }}</p>
        <p v-if="data.current.kind === 'security_updates' && data.current.package_count" class="text-sm">{{ c.packageCount }}: {{ data.current.package_count }} · {{ data.current.package_stage === 'installed' ? c.packagesInstalled : c.packagesRetained }}</p>
        <p v-if="data.current.backup_snapshot" class="text-sm">{{ c.backup }}<span class="mt-1 block font-mono text-xs break-all">{{ data.current.backup_snapshot }}</span></p>
        <template v-if="data.current.stage === 'ready'">
          <p v-if="data.current.kind === 'security_updates'" class="text-sm" :class="data.current.package_cleanup === 'unavailable' ? 'text-amber-700 dark:text-amber-300' : ''">{{ !fresh || !data.current.package_cleanup ? c.cleanupUnknown : data.current.package_cleanup === 'complete' ? c.cleanupComplete : c.cleanupUnavailable }}</p>
          <template v-if="!data.current.window_skipped">
            <p v-if="data.current.kind === 'database_restart'" class="text-sm">{{ data.current.database_restart_confirmed ? c.databaseObserved : c.databaseUnconfirmed }}</p>
            <p v-else class="text-sm">{{ data.current.reboot_confirmed ? c.rebootObserved : c.rebootUnconfirmed }}</p>
            <p class="text-sm">{{ c.localReady }}: {{ date(data.current.local_completed_at) }}</p>
            <p class="font-medium" :class="publicState === 'unverified' ? 'text-amber-700 dark:text-amber-300' : ''">{{ c.publicChecks }}: {{ c.checks[publicState] }}</p>
            <p v-if="matchingOperation?.result.public_checks" class="text-xs text-slate-500">{{ c.checked }}: {{ date(matchingOperation.result.public_checks.observed_at) }}</p>
          </template>
        </template>
      </div>
      <div v-if="data.supported && !data.receipt_unavailable" class="flex flex-wrap items-start gap-2">
        <button class="btn-secondary" :disabled="!canReboot || !fresh || data.current?.package_cleanup === 'unavailable' || (!!data.current && data.current.stage !== 'ready')" @click="requestReboot">{{ c.reboot }}</button>
        <button v-if="data.current" class="btn-secondary" :disabled="!canRecover || !fresh" @click="requestRecovery">{{ c.recover }}</button>
        <button v-if="canRestart != null" class="btn-secondary" :disabled="!canRestart || !fresh || data.current?.package_cleanup === 'unavailable' || (!!data.current && data.current.stage !== 'ready')" @click="requestRestart">{{ c.databaseRestart }}</button>
      </div>
      <p class="text-xs text-slate-500">{{ c.requirements }}</p>
    </template>
  </section>
</template>

<script setup lang="ts">
import {computed} from 'vue'
import {useI18n} from 'vue-i18n'
import type {MaintenanceObservation, Operation} from '../operations'
const props = defineProps<{data?: MaintenanceObservation; fresh: boolean; canReboot: boolean; canRecover: boolean; canRestart?: boolean; operation?: Operation}>()
const emit = defineEmits<{request: [action: string, arguments_: Record<string, unknown>, subject: string]}>()
const {locale} = useI18n()
const en = {
  databaseRestart: 'Review database restart', databaseObserved: 'A new PostgreSQL process was confirmed.', databaseUnconfirmed: 'Services recovered; a database restart was not confirmed.',
  windowSkipped: 'Start window closed; services were left running',
  cleanupComplete: 'Recovery storage checked. Unfinished maintenance, seven days of recovery files and the two latest successful updates are retained.',
  cleanupUnavailable: 'Recovery storage cleanup needs attention. Review maintenance recovery to retry cleanup; this does not reinstall packages or request another reboot.',
  cleanupUnknown: 'Recovery storage cleanup is unverified.',
  coordination: 'Ubuntu automatic updates', coordinationStates: {ready: 'Coordinated with maintenance', busy: 'An update is running. Wait before starting maintenance.', unavailable: 'Coordination is unverified. Check the Operations installation before maintenance.'},
  title: 'Host maintenance', help: 'A planned reboot creates a verified backup, stops application services, restarts the host, and checks service recovery.',
  os: 'Operating system', unsupported: 'Unsupported or unavailable', unknown: 'Unknown', unavailable: 'Refresh diagnostics to inspect host maintenance.',
  stale: 'This observation is no longer current. Wait for a fresh host connection before making changes.',
  rebootRequired: 'Security updates require reboot', required: 'Reboot required', notRequired: 'No reboot reported',
  receiptUnavailable: 'The saved maintenance record could not be read. Recovery is blocked until that record is available.',
  release: 'Release', backup: 'Verified backup before interruption', checked: 'Last checked',
  packageCount: 'Reviewed security packages', packagesInstalled: 'Installation verified', packagesRetained: 'Package recovery inputs retained',
  reboot: 'Review planned reboot', recover: 'Review maintenance recovery', recoverHelp: 'The previous interruption needs a new recovery review. Recovery restores the saved release without requesting another reboot.',
  rebootObserved: 'A new host boot was confirmed.', rebootUnconfirmed: 'Service recovery did not confirm a new host boot.', localReady: 'Local service recovery completed', publicChecks: 'Independent service checks',
  requirements: 'Changes require a fresh passkey check, tested recovery codes and public health checks configured under Monitoring. The independent Operations page stays available during production maintenance.',
  checks: {waiting: 'Waiting for fresh checks', passed: 'Passed', unverified: 'Return to service remains unverified'},
  stages: {preparing: 'Checking recovery prerequisites', backup: 'Creating and verifying backup', draining: 'Stopping application services', updating: 'Installing reviewed security updates', awaiting_reboot: 'Waiting for the host to reboot', restoring: 'Restoring services', ready: 'Local services recovered', recovery_required: 'Recovery review required'},
}
const tr: typeof en = {
  databaseRestart: 'Veritabanını yeniden başlatmayı incele', databaseObserved: 'Yeni PostgreSQL işlemi doğrulandı.', databaseUnconfirmed: 'Servisler kurtarıldı; veritabanının yeniden başladığı doğrulanmadı.',
  windowSkipped: 'Başlama aralığı kapandı; servisler çalışır durumda bırakıldı',
  cleanupComplete: 'Kurtarma depolaması kontrol edildi. Tamamlanmamış bakımlar, son yedi günlük kurtarma dosyaları ve son iki başarılı güncelleme saklanır.',
  cleanupUnavailable: 'Kurtarma depolamasının temizlenmesi gerekiyor. Temizliği yeniden denemek için bakım kurtarmasını inceleyin; paketler yeniden kurulmaz ve yeniden başlatma istenmez.',
  cleanupUnknown: 'Kurtarma depolaması temizliği doğrulanmadı.',
  coordination: 'Ubuntu otomatik güncellemeleri', coordinationStates: {ready: 'Bakımla eşgüdümlü', busy: 'Bir güncelleme çalışıyor. Bakıma başlamadan önce bekleyin.', unavailable: 'Eşgüdüm doğrulanmadı. Bakımdan önce Operasyonlar kurulumunu kontrol edin.'},
  title: 'Sunucu bakımı', help: 'Planlı yeniden başlatma doğrulanmış bir yedek oluşturur, uygulama servislerini durdurur, sunucuyu yeniden başlatır ve servislerin kurtarılmasını kontrol eder.',
  os: 'İşletim sistemi', unsupported: 'Desteklenmiyor veya kullanılamıyor', unknown: 'Bilinmiyor', unavailable: 'Sunucu bakımını incelemek için tanılamayı yenileyin.',
  stale: 'Bu gözlem artık güncel değil. Değişiklik yapmadan önce sunucunun yeniden bağlanmasını bekleyin.',
  rebootRequired: 'Güvenlik güncellemeleri yeniden başlatma gerektiriyor', required: 'Yeniden başlatma gerekli', notRequired: 'Yeniden başlatma gereksinimi bildirilmedi',
  receiptUnavailable: 'Kayıtlı bakım kaydı okunamadı. Kayıt kullanılabilir olana kadar kurtarma engellenir.',
  release: 'Sürüm', backup: 'Kesintiden önce doğrulanan yedek', checked: 'Son kontrol',
  packageCount: 'İncelenen güvenlik paketleri', packagesInstalled: 'Kurulum doğrulandı', packagesRetained: 'Paket kurtarma girdileri saklandı',
  reboot: 'Planlı yeniden başlatmayı incele', recover: 'Bakım kurtarmasını incele', recoverHelp: 'Önceki kesinti için yeni bir kurtarma incelemesi gerekiyor. Kurtarma, yeniden başlatma istemeden kayıtlı sürümü geri getirir.',
  rebootObserved: 'Sunucunun yeniden başladığı doğrulandı.', rebootUnconfirmed: 'Servis kurtarması sunucunun yeniden başladığını doğrulamadı.', localReady: 'Yerel servis kurtarması tamamlandı', publicChecks: 'Bağımsız servis kontrolleri',
  requirements: 'Değişiklikler güncel geçiş anahtarı doğrulaması, test edilmiş kurtarma kodları ve İzleme bölümünde yapılandırılmış genel sağlık kontrolleri gerektirir. Bağımsız Operasyonlar sayfası üretim bakımı sırasında kullanılabilir.',
  checks: {waiting: 'Güncel kontroller bekleniyor', passed: 'Başarılı', unverified: 'Servise dönüş henüz doğrulanmadı'},
  stages: {preparing: 'Kurtarma ön koşulları kontrol ediliyor', backup: 'Yedek oluşturulup doğrulanıyor', draining: 'Uygulama servisleri durduruluyor', updating: 'İncelenen güvenlik güncellemeleri kuruluyor', awaiting_reboot: 'Sunucunun yeniden başlaması bekleniyor', restoring: 'Servisler kurtarılıyor', ready: 'Yerel servisler kurtarıldı', recovery_required: 'Kurtarma incelemesi gerekli'},
}
const c = computed(() => locale.value === 'tr' ? tr : en)
const matchingOperation = computed(() => props.operation?.arguments.maintenance_id === props.data?.current?.id ? props.operation : undefined)
const publicState = computed(() => matchingOperation.value?.result.public_checks?.status ?? 'waiting')
function date(value?: number | null) { return value ? new Date(value * 1000).toLocaleString(locale.value) : c.value.unknown }
function requestReboot() {
  if (!props.fresh || !props.canReboot || !props.data?.supported || props.data.receipt_unavailable || props.data.current?.package_cleanup === 'unavailable' || (props.data.current && props.data.current.stage !== 'ready')) return
  emit('request', 'reboot_host', {maintenance_id: crypto.randomUUID().replaceAll('-', '')}, c.value.title)
}
function requestRecovery() {
  if (!props.fresh || !props.canRecover || !props.data?.current || props.data.receipt_unavailable) return
  emit('request', 'resume_host_maintenance', {maintenance_id: props.data.current.id}, `${c.value.title} · ${props.data.current.release}`)
}
function requestRestart() {
  if (!props.fresh || !props.canRestart || !props.data?.supported || props.data.receipt_unavailable || props.data.current?.package_cleanup === 'unavailable' || (props.data.current && props.data.current.stage !== 'ready')) return
  emit('request', 'restart_database', {maintenance_id: crypto.randomUUID().replaceAll('-', '')}, c.value.databaseRestart)
}
</script>
