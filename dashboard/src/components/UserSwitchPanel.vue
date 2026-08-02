<template>
  <section
    class="space-y-4 rounded-md border border-slate-200 bg-white p-5 shadow-sm dark:border-slate-800 dark:bg-slate-900"
    aria-labelledby="user-switch-panel-title"
  >
    <div class="flex flex-wrap items-start justify-between gap-3">
      <div>
        <h3 id="user-switch-panel-title" class="text-xs font-semibold uppercase tracking-wider text-slate-500 dark:text-slate-400">
          {{ $t('user_switch.title') }}
        </h3>
        <p class="mt-1 max-w-2xl text-xs leading-5 text-slate-500 dark:text-slate-400">{{ $t('user_switch.scope') }}</p>
      </div>
      <UserSwitchStatusBadge :summary="props.summary" :loading="props.loading" />
    </div>

    <div class="rounded-md border px-4 py-3 text-sm" :class="stateClass" aria-live="polite">
      <p class="font-semibold">{{ stateLabel }}</p>
      <p class="mt-1 text-xs leading-5 opacity-90">{{ stateDescription }}</p>
    </div>

    <div v-if="props.error" class="flex flex-wrap items-center justify-between gap-3 rounded-md border border-amber-200 bg-amber-50 px-4 py-3 text-sm text-amber-800 dark:border-amber-800/50 dark:bg-amber-950/20 dark:text-amber-200" role="alert">
      <span>{{ $t('user_switch.error') }}</span>
      <button type="button" class="btn-secondary px-3 py-1.5 text-xs" @click="emit('retry')">{{ $t('user_switch.retry') }}</button>
    </div>

    <dl class="grid grid-cols-2 gap-3 text-sm sm:grid-cols-3 lg:grid-cols-6">
      <div>
        <dt class="text-[10px] font-semibold uppercase tracking-wider text-slate-400">{{ $t('user_switch.fields.last_switch') }}</dt>
        <dd class="mt-1 font-medium text-slate-700 dark:text-slate-200">{{ formatDate(props.summary?.last_switch_at) }}</dd>
      </div>
      <div>
        <dt class="text-[10px] font-semibold uppercase tracking-wider text-slate-400">{{ $t('user_switch.fields.last_return') }}</dt>
        <dd class="mt-1 font-medium text-slate-700 dark:text-slate-200">{{ formatDate(props.summary?.last_return_at) }}</dd>
      </div>
      <div>
        <dt class="text-[10px] font-semibold uppercase tracking-wider text-slate-400">{{ $t('user_switch.fields.duration') }}</dt>
        <dd class="mt-1 font-medium text-slate-700 dark:text-slate-200">{{ formatDuration(latestEvent?.duration_ms ?? null) }}</dd>
      </div>
      <div>
        <dt class="text-[10px] font-semibold uppercase tracking-wider text-slate-400">{{ $t('user_switch.fields.last_report') }}</dt>
        <dd class="mt-1 font-medium text-slate-700 dark:text-slate-200">{{ formatDate(props.summary?.last_reported_at) }}</dd>
      </div>
      <div>
        <dt class="text-[10px] font-semibold uppercase tracking-wider text-slate-400">{{ $t('user_switch.fields.report_age') }}</dt>
        <dd class="mt-1 font-medium text-slate-700 dark:text-slate-200">{{ formatReportAge(props.summary?.last_reported_at) }}</dd>
      </div>
      <div>
        <dt class="text-[10px] font-semibold uppercase tracking-wider text-slate-400">{{ $t('user_switch.fields.count_30d') }}</dt>
        <dd class="mt-1 font-medium tabular-nums text-slate-700 dark:text-slate-200">{{ props.summary?.switch_count_30d ?? 0 }}</dd>
      </div>
    </dl>

    <div v-if="props.summary?.dropped_count" class="rounded-md border border-amber-200 bg-amber-50 px-4 py-3 text-xs leading-5 text-amber-800 dark:border-amber-800/50 dark:bg-amber-950/20 dark:text-amber-200" role="status">
      {{ $t('user_switch.dropped_warning', { count: props.summary.dropped_count }) }}
    </div>

    <div class="space-y-3">
      <div class="flex flex-wrap items-baseline justify-between gap-2">
        <h4 class="text-sm font-semibold text-slate-800 dark:text-slate-100">{{ $t('user_switch.recent_intervals') }}</h4>
        <span class="text-xs text-slate-500 dark:text-slate-400">{{ $t('user_switch.event_count', { count: props.summary?.events.length ?? 0 }) }}</span>
      </div>

      <p v-if="props.loading" class="text-sm italic text-slate-500 dark:text-slate-400">{{ $t('user_switch.loading') }}</p>
      <p v-else-if="!props.summary?.events.length" class="text-sm italic text-slate-500 dark:text-slate-400">{{ $t('user_switch.empty') }}</p>
      <div v-else class="overflow-x-auto rounded-md border border-slate-200 dark:border-slate-800">
        <table class="w-full min-w-[42rem] text-left text-xs">
          <thead class="border-b border-slate-200 bg-slate-50 text-[10px] uppercase tracking-wider text-slate-500 dark:border-slate-800 dark:bg-slate-800/50 dark:text-slate-400">
            <tr>
              <th class="px-4 py-2">{{ $t('user_switch.columns.id') }}</th>
              <th class="px-4 py-2">{{ $t('user_switch.columns.switched') }}</th>
              <th class="px-4 py-2">{{ $t('user_switch.columns.returned') }}</th>
              <th class="px-4 py-2">{{ $t('user_switch.columns.duration') }}</th>
              <th class="px-4 py-2">{{ $t('user_switch.columns.source') }}</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-slate-100 dark:divide-slate-800/50">
            <tr v-for="event in props.summary?.events ?? []" :key="event.client_event_id">
              <td class="max-w-48 break-all px-4 py-2 font-mono text-[10px] text-slate-500 dark:text-slate-400">{{ event.client_event_id }}</td>
              <td class="whitespace-nowrap px-4 py-2 text-slate-700 dark:text-slate-200">{{ formatDate(event.background_at) }}</td>
              <td class="whitespace-nowrap px-4 py-2 text-slate-700 dark:text-slate-200">{{ formatDate(event.returned_at) }}</td>
              <td class="whitespace-nowrap px-4 py-2 text-slate-700 dark:text-slate-200">{{ formatDuration(event.duration_ms) }}</td>
              <td class="px-4 py-2 text-slate-700 dark:text-slate-200">{{ $t(`user_switch.sources.${event.source}`) }}</td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <p class="text-xs leading-5 text-slate-500 dark:text-slate-400">{{ $t('user_switch.alert_note') }}</p>
  </section>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import UserSwitchStatusBadge from './UserSwitchStatusBadge.vue'
