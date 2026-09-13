<template>
  <section class="surface space-y-4">
    <div class="flex flex-wrap justify-between gap-3"><h2 class="font-semibold">{{ c.title }}</h2><button class="btn-secondary" :disabled="busy" @click="load(true)">{{ c.refresh }}</button></div>
    <p class="text-sm text-slate-500">{{ c.help }}</p>
    <p v-if="error" role="alert" class="text-rose-700 dark:text-rose-300">{{ error }}</p>
    <p v-if="saved" role="status">{{ c.saved }}</p>
    <template v-if="snapshot">
      <p class="font-medium" role="status">{{ snapshot.configuration.enabled ? snapshot.approved ? c.enabled : c.approvalChanged : c.paused }}</p>
      <p class="text-sm">{{ c.next }}: {{ date(snapshot.next_at, snapshot.configuration.timezone) }}</p>
      <p v-if="!snapshot.supported" class="text-sm text-amber-700 dark:text-amber-300">{{ c.unavailable }}</p>
      <form class="space-y-4" @submit.prevent="review">
        <label class="flex items-center gap-2"><input v-model="draft.enabled" type="checkbox" :disabled="busy" />{{ c.automatic }}</label>
        <fieldset class="space-y-2" :disabled="busy"><legend class="text-sm font-medium">{{ c.days }}</legend><div class="flex flex-wrap gap-x-5 gap-y-2"><label v-for="(day, index) in c.weekdays" :key="index" class="flex items-center gap-2 text-sm"><input v-model="draft.weekdays" type="checkbox" :value="index" />{{ day }}</label></div></fieldset>
        <div class="grid gap-4 sm:grid-cols-3">
          <label class="block text-sm">{{ c.time }}<input v-model="draft.start" type="time" class="input mt-1 w-full" required :disabled="busy" /></label>
          <label class="block text-sm">{{ c.timezone }}<input v-model="draft.timezone" list="maintenance-timezones" class="input mt-1 w-full" required maxlength="80" :disabled="busy" /><datalist id="maintenance-timezones"><option v-for="zone in snapshot.timezones" :key="zone" :value="zone" /></datalist></label>
          <label class="block text-sm">{{ c.window }}<select v-model.number="draft.window_minutes" :aria-label="c.window" class="input mt-1 w-full" :disabled="busy"><option v-for="minutes in [30, 60, 120, 180]" :key="minutes" :value="minutes">{{ minutes }} {{ c.minutes }}</option></select></label>
        </div>
        <p class="text-xs text-slate-500">{{ c.windowHelp }}</p>
        <button class="btn-primary" :disabled="!canSave">{{ c.review }}</button>
        <p v-if="!elevated || (draft.enabled && !recoveryReady)" class="text-xs text-slate-500">{{ c.requirements }}</p>
      </form>
      <div v-if="snapshot.runs.length" class="border-t border-slate-200 dark:border-slate-800 pt-4 space-y-3" aria-live="polite">
        <h3 class="font-medium">{{ c.history }}</h3>
        <article v-for="run in snapshot.runs" :key="run.id" class="border-b border-slate-200 dark:border-slate-800 pb-3 space-y-1">
          <div class="flex flex-wrap justify-between gap-2 text-sm"><span>{{ date(run.opens, snapshot.configuration.timezone) }}</span><strong :class="run.phase === 'attention' ? 'text-amber-700 dark:text-amber-300' : ''">{{ c.phases[run.phase] }}</strong></div>
          <p class="text-sm text-slate-500">{{ c.reasons[run.reason] ?? c.reasons.admission_failed }}</p>
          <p v-if="run.operation" class="text-xs text-slate-500">{{ c.operationHelp }}</p>
        </article>
      </div>
    </template>
    <dialog ref="dialog" aria-labelledby="maintenance-schedule-title" class="m-auto rounded-lg bg-white dark:bg-slate-900 p-6 max-w-lg max-h-[calc(100dvh-2rem)] overflow-y-auto w-[calc(100%-2rem)] backdrop:bg-slate-950/50" @close="pending = null">
      <form method="dialog" class="space-y-4">
        <h2 id="maintenance-schedule-title" class="font-semibold text-lg">{{ c.review }}</h2>
        <p v-if="error" role="alert" class="text-rose-700 dark:text-rose-300">{{ error }}</p>
        <template v-if="pending">
          <p class="font-medium">{{ hostName }}</p><p>{{ pending.configuration.enabled ? c.impact : c.pauseImpact }}</p>
          <p v-if="pending.configuration.enabled" class="text-sm">{{ pending.configuration.weekdays.map(day => c.weekdays[day]).join(', ') }} · {{ pending.configuration.start }} · {{ pending.configuration.timezone }} · {{ pending.configuration.window_minutes }} {{ c.minutes }}</p>
          <p class="text-sm">{{ c.next }}: {{ date(previewNext, pending.configuration.timezone) }}</p>
        </template>
        <div class="flex justify-end gap-3"><button class="btn-secondary">{{ c.cancel }}</button><button type="button" class="btn-primary" :disabled="busy || !elevated" @click="save">{{ c.confirm }}</button></div>
      </form>
    </dialog>
  </section>
