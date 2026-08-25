<template>
  <section class="space-y-6">
    <div class="flex flex-wrap items-start justify-between gap-4">
      <div>
        <h1 class="text-2xl font-bold text-slate-900 dark:text-slate-100">Backups</h1>
        <p class="mt-1 text-sm text-slate-500 dark:text-slate-400">
          Production backup health and manual backup requests.
        </p>
      </div>
      <button
        class="rounded-lg bg-blue-600 px-4 py-2 text-sm font-semibold text-white shadow-sm transition hover:bg-blue-700 disabled:cursor-not-allowed disabled:opacity-50"
        :disabled="requesting || status?.running"
        @click="requestBackup"
      >
        {{ requesting ? 'Queuing…' : status?.running ? 'Backup running' : 'Back up now' }}
      </button>
    </div>

    <div v-if="loading" class="rounded-xl border border-slate-200 bg-white p-6 text-sm text-slate-500 dark:border-slate-800 dark:bg-slate-900 dark:text-slate-400">
      Loading backup status…
    </div>

    <div v-else-if="error" class="rounded-xl border border-rose-200 bg-rose-50 p-5 text-sm text-rose-700 dark:border-rose-900 dark:bg-rose-950/30 dark:text-rose-300">
      {{ error }}
    </div>

    <template v-else-if="status">
      <div class="grid gap-4 md:grid-cols-3">
        <div class="rounded-xl border border-slate-200 bg-white p-5 dark:border-slate-800 dark:bg-slate-900">
          <p class="text-xs font-semibold uppercase tracking-wide text-slate-500 dark:text-slate-400">Health</p>
          <p class="mt-2 text-lg font-semibold" :class="status.healthy ? 'text-emerald-600 dark:text-emerald-400' : 'text-rose-600 dark:text-rose-400'">
            {{ status.healthy ? 'Healthy' : 'Needs attention' }}
          </p>
          <p class="mt-1 text-xs text-slate-500 dark:text-slate-400">Healthy means a verified backup succeeded within 7 hours.</p>
        </div>

        <div class="rounded-xl border border-slate-200 bg-white p-5 dark:border-slate-800 dark:bg-slate-900">
          <p class="text-xs font-semibold uppercase tracking-wide text-slate-500 dark:text-slate-400">Latest successful backup</p>
          <p class="mt-2 text-lg font-semibold text-slate-900 dark:text-slate-100">{{ latestSuccessText }}</p>
          <p class="mt-1 text-xs text-slate-500 dark:text-slate-400">{{ freshnessText }}</p>
        </div>

        <div class="rounded-xl border border-slate-200 bg-white p-5 dark:border-slate-800 dark:bg-slate-900">
          <p class="text-xs font-semibold uppercase tracking-wide text-slate-500 dark:text-slate-400">Queue</p>
          <p class="mt-2 text-lg font-semibold text-slate-900 dark:text-slate-100">
            {{ status.running ? 'Running' : `${status.queued_requests} queued` }}
          </p>
          <p class="mt-1 text-xs text-slate-500 dark:text-slate-400">Manual requests are picked up by the host worker within about a minute.</p>
        </div>
      </div>

      <div class="rounded-xl border border-slate-200 bg-white p-5 dark:border-slate-800 dark:bg-slate-900">
        <div class="flex items-center justify-between gap-4">
          <h2 class="font-semibold text-slate-900 dark:text-slate-100">Latest state</h2>
          <button class="text-sm font-medium text-blue-600 hover:text-blue-700 dark:text-blue-400" @click="loadStatus">Refresh</button>
        </div>
        <dl class="mt-4 grid gap-4 sm:grid-cols-2">
          <div>
            <dt class="text-xs uppercase tracking-wide text-slate-500 dark:text-slate-400">Event</dt>
            <dd class="mt-1 text-sm font-medium text-slate-800 dark:text-slate-200">{{ formatEvent(status.latest_event) }}</dd>
          </div>
          <div>
            <dt class="text-xs uppercase tracking-wide text-slate-500 dark:text-slate-400">Event time</dt>
            <dd class="mt-1 text-sm font-medium text-slate-800 dark:text-slate-200">{{ formatDate(status.latest_event_at) }}</dd>
          </div>
          <div class="sm:col-span-2">
            <dt class="text-xs uppercase tracking-wide text-slate-500 dark:text-slate-400">Latest snapshot</dt>
            <dd class="mt-1 break-all font-mono text-xs text-slate-700 dark:text-slate-300">{{ status.latest_snapshot_key || 'No successful snapshot recorded yet' }}</dd>
          </div>
        </dl>
      </div>
    </template>
  </section>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import api from '../api'

type BackupStatus = {
  healthy: boolean
  latest_success_at: string | null
  latest_snapshot_key: string | null
  latest_event: string | null
  latest_event_at: string | null
  queued_requests: number
  running: boolean
  freshness_seconds: number | null
}

const status = ref<BackupStatus | null>(null)
const loading = ref(true)
const requesting = ref(false)
const error = ref('')
let poll: ReturnType<typeof setInterval> | null = null

function formatDate(value: string | null): string {
  if (!value) return 'Never'
  return new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'short' }).format(new Date(value))
}

function formatEvent(value: string | null): string {
  if (!value) return 'No backup events yet'
  return value.replace('backup.', '').replaceAll('_', ' ')
}

const latestSuccessText = computed(() => formatDate(status.value?.latest_success_at ?? null))
const freshnessText = computed(() => {
  const seconds = status.value?.freshness_seconds
  if (seconds == null) return 'No verified production backup has completed.'
  const minutes = Math.floor(seconds / 60)
  if (minutes < 60) return `${minutes} min ago`
  const hours = Math.floor(minutes / 60)
  return `${hours}h ${minutes % 60}m ago`
})

async function loadStatus(): Promise<void> {
  try {
    const response = await api.get('/dev/backups')
    status.value = response.data.data
    error.value = ''
  } catch (err: any) {
    error.value = err.response?.data?.detail ?? 'Could not load backup status.'
  } finally {
    loading.value = false
  }
}

async function requestBackup(): Promise<void> {
  requesting.value = true
  try {
    await api.post('/dev/backups')
    await loadStatus()
  } catch (err: any) {
    error.value = err.response?.data?.detail ?? 'Could not queue backup.'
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
