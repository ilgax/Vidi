<template>
  <section class="space-y-6">
    <div class="flex flex-wrap items-start justify-between gap-4">
      <div>
        <h1 class="text-2xl font-bold text-slate-900 dark:text-slate-100">{{ copy.title }}</h1>
        <p class="mt-1 text-sm text-slate-500 dark:text-slate-400">{{ copy.subtitle }}</p>
      </div>
      <button
        class="rounded-lg bg-brand-600 px-4 py-2 text-sm font-semibold text-white shadow-sm transition hover:bg-brand-700 disabled:cursor-not-allowed disabled:opacity-50"
        :disabled="requesting || status?.running || !!status?.queued_requests || !canRequest"
        @click="requestBackup"
      >
        {{ requestButtonText }}
      </button>
    </div>

    <div v-if="loading" class="rounded-xl border border-slate-200 bg-white p-6 text-sm text-slate-500 dark:border-slate-800 dark:bg-slate-900 dark:text-slate-400">
      {{ copy.loading }}
    </div>

    <div v-else-if="error" class="rounded-xl border border-rose-200 bg-rose-50 p-5 text-sm text-rose-700 dark:border-rose-900 dark:bg-rose-950/30 dark:text-rose-300">
      {{ error }}
    </div>

    <template v-else-if="status">
      <div v-if="status.missing_configuration.length" class="rounded-xl border border-amber-200 bg-amber-50 p-5 dark:border-amber-900 dark:bg-amber-950/30">
        <p class="text-sm font-semibold text-amber-800 dark:text-amber-300">{{ copy.configurationIncomplete }}</p>
        <p class="mt-1 text-xs text-amber-700 dark:text-amber-400">{{ status.missing_configuration.join(', ') }}</p>
      </div>

      <div class="grid gap-4 md:grid-cols-2 xl:grid-cols-4">
        <div class="rounded-xl border border-slate-200 bg-white p-5 dark:border-slate-800 dark:bg-slate-900">
          <p class="text-xs font-semibold uppercase tracking-wide text-slate-500 dark:text-slate-400">{{ copy.health }}</p>
          <p class="mt-2 text-lg font-semibold" :class="status.healthy ? 'text-emerald-600 dark:text-emerald-400' : 'text-rose-600 dark:text-rose-400'">
            {{ status.healthy ? copy.healthy : copy.needsAttention }}
          </p>
          <p class="mt-1 text-xs text-slate-500 dark:text-slate-400">{{ copy.healthHelp }}</p>
        </div>

        <div class="rounded-xl border border-slate-200 bg-white p-5 dark:border-slate-800 dark:bg-slate-900">
          <p class="text-xs font-semibold uppercase tracking-wide text-slate-500 dark:text-slate-400">{{ copy.latestSuccess }}</p>
          <p class="mt-2 text-lg font-semibold text-slate-900 dark:text-slate-100">{{ latestSuccessText }}</p>
          <p class="mt-1 text-xs text-slate-500 dark:text-slate-400">{{ freshnessText }}</p>
        </div>

        <div class="rounded-xl border border-slate-200 bg-white p-5 dark:border-slate-800 dark:bg-slate-900">
          <p class="text-xs font-semibold uppercase tracking-wide text-slate-500 dark:text-slate-400">{{ copy.nextBackup }}</p>
          <p class="mt-2 text-lg font-semibold text-slate-900 dark:text-slate-100">{{ formatDate(status.next_scheduled_at) }}</p>
          <p class="mt-1 text-xs text-slate-500 dark:text-slate-400">{{ status.schedule_utc }}</p>
        </div>

        <div class="rounded-xl border border-slate-200 bg-white p-5 dark:border-slate-800 dark:bg-slate-900">
          <p class="text-xs font-semibold uppercase tracking-wide text-slate-500 dark:text-slate-400">{{ copy.queue }}</p>
          <p class="mt-2 text-lg font-semibold text-slate-900 dark:text-slate-100">{{ queueText }}</p>
          <p class="mt-1 text-xs text-slate-500 dark:text-slate-400">{{ copy.queueHelp }}</p>
        </div>
      </div>

      <div class="grid gap-4 md:grid-cols-3">
        <RuntimeCard :label="copy.worker" :ok="status.worker_online" :detail="workerDetail" :on-text="copy.online" :off-text="copy.offline" />
        <RuntimeCard :label="copy.scheduler" :ok="status.scheduler_enabled" :detail="copy.schedulerHelp" :on-text="copy.enabled" :off-text="copy.disabled" />
        <RuntimeCard :label="copy.watchdog" :ok="status.watchdog_enabled" :detail="copy.watchdogHelp" :on-text="copy.enabled" :off-text="copy.disabled" />
      </div>

      <div class="rounded-xl border border-slate-200 bg-white p-5 dark:border-slate-800 dark:bg-slate-900">
        <div class="flex items-center justify-between gap-4">
          <h2 class="font-semibold text-slate-900 dark:text-slate-100">{{ copy.latestState }}</h2>
          <button class="text-sm font-medium text-brand-600 hover:text-brand-700 dark:text-blue-400" @click="loadStatus">{{ copy.refresh }}</button>
        </div>
        <dl class="mt-4 grid gap-4 sm:grid-cols-2">
          <div>
            <dt class="text-xs uppercase tracking-wide text-slate-500 dark:text-slate-400">{{ copy.event }}</dt>
            <dd class="mt-1 text-sm font-medium text-slate-800 dark:text-slate-200">{{ formatEvent(status.latest_event) }}</dd>
          </div>
          <div>
            <dt class="text-xs uppercase tracking-wide text-slate-500 dark:text-slate-400">{{ copy.eventTime }}</dt>
            <dd class="mt-1 text-sm font-medium text-slate-800 dark:text-slate-200">{{ formatDate(status.latest_event_at) }}</dd>
          </div>
          <div>
            <dt class="text-xs uppercase tracking-wide text-slate-500 dark:text-slate-400">{{ copy.lastFailure }}</dt>
            <dd class="mt-1 text-sm font-medium text-slate-800 dark:text-slate-200">{{ failureText }}</dd>
          </div>
          <div>
            <dt class="text-xs uppercase tracking-wide text-slate-500 dark:text-slate-400">{{ copy.trigger }}</dt>
            <dd class="mt-1 text-sm font-medium text-slate-800 dark:text-slate-200">{{ triggerText }}</dd>
          </div>
          <div class="sm:col-span-2">
            <dt class="text-xs uppercase tracking-wide text-slate-500 dark:text-slate-400">{{ copy.latestSnapshot }}</dt>
            <dd class="mt-1 break-all font-mono text-xs text-slate-700 dark:text-slate-300">{{ status.latest_snapshot_key || copy.noSnapshot }}</dd>
          </div>
        </dl>
      </div>
    </template>
  </section>
