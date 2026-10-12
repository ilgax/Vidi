<template>
  <section class="surface space-y-4">
    <div class="flex flex-wrap justify-between gap-3"><h2 class="font-semibold">{{ copy.title }}</h2><button class="btn-secondary" :disabled="busy" @click="load">{{ copy.refresh }}</button></div>
    <p class="text-sm text-slate-500">{{ copy.help }}</p>
    <p v-if="error" role="alert" class="text-rose-600 dark:text-rose-400">{{ error }}</p>
    <div v-for="item in health" :key="item.id" class="border-b border-slate-200 dark:border-slate-700 pb-3">
      <div class="flex flex-wrap justify-between gap-2"><strong>{{ item.id === 'system:management-backup' ? backupCopy.name : item.id === 'system:auto-reboot' ? rebootCopy.title : item.details.name }}</strong><span>{{ state(item) }}</span></div>
      <p v-for="issue in item.details.issues" :key="issue" class="text-sm">{{ issueLabel(issue) }}</p>
      <p v-if="item.details.failure" class="text-sm">{{ copy.probeFailed }}</p><p v-if="item.details.http_status" class="text-sm">HTTP {{ item.details.http_status }}</p>
      <p v-if="item.id === 'system:management-backup'" class="text-sm text-slate-500">{{ backupCopy.success }}: {{ date(item.details.last_success_at ?? null) }}. {{ backupCopy.boundary }}</p>
      <p class="text-xs text-slate-500">{{ date(item.observed) }}<span v-if="item.notification_accepted && item.accepted_at != null"> · {{ copy.accepted }}: {{ date(item.accepted_at) }}</span><span v-else-if="webhookConfigured"> · {{ copy.unconfirmed }}</span></p>
    </div>
    <p v-if="!health.length" class="text-slate-500">{{ copy.empty }}</p>
    <form class="space-y-3" @submit.prevent="save">
      <h3 class="font-medium">{{ copy.probes }}</h3>
      <div v-for="(probe, index) in probes" :key="index" class="grid gap-2 sm:grid-cols-[1fr_2fr_auto]">
        <label>{{ copy.name }}<input v-model="probe.name" class="input w-full mt-1" required maxlength="80" :disabled="busy" /></label><label>{{ copy.endpoint }}<input v-model="probe.url" type="url" class="input w-full mt-1" :placeholder="endpointExample" required :disabled="busy" /></label><button type="button" class="btn-secondary self-end" :disabled="busy" @click="probes.splice(index, 1)">{{ copy.remove }}</button>
      </div>
      <button type="button" class="btn-secondary" :disabled="busy || probes.length >= 5" @click="probes.push({name: '', url: ''})">{{ copy.add }}</button>
      <label class="block">{{ copy.webhook }}<input v-model="webhook" type="password" autocomplete="off" class="input w-full mt-1" :placeholder="webhookConfigured ? copy.replace : copy.unconfigured" :disabled="busy" /></label>
      <p class="text-sm text-slate-500">{{ copy.webhookHelp }}</p>
      <button class="btn-primary" :disabled="busy || !elevated">{{ copy.save }}</button>
      <p v-if="saved" role="status">{{ copy.saved }}</p>
    </form>
    <form class="space-y-3" @submit.prevent="saveReboot">
      <h3 class="font-medium">{{ rebootCopy.title }}</h3>
      <p class="text-sm text-slate-500">{{ rebootCopy.help }}</p>
      <label class="flex items-center gap-2"><input v-model="rebootEnabled" type="checkbox" :disabled="busy" /> {{ rebootCopy.enabled }}</label>
      <div class="grid gap-2 sm:grid-cols-2">
        <label>{{ rebootCopy.key }}<input v-model="rebootKey" type="password" autocomplete="off" class="input w-full mt-1" :placeholder="rebootConfigured ? copy.replace : copy.unconfigured" :disabled="busy" /></label>
        <label>{{ rebootCopy.hash }}<input v-model="rebootHash" type="password" autocomplete="off" class="input w-full mt-1" :placeholder="rebootConfigured ? copy.replace : copy.unconfigured" :disabled="busy" /></label>
      </div>
      <button class="btn-primary" :disabled="busy || !elevated">{{ rebootCopy.save }}</button>
      <p v-if="rebootSaved" role="status">{{ copy.saved }}</p>
    </form>
  </section>