import { latestUserSwitchEvent, userSwitchUiState, type UserSwitchHistory } from '../userSwitches'

const props = withDefaults(defineProps<{
  summary: UserSwitchHistory | null
  loading?: boolean
  error?: boolean
}>(), {
  loading: false,
  error: false,
})

const emit = defineEmits<{ retry: [] }>()

const { t } = useI18n()
const now = ref(Date.now())
const uiState = computed(() => userSwitchUiState(props.summary))
const latestEvent = computed(() => latestUserSwitchEvent(props.summary))
const stateLabel = computed(() => t(`user_switch.states.${uiState.value}`))
const stateDescription = computed(() => t(`user_switch.descriptions.${uiState.value}`))
const stateClass = computed(() => {
  if (uiState.value === 'active') return 'border-rose-200 bg-rose-50 text-rose-800 dark:border-rose-800/50 dark:bg-rose-950/20 dark:text-rose-200'
  if (uiState.value === 'returned') return 'border-emerald-200 bg-emerald-50 text-emerald-800 dark:border-emerald-800/50 dark:bg-emerald-950/20 dark:text-emerald-200'
  return 'border-slate-200 bg-slate-50 text-slate-700 dark:border-slate-700 dark:bg-slate-800/50 dark:text-slate-200'
})

let ageTimer: ReturnType<typeof setInterval> | null = null

function formatDate(value: string | null | undefined): string {
  if (!value) return t('user_switch.not_available')
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? t('user_switch.not_available') : date.toLocaleString()
}

function formatDuration(milliseconds: number | null): string {
  if (milliseconds === null || !Number.isFinite(milliseconds)) return t('user_switch.not_available')
  const totalMinutes = Math.floor(Math.max(0, milliseconds) / 60_000)
  if (totalMinutes < 1) return t('user_switch.duration_less_than_minute')
  const hours = Math.floor(totalMinutes / 60)
  const minutes = totalMinutes % 60
  if (hours > 0) return t('user_switch.duration_hours', { hours, minutes })
  return t('user_switch.duration_minutes', { minutes })
}

function formatReportAge(value: string | null | undefined): string {
  if (!value) return t('user_switch.not_available')
  const timestamp = new Date(value).getTime()
  if (!Number.isFinite(timestamp)) return t('user_switch.not_available')
  const ageMs = Math.max(0, now.value - timestamp)
  const minutes = Math.floor(ageMs / 60_000)
  if (minutes < 1) return t('user_switch.report_age_now')
  if (minutes < 60) return t('user_switch.report_age_minutes', { minutes })
  const hours = Math.floor(minutes / 60)
  if (hours < 24) return t('user_switch.report_age_hours', { hours })
  return t('user_switch.report_age_days', { days: Math.floor(hours / 24) })
}

onMounted(() => {
  ageTimer = setInterval(() => { now.value = Date.now() }, 60_000)
})

onUnmounted(() => {
  if (ageTimer !== null) clearInterval(ageTimer)
})
</script>