</template>

<script setup lang="ts">
import { computed, defineComponent, h, onMounted, onUnmounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../api'

type BackupStatus = {
  healthy: boolean
  configured: boolean
  worker_online: boolean
  worker_last_seen_at: string | null
  scheduler_enabled: boolean
  watchdog_enabled: boolean
  request_worker_enabled: boolean
  missing_configuration: string[]
  latest_success_at: string | null
  latest_snapshot_key: string | null
  latest_success_trigger: string | null
  latest_failure_at: string | null
  latest_failure_exit_code: number | null
  latest_event: string | null
  latest_event_at: string | null
  queued_requests: number
  running: boolean
  freshness_seconds: number | null
  next_scheduled_at: string
  schedule_utc: string
}

const RuntimeCard = defineComponent({
  props: {
    label: { type: String, required: true },
    ok: { type: Boolean, required: true },
    detail: { type: String, required: true },
    onText: { type: String, required: true },
    offText: { type: String, required: true },
  },
  setup(props) {
    return () => h('div', { class: 'rounded-xl border border-slate-200 bg-white p-5 dark:border-slate-800 dark:bg-slate-900' }, [
      h('p', { class: 'text-xs font-semibold uppercase tracking-wide text-slate-500 dark:text-slate-400' }, props.label),
      h('p', { class: ['mt-2 text-lg font-semibold', props.ok ? 'text-emerald-600 dark:text-emerald-400' : 'text-rose-600 dark:text-rose-400'] }, props.ok ? props.onText : props.offText),
      h('p', { class: 'mt-1 text-xs text-slate-500 dark:text-slate-400' }, props.detail),
    ])
  },
})

const { locale } = useI18n()
const status = ref<BackupStatus | null>(null)
const loading = ref(true)
const requesting = ref(false)
const error = ref('')
let poll: ReturnType<typeof setInterval> | null = null

const copy = computed(() => locale.value === 'tr' ? {
  title: 'Yedekler', subtitle: 'Üretim yedekleme sağlığı ve manuel yedekleme işlemleri.', loading: 'Yedekleme durumu yükleniyor…',
  backupNow: 'Şimdi yedekle', queuing: 'Sıraya alınıyor…', running: 'Yedekleme çalışıyor', queued: 'Yedekleme sırada', unavailable: 'Yedekleme kullanılamıyor',
  configurationIncomplete: 'Yedekleme yapılandırması eksik', health: 'Sağlık', healthy: 'Sağlıklı', needsAttention: 'Dikkat gerekiyor',
  healthHelp: 'Sağlıklı durum; çalışan zamanlayıcıları, çevrimiçi işçiyi ve son 18 saatte doğrulanmış bir yedeği gerektirir.', latestSuccess: 'Son başarılı yedek',
  nextBackup: 'Sonraki yedek', queue: 'Kuyruk', queueHelp: 'Manuel istekler yaklaşık bir dakika içinde alınır.', worker: 'Yedekleme işçisi', online: 'Çevrimiçi', offline: 'Çevrimdışı',
  scheduler: 'Zamanlayıcı', schedulerHelp: 'Otomatik yedekler on iki saatte bir çalışır.', watchdog: 'Gözcü', watchdogHelp: 'Yedek tazeliğini saatte bir denetler.', enabled: 'Etkin', disabled: 'Devre dışı',
  latestState: 'Son durum', refresh: 'Yenile', event: 'Olay', eventTime: 'Olay zamanı', lastFailure: 'Son hata', trigger: 'Tetikleyici', latestSnapshot: 'Son anlık görüntü',
  noSnapshot: 'Henüz başarılı anlık görüntü kaydedilmedi', never: 'Hiçbir zaman', noEvents: 'Henüz yedekleme olayı yok', noFailure: 'Kayıtlı hata yok', scheduled: 'Otomatik', manual: 'Manuel', unknown: 'Bilinmiyor',
  noVerified: 'Henüz doğrulanmış üretim yedeği tamamlanmadı.', minutesAgo: 'dk önce', hoursAgo: 'sa önce', workerSeen: 'Son sinyal', queueRunning: 'Çalışıyor', queueCount: 'sırada', requestFailed: 'Yedekleme isteği sıraya alınamadı.', loadFailed: 'Yedekleme durumu yüklenemedi.',
} : {
  title: 'Backups', subtitle: 'Production backup health and manual backup operations.', loading: 'Loading backup status…',
  backupNow: 'Back up now', queuing: 'Queuing…', running: 'Backup running', queued: 'Backup queued', unavailable: 'Backup unavailable',
  configurationIncomplete: 'Backup configuration is incomplete', health: 'Health', healthy: 'Healthy', needsAttention: 'Needs attention',
  healthHelp: 'Healthy requires live timers, an online worker, and a verified backup within the last 18 hours.', latestSuccess: 'Latest successful backup',
  nextBackup: 'Next backup', queue: 'Queue', queueHelp: 'Manual requests are picked up within about a minute.', worker: 'Backup worker', online: 'Online', offline: 'Offline',
  scheduler: 'Scheduler', schedulerHelp: 'Automatic backups run every twelve hours.', watchdog: 'Watchdog', watchdogHelp: 'Checks backup freshness every hour.', enabled: 'Enabled', disabled: 'Disabled',
  latestState: 'Latest state', refresh: 'Refresh', event: 'Event', eventTime: 'Event time', lastFailure: 'Last failure', trigger: 'Trigger', latestSnapshot: 'Latest snapshot',
  noSnapshot: 'No successful snapshot recorded yet', never: 'Never', noEvents: 'No backup events yet', noFailure: 'No recorded failure', scheduled: 'Scheduled', manual: 'Manual', unknown: 'Unknown',
  noVerified: 'No verified production backup has completed.', minutesAgo: 'min ago', hoursAgo: 'ago', workerSeen: 'Last heartbeat', queueRunning: 'Running', queueCount: 'queued', requestFailed: 'Could not queue backup.', loadFailed: 'Could not load backup status.',
})

function formatDate(value: string | null): string {
  if (!value) return copy.value.never
  return new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'short' }).format(new Date(value))
}