</template>
<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { operationsApi as api, operationsError } from '../operations'
import { vidiPublicUrl } from '../vidiOrigin'
defineProps<{ elevated: boolean }>()
type Health = { id: string; status: string; observed: number; notified: number | null; notified_status: string | null; accepted_at?: number | null; notification_accepted?: boolean; details: { name: string; issues?: string[]; failure?: string; http_status?: number; last_success_at?: number | null } }
const { locale } = useI18n()
const backupCopy = computed(() => locale.value === 'tr' ? {
  name: 'Yönetim durumu yedeği', success: 'Son şifreli yedek',
  boundary: 'Bu kayıt yerel arşivin oluşturulduğunu gösterir. Sunucu dışı kopyayı ve elle geri yüklemeyi ayrı doğrulayın.',
} : {
  name: 'Management-state backup', success: 'Last encrypted backup',
  boundary: 'This receipt confirms local archive creation. Verify the off-host copy and manual restore separately.',
})
const endpointExample = vidiPublicUrl('/api/health')
const probes = ref<{ name: string; url: string }[]>([]), health = ref<Health[]>([])
const rebootEnabled = ref(false), rebootConfigured = ref(false), rebootKey = ref(''), rebootHash = ref(''), rebootSaved = ref(false)
const rebootCopy = computed(() => locale.value === 'tr' ? {
  title: 'Otomatik yeniden başlatma', enabled: 'Üretim sunucusu donarsa RackNerd üzerinden yeniden başlat',
  help: 'İşçi bağlantısı ve tüm genel kontroller 10 dakika boyunca başarısız olursa, RackNerd sunucuyu çevrimiçi gösteriyorsa Operasyonlar sunucuyu yeniden başlatır. En az 20 dakika arayla ve günde en fazla 3 kez. Anahtarlar sonradan okunamaz.',
  key: 'RackNerd API anahtarı', hash: 'RackNerd API hash', save: 'Otomatik yeniden başlatmayı kaydet',
} : {
  title: 'Automatic reboot', enabled: 'Reboot the production server through RackNerd if it freezes',
  help: 'When the executor heartbeat and every public check have failed for 10 minutes and RackNerd still reports the VPS online, Operations reboots it. At least 20 minutes apart and at most 3 times a day. The credentials cannot be read back.',
  key: 'RackNerd API key', hash: 'RackNerd API hash', save: 'Save automatic reboot',
})
const webhook = ref(''), webhookConfigured = ref(false), busy = ref(false), error = ref(''), saved = ref(false), now = ref(Date.now() / 1000)
const copy = computed(() => locale.value === 'tr' ? { title: 'Bağımsız izleme', help: 'Bu kontroller üretim veritabanından ve FCM’den bağımsız çalışır. Yönetim sunucusunun kendisi için ayrı bir sağlayıcıda dış izleme kurun.', refresh: 'Yenile', healthy: 'Kontroller başarılı', attention: 'İnceleme gerekiyor', stale: 'Gözlem güncel değil', retired: 'İzleme durduruldu', unconfirmed: 'Bu durum için bildirim kabulü doğrulanmadı', accepted: 'Bildirim sağlayıcısı kabul etti', empty: 'Henüz gözlem yok.', probes: 'Genel erişim kontrolleri', name: 'Ad', endpoint: 'HTTPS sağlık adresi', remove: 'Kaldır', add: 'Kontrol ekle', webhook: 'Bağımsız bildirim webhook adresi', replace: 'Yapılandırıldı; değiştirmek için yeni adres girin', unconfigured: 'Yapılandırılmadı', webhookHelp: 'Webhook JSON olaylarını kabul etmelidir. Kalıcı arızalarda ve düzelmelerde bildirilir; aynı durum tekrar gönderilmez. Bildirim adresi sonradan okunamaz.', save: 'İzlemeyi kaydet', saved: 'Kaydedildi. Sonuçlar sonraki izleme turunda güncellenir.', failed: 'İzleme ayarları güncellenemedi.', probeFailed: 'Genel erişim kontrolü başarısız.', heartbeat: 'İşçi bağlantısı yok', resource: 'Kaynak gözlemi güncel değil', disk: 'Disk alanı azalıyor', recovery: 'Dağıtım kurtarılmalı', unavailable: 'Servis gözlemi alınamıyor', service: 'Servis başarısız', timer: 'Zamanlayıcı etkin değil' } : { title: 'Independent monitoring', help: 'These checks run independently of the production database and FCM. Configure an external provider to monitor the management host itself.', refresh: 'Refresh', healthy: 'Checks passed', attention: 'Needs attention', stale: 'Observation stale', retired: 'Monitoring retired', unconfirmed: 'Notification acceptance unconfirmed for this state', accepted: 'Notification provider accepted', empty: 'No observations yet.', probes: 'Public availability checks', name: 'Name', endpoint: 'HTTPS health endpoint', remove: 'Remove', add: 'Add check', webhook: 'Independent notification webhook', replace: 'Configured; enter a new endpoint to replace', unconfigured: 'Not configured', webhookHelp: 'The webhook must accept JSON events. Sustained failures and recoveries trigger notifications; unchanged states stay quiet. The stored notification endpoint cannot be read back.', save: 'Save monitoring', saved: 'Saved. Results update on the next monitoring cycle.', failed: 'Could not update monitoring.', probeFailed: 'Public availability check failed.', heartbeat: 'Executor heartbeat missing', resource: 'Resource observation stale', disk: 'Disk space is low', recovery: 'Deployment needs recovery', unavailable: 'Service observation unavailable', service: 'Service failed', timer: 'Timer inactive' })
function state(item: Health) { return now.value - item.observed > 120 ? copy.value.stale : item.status === 'healthy' ? copy.value.healthy : item.status === 'retired' ? copy.value.retired : copy.value.attention }
function date(value: number | null) { return value ? new Date(value * 1000).toLocaleString(locale.value) : '—' }
function issueLabel(issue: string) {
  const [code, target] = issue.split(':')
  const tr = locale.value === 'tr'
  const labels: Record<string, string> = {
    executor_heartbeat_missing: copy.value.heartbeat, resource_observation_stale: copy.value.resource, disk_pressure: copy.value.disk,
    deployment_recovery_required: copy.value.recovery, service_observation_unavailable: copy.value.unavailable,
    service_failed: copy.value.service, timer_inactive: copy.value.timer,
    backup_verification_unavailable: tr ? 'Yedek doğrulama kaydı alınamıyor' : 'Backup verification receipt unavailable',
    backup_verification_failed: tr ? 'Son geri yükleme testi başarısız' : 'Latest restore test failed',
    backup_verification_interrupted: tr ? 'Geri yükleme testi süreyi aştı; sonuç belirsiz' : 'Restore test exceeded its time limit; outcome unknown',
    backup_verification_stale: tr ? 'Başarılı haftalık geri yükleme doğrulaması güncel değil' : 'Successful weekly restore verification is overdue',
    management_backup_unavailable: tr ? 'Yönetim yedeği kaydı alınamıyor; ilk yedekleme kurulumunu kontrol edin' : 'Management backup receipt unavailable; check initial backup setup',
    management_backup_failed: tr ? 'Son yönetim yedeklemesi başarısız' : 'Latest management backup failed',
    auto_reboot_triggered: tr ? 'Sunucu donduğu için RackNerd üzerinden yeniden başlatıldı' : 'Rebooted through RackNerd because the server froze',
    auto_reboot_blocked: tr ? 'Otomatik yeniden başlatma yapılamadı' : 'Automatic reboot was blocked',
    management_backup_stale: tr ? 'Son 36 saatte başarılı yönetim yedeği yok' : 'No successful management backup in the last 36 hours',
  }
  return (labels[code ?? ''] ?? code) + (target ? ': ' + target : '')
}
async function load() { busy.value = true; error.value = ''; try { const { data } = await api.get('/monitoring'); probes.value = data.probes; health.value = data.health; webhookConfigured.value = data.webhook_configured; const reboot = (await api.get('/auto-reboot')).data; rebootConfigured.value = reboot.configured; rebootEnabled.value = reboot.enabled } catch (e) { error.value = operationsError(e, copy.value.failed) } finally { busy.value = false } }
async function saveReboot() { busy.value = true; error.value = ''; rebootSaved.value = false; try { await api.put('/auto-reboot', { enabled: rebootEnabled.value, key: rebootKey.value || null, hash: rebootHash.value || null }); rebootKey.value = ''; rebootHash.value = ''; rebootSaved.value = true; await load() } catch (e) { error.value = operationsError(e, copy.value.failed) } finally { busy.value = false } }
async function save() { busy.value = true; error.value = ''; saved.value = false; try { await api.put('/monitoring', { probes: probes.value, webhook: webhook.value || null }); webhook.value = ''; saved.value = true; await load() } catch (e) { error.value = operationsError(e, copy.value.failed) } finally { busy.value = false } }
let timer: ReturnType<typeof setInterval>
onMounted(() => { void load(); timer = setInterval(() => { now.value = Date.now() / 1000; if (!busy.value && document.visibilityState === 'visible') void api.get('/overview').then(({data}) => { health.value = data.health }).catch(() => { error.value = copy.value.stale }) }, 30000) })
onUnmounted(() => { clearInterval(timer); webhook.value = ''; rebootKey.value = ''; rebootHash.value = '' })
</script>
