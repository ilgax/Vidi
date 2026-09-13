<template>
  <section class="surface space-y-4" :aria-label="c.title">
    <div><h2 class="font-semibold">{{ c.title }}</h2><p class="text-sm text-slate-500 dark:text-slate-400">{{ c.help }}</p></div>
    <p v-if="!fresh" role="status" class="text-amber-700 dark:text-amber-300">{{ c.stale }}</p>
    <p v-if="!timers.length">{{ c.unavailable }}</p>
    <article v-for="timer in timers" :key="timer.name" class="border-t border-slate-200 dark:border-slate-700 pt-3 space-y-2">
      <div class="flex flex-wrap items-start justify-between gap-3">
        <div class="min-w-0"><h3 class="font-medium break-all">{{ timer.name }}</h3><p>{{ !fresh || !timer.available ? c.unavailable : timer.ready ? c.ready : c.needsRepair }}</p></div>
        <button class="btn-secondary" :aria-label="`${c.repair}: ${timer.name}`" :disabled="!canRepair(timer)" @click="repair(timer)">{{ c.repair }}</button>
      </div>
      <p v-if="fresh && timer.available && timer.service_state === 'failed'" class="text-rose-700 dark:text-rose-300">{{ c.jobFailed }}</p>
      <p v-else-if="fresh && timer.available && ['active', 'activating'].includes(timer.service_state ?? '')">{{ c.jobRunning }}</p>
      <p v-if="timer.repair_issue" class="text-sm text-amber-700 dark:text-amber-300">{{ c.issues[timer.repair_issue] ?? c.unavailable }}</p>
      <details v-if="timer.available && timer.status"><summary class="cursor-pointer text-sm">{{ c.details }}</summary><pre class="text-xs whitespace-pre-wrap break-all mt-2">{{ timer.status }}</pre></details>
    </article>
  </section>
</template>

<script setup lang="ts">
import {computed} from 'vue'
import {useI18n} from 'vue-i18n'
import type {BackupTimer, OperationsHost} from '../operations'
const props = defineProps<{host: OperationsHost; enabled: boolean; now: number}>()
const emit = defineEmits<{repair: [arguments_: {timer: string; timer_revision: string}]}>()
const {locale} = useI18n()
const production = ['vidi-backup.timer', 'vidi-backup-request.timer', 'vidi-backup-watchdog.timer']
const timers = computed(() => (props.host.observation.timers ?? []).filter(timer => (props.host.role === 'production' ? production : ['vidi-backup-verify.timer']).includes(timer.name)))
const fresh = computed(() => {
  const observed = props.host.observation.observed_at
  return props.host.online && props.host.active && typeof observed === 'number' && Number.isFinite(observed) && props.now - observed >= 0 && props.now - observed <= 120
})
function canRepair(timer: BackupTimer) { return props.enabled && fresh.value && timer.available && timer.repairable === true && /^[a-f0-9]{64}$/.test(timer.revision ?? '') }
function repair(timer: BackupTimer) { if (canRepair(timer)) emit('repair', {timer: timer.name, timer_revision: timer.revision!}) }
const c = computed(() => locale.value === 'tr' ? {
  title: 'Yedek zamanlamaları', help: 'Zamanlamayı onarmak, kaçırılan bir yedekleme veya doğrulamayı hemen başlatabilir. İşin sonucunu Yedekler bölümündeki kayıtlardan kontrol edin.',
  ready: 'Zamanlama etkin ve doğrulandı', needsRepair: 'Zamanlamanın onarılması gerekiyor', unavailable: 'Zamanlama durumu bilinmiyor', repair: 'Zamanlamayı onar', details: 'Zamanlayıcı ayrıntıları',
  stale: 'Güncel durumu görmek ve onarmak için tanılamayı yenileyin.', jobFailed: 'Son iş başarısız oldu. Zamanlamayı onarmak bu başarısızlık kaydını silmez.', jobRunning: 'Bir iş çalışıyor. Onarmadan önce bitmesini bekleyin.',
  issues: {overrides: 'Özel servis ayarları otomatik onarımı engelliyor.', unsupported_file: 'Desteklenmeyen birim dosyası onarımı engelliyor.', unmanaged_definition: 'Birim tanımı bu kurulum tarafından yönetilmiyor.', service_busy: 'İş bitene kadar onarım kullanılamaz.', unavailable: 'Tanılama veya sürümlenmiş zamanlama dosyaları kullanılamıyor.'} as Record<string, string>,
} : {
  title: 'Backup schedules', help: 'Repairing a schedule may start a missed backup or verification immediately. Check its job result in the Backups receipts.',
  ready: 'Schedule enabled and verified', needsRepair: 'Schedule needs repair', unavailable: 'Schedule state unknown', repair: 'Repair schedule', details: 'Timer details',
  stale: 'Refresh diagnostics to inspect and repair the current schedule.', jobFailed: 'The last job failed. Repairing the schedule preserves that failure record.', jobRunning: 'A job is running. Wait for it to finish before repairing.',
  issues: {overrides: 'Custom unit overrides prevent automatic repair.', unsupported_file: 'An unsupported unit file prevents repair.', unmanaged_definition: 'This installation does not manage the loaded unit definition.', service_busy: 'Repair is unavailable until the job finishes.', unavailable: 'Diagnostics or versioned schedule definitions are unavailable.'} as Record<string, string>,
})
</script>