function formatEvent(value: string | null): string {
  if (!value) return copy.value.noEvents
  return value.replace('backup.', '').replaceAll('_', ' ')
}

const canRequest = computed(() => !!status.value?.configured && !!status.value?.worker_online && !!status.value?.request_worker_enabled)
const latestSuccessText = computed(() => formatDate(status.value?.latest_success_at ?? null))
const freshnessText = computed(() => {
  const seconds = status.value?.freshness_seconds
  if (seconds == null) return copy.value.noVerified
  const minutes = Math.floor(seconds / 60)
  if (minutes < 60) return `${minutes} ${copy.value.minutesAgo}`
  const hours = Math.floor(minutes / 60)
  if (locale.value === 'tr') return `${hours} sa ${minutes % 60} dk önce`
  return `${hours}h ${minutes % 60}m ${copy.value.hoursAgo}`
})
const queueText = computed(() => {
  if (status.value?.running) return copy.value.queueRunning
  return `${status.value?.queued_requests ?? 0} ${copy.value.queueCount}`
})
const workerDetail = computed(() => `${copy.value.workerSeen}: ${formatDate(status.value?.worker_last_seen_at ?? null)}`)
const requestButtonText = computed(() => {
  if (requesting.value) return copy.value.queuing
  if (status.value?.running) return copy.value.running
  if (status.value?.queued_requests) return copy.value.queued
  if (!canRequest.value) return copy.value.unavailable
  return copy.value.backupNow
})
const failureText = computed(() => {
  if (!status.value?.latest_failure_at) return copy.value.noFailure
  const suffix = status.value.latest_failure_exit_code == null ? '' : ` (${status.value.latest_failure_exit_code})`
  return `${formatDate(status.value.latest_failure_at)}${suffix}`
})
const triggerText = computed(() => {
  if (status.value?.latest_success_trigger === 'manual') return copy.value.manual
  if (status.value?.latest_success_trigger === 'scheduled') return copy.value.scheduled
  return copy.value.unknown
})

async function loadStatus(): Promise<void> {
  try {
    const response = await api.get('/dev/backups', { _skipImpersonate: true } as any)
    status.value = response.data.data
    error.value = ''
  } catch (err: any) {
    error.value = err.response?.data?.detail ?? copy.value.loadFailed
  } finally {
    loading.value = false
  }
}

async function requestBackup(): Promise<void> {
  requesting.value = true
  try {
    await api.post('/dev/backups', undefined, { _skipImpersonate: true } as any)
    await loadStatus()
  } catch (err: any) {
    error.value = err.response?.data?.detail ?? copy.value.requestFailed
  } finally {
    requesting.value = false
  }
}

onMounted(async () => {
  await loadStatus()
  poll = setInterval(loadStatus, 15000)
})

onUnmounted(() => {
  if (poll) clearInterval(poll)
})
</script>