</template>

<script setup lang="ts">
import {computed, onMounted, onUnmounted, ref} from 'vue'
import {useI18n} from 'vue-i18n'
import {operationsApi as api, operationsError} from '../operations'

interface Policy {enabled: boolean; timezone: string; weekdays: number[]; start: string; window_minutes: number}
type Phase = 'waiting' | 'checking' | 'maintaining' | 'succeeded' | 'skipped' | 'attention'
interface Snapshot {host: string; revision: string | null; configuration: Policy; approved: boolean; supported: boolean; next_at: number | null; timezones: string[]; runs: {id: string; opens: number; closes: number; phase: Phase; reason: string; operation: string | null}[]}
interface Change {configuration: Policy; expected_revision: string | null; request_key: string}
const props = defineProps<{hostId: string; hostName: string; elevated: boolean; recoveryReady: boolean}>()
const {locale} = useI18n()
const snapshot = ref<Snapshot>(), draft = ref<Policy>({enabled: false, timezone: 'UTC', weekdays: [6], start: '03:00', window_minutes: 60})
const pending = ref<Change | null>(null), previewNext = ref<number | null>(null), dialog = ref<HTMLDialogElement>()
const busy = ref(false), error = ref(''), saved = ref(false)
const endpoint = computed(() => `/maintenance-schedules/${props.hostId}`)
const canSave = computed(() => !!snapshot.value && !busy.value && props.elevated && draft.value.weekdays.length > 0 && (!draft.value.enabled || (props.recoveryReady && snapshot.value.supported)))
const en = {
  title: 'Automatic Ubuntu maintenance', help: 'Choose when security updates may start. Each run uses the verified backup, package, reboot and recovery checks.',
  refresh: 'Refresh schedule', automatic: 'Enable automatic security maintenance', enabled: 'Automatic maintenance enabled', paused: 'Automatic maintenance paused', approvalChanged: 'Automatic maintenance paused: review and save the schedule to renew its approval.',
  days: 'Maintenance days', weekdays: ['Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday', 'Sunday'], time: 'Start time', timezone: 'Time zone', window: 'Start window', minutes: 'minutes',
  windowHelp: 'A missed window is skipped. Services can be stopped only after the checks pass within this window. Work already underway continues to completion and may finish after the window closes. Enabling or editing starts with the next future window.',
  next: 'Next window', none: 'None scheduled', unavailable: 'A fresh, ready Ubuntu executor with scheduling support is required to enable a schedule. You can still pause an existing schedule while the host is unavailable.',
  review: 'Review maintenance schedule', impact: 'Authorizes automatic Ubuntu security installation and required reboots during the selected start windows. Each run verifies a fresh backup, stops services and checks recovery. Students and teachers temporarily lose service. Package holds and exclusions are preserved.',
  pauseImpact: 'Pauses future scheduled maintenance and cancels queued work. Maintenance already underway continues through its recovery checks.', cancel: 'Cancel', confirm: 'Save schedule', saved: 'Schedule saved.',
  requirements: 'Verify your passkey to change the schedule. Enabling also requires tested recovery codes and configured independent public checks.', failed: 'The schedule response could not be confirmed. Refresh the schedule or retry the same review.',
  history: 'Scheduled runs', operationHelp: 'The detailed execution result is available in Operation history.',
  phases: {waiting: 'Waiting', checking: 'Inspecting updates', maintaining: 'Maintenance in progress', succeeded: 'Completed', skipped: 'Skipped', attention: 'Needs attention'},
  reasons: {waiting: 'Waiting for the maintenance window.', running: 'The scheduled operation is running.', host_unavailable: 'Waiting for a fresh, ready host.', host_busy: 'Waiting for another host operation to finish.', missed_window: 'The start window was missed; no late maintenance was started.', approval_changed: 'The schedule or its account approval changed.', inspection_failed: 'Package inspection failed. Review the operation result.', inspection_stale: 'Package inspection became stale. A new installation was not approved.', admission_failed: 'Maintenance prerequisites did not pass. Review host maintenance and public checks.', no_updates: 'No eligible updates or required reboot were found.', completed: 'Maintenance and independent recovery checks passed.', maintenance_failed: 'Maintenance needs review. Inspect its saved result and recover through Host maintenance.', outcome_unknown: 'The executor outcome is unknown. Inspect host state before recovery.', window_cancelled: 'Queued maintenance was cancelled or the start window closed before interruption.'} as Record<string, string>,
}
const tr: typeof en = {
  title: 'Otomatik Ubuntu bakımı', help: 'Güvenlik güncellemelerinin başlayabileceği zamanı seçin. Her çalıştırma doğrulanmış yedek, paket, yeniden başlatma ve kurtarma kontrollerini kullanır.',
  refresh: 'Bakım takvimini yenile', automatic: 'Otomatik güvenlik bakımını etkinleştir', enabled: 'Otomatik bakım etkin', paused: 'Otomatik bakım duraklatıldı', approvalChanged: 'Otomatik bakım duraklatıldı: onayı yenilemek için takvimi inceleyip kaydedin.',
  days: 'Bakım günleri', weekdays: ['Pazartesi', 'Salı', 'Çarşamba', 'Perşembe', 'Cuma', 'Cumartesi', 'Pazar'], time: 'Başlangıç saati', timezone: 'Saat dilimi', window: 'Başlama aralığı', minutes: 'dakika',
  windowHelp: 'Kaçırılan aralık atlanır. Servisler ancak kontroller bu aralık içinde geçerse durdurulabilir. Başlamış işler tamamlanana kadar sürer ve aralık kapandıktan sonra bitebilir. Etkinleştirme ve değişiklikler gelecekteki ilk aralıkla başlar.',
  next: 'Sonraki aralık', none: 'Planlanmadı', unavailable: 'Etkinleştirmek için takvim desteği olan güncel ve hazır bir Ubuntu işçisi gerekir. Sunucuya erişilemiyorken mevcut takvimi duraklatabilirsiniz.',
  review: 'Bakım takvimini incele', impact: 'Seçilen başlama aralıklarında otomatik Ubuntu güvenlik kurulumu ve gereken yeniden başlatmalar yetkilendirilir. Her çalıştırma yeni bir yedeği doğrular, servisleri durdurur ve kurtarmayı kontrol eder. Öğrenciler ve öğretmenler geçici olarak hizmet alamaz. Paket bekletmeleri ve istisnaları korunur.',
  pauseImpact: 'Gelecekteki planlı bakım duraklatılır ve sıradaki işler iptal edilir. Başlamış bakım kurtarma kontrolleriyle devam eder.', cancel: 'İptal', confirm: 'Takvimi kaydet', saved: 'Bakım takvimi kaydedildi.',
  requirements: 'Takvimi değiştirmek için geçiş anahtarınızı doğrulayın. Etkinleştirmek için test edilmiş kurtarma kodları ve yapılandırılmış bağımsız genel kontroller de gerekir.', failed: 'Takvim yanıtı doğrulanamadı. Takvimi yenileyin veya aynı incelemeyi yeniden deneyin.',
  history: 'Planlı çalıştırmalar', operationHelp: 'Ayrıntılı yürütme sonucu İşlem geçmişi bölümündedir.',
  phases: {waiting: 'Bekliyor', checking: 'Güncellemeler inceleniyor', maintaining: 'Bakım sürüyor', succeeded: 'Tamamlandı', skipped: 'Atlandı', attention: 'İnceleme gerekiyor'},
  reasons: {waiting: 'Bakım aralığı bekleniyor.', running: 'Planlı işlem çalışıyor.', host_unavailable: 'Güncel ve hazır bir sunucu bekleniyor.', host_busy: 'Başka bir sunucu işleminin bitmesi bekleniyor.', missed_window: 'Başlama aralığı kaçırıldı; geç bakım başlatılmadı.', approval_changed: 'Takvim veya hesap onayı değişti.', inspection_failed: 'Paket incelemesi başarısız. İşlem sonucunu inceleyin.', inspection_stale: 'Paket incelemesi eskidi. Yeni kurulum onaylanmadı.', admission_failed: 'Bakım ön koşulları geçmedi. Sunucu bakımını ve genel kontrolleri inceleyin.', no_updates: 'Uygun güncelleme veya gerekli yeniden başlatma bulunmadı.', completed: 'Bakım ve bağımsız kurtarma kontrolleri geçti.', maintenance_failed: 'Bakımın incelenmesi gerekiyor. Kayıtlı sonucu inceleyip Sunucu bakımı üzerinden kurtarın.', outcome_unknown: 'İşçinin sonucu bilinmiyor. Kurtarmadan önce sunucu durumunu inceleyin.', window_cancelled: 'Sıradaki bakım iptal edildi veya kesintiden önce başlama aralığı kapandı.'},
}
const c = computed(() => locale.value === 'tr' ? tr : en)
const clone = (value: Policy): Policy => ({...value, weekdays: [...value.weekdays]})
function date(value: number | null, zone: string) { return value === null ? c.value.none : `${new Date(value * 1000).toLocaleString(locale.value, {timeZone: zone})} (${zone})` }
async function load(reset = false) {
  if (busy.value) return
  busy.value = true
  try { const {data} = await api.get<Snapshot>(endpoint.value); snapshot.value = data; if (reset) draft.value = clone(data.configuration); error.value = '' }
  catch (e) { error.value = operationsError(e, c.value.failed) }
  finally { busy.value = false }
}
async function review() {
  if (!canSave.value || !snapshot.value) return
  busy.value = true; error.value = ''; saved.value = false
  try {
    const configuration = clone(draft.value)
    const {data} = await api.post(`${endpoint.value}/preview`, {configuration})
    previewNext.value = data.next_at
    pending.value = {configuration, expected_revision: snapshot.value.revision, request_key: crypto.randomUUID()}
    dialog.value?.showModal()
  } catch (e) { error.value = operationsError(e, c.value.failed) }
  finally { busy.value = false }
}
async function save() {
  if (!pending.value || !props.elevated || busy.value) return
  busy.value = true; error.value = ''
  try { const {data} = await api.put<Snapshot>(endpoint.value, pending.value); snapshot.value = data; draft.value = clone(data.configuration); saved.value = true; dialog.value?.close() }
  catch (e) { error.value = operationsError(e, c.value.failed) }
  finally { busy.value = false }
}
let timer: ReturnType<typeof setInterval>
onMounted(() => { void load(true); timer = setInterval(() => { if (!pending.value && document.visibilityState === 'visible') void load() }, 30000) })
onUnmounted(() => clearInterval(timer))
</script>
