<template>
  <section class="card space-y-3">
    <div class="flex flex-wrap items-center justify-between gap-2">
      <h2 class="compact-heading">{{ t('app_history.title') }}</h2>
      <div role="group" :aria-label="$t('app_history.filter')" class="segmented">
        <button
          v-for="option in filters"
          :key="option"
          type="button"
          :aria-pressed="filter === option"
          @click="filter = option"
        >
          {{ t('app_history.filters.' + option) }}
        </button>
      </div>
    </div>
    <p class="text-xs text-slate-500">
      {{ t(platform === 'ios' ? 'app_history.ios_note' : 'app_history.android_note') }}
    </p>
    <p v-if="error" role="alert" class="text-sm">
      {{ t('app_history.error') }}
      <button class="text-action" @click="load()">{{ t('btn.refresh') }}</button>
    </p>
    <div v-if="loading && !events.length" class="skeleton h-20" role="status">
      <span class="sr-only">{{ t('activity.loading') }}</span>
    </div>
    <template v-else-if="days.length">
      <div v-for="day in days" :key="day.key">
        <h3 class="compact-label mt-2">{{ formatDeviceDate(day.date, locale) }}</h3>
        <ul class="divide-y divide-slate-100 dark:divide-slate-800">
          <li
            v-for="item in day.events"
            :key="item.id"
            class="flex flex-wrap items-center justify-between gap-2 py-3 text-sm"
          >
            <div class="min-w-0">
              <p class="font-medium break-words">{{ item.name }}</p>
              <p class="break-all text-xs text-slate-500">{{ item.app_id }}</p>
            </div>
            <div class="flex flex-wrap items-center gap-2">
              <span class="text-xs text-slate-500">{{ timing(item) }}</span>
              <span :class="item.event === 'installed' ? 'badge-green' : 'badge-red'">{{
                t('app_history.events.' + item.event)
              }}</span>
            </div>
          </li>
        </ul>
      </div>
      <button
        v-if="nextBefore"
        class="btn-secondary"
        :disabled="loading"
        @click="load(nextBefore)"
      >
        {{ t('app_history.load_more') }}
      </button>
    </template>
    <p v-else-if="!error" class="py-5 text-center text-sm text-slate-500">
      {{
        lastSnapshotAt
          ? t(filter === 'all' ? 'app_history.empty' : 'app_history.empty_filtered')
          : t('app_history.not_started')
      }}
    </p>
  </section>
</template>
<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../api'
import {
  appHistoryTiming,
  groupAppHistory,
  mergeAppHistory,
  normalizeAppHistoryPage,
  type AppHistoryEvent,
  type AppHistoryFilter,
} from '../appHistory'
import { formatDeviceDate, formatDeviceDateTime, formatDeviceTime } from '../deviceDetailFormatting'

const props = defineProps<{ deviceId: string; platform: string }>()
const { t, locale } = useI18n()
const filters: AppHistoryFilter[] = ['all', 'installed', 'removed']
const filter = ref<AppHistoryFilter>('all')
const events = ref<AppHistoryEvent[]>([])
const nextBefore = ref<string | null>(null)
const lastSnapshotAt = ref<string | null>(null)
const loading = ref(true)
const error = ref(false)
const days = computed(() => groupAppHistory(events.value, filter.value))
let disposed = false

async function load(before?: string) {
  loading.value = true
  try {
    const r = await api.get(`/teacher/devices/${props.deviceId}/apps/history`, {
      params: before ? { limit: 50, before } : { limit: 50 },
    })
    if (disposed) return
    const page = normalizeAppHistoryPage(r.data?.data, r.data?.meta)
    events.value = before ? mergeAppHistory(events.value, page.events) : page.events
    nextBefore.value = page.nextBefore
    lastSnapshotAt.value = page.lastSnapshotAt
    error.value = false
  } catch {
    if (!disposed) error.value = true
  } finally {
    if (!disposed) loading.value = false
  }
}

function timing(event: AppHistoryEvent): string {
  const value = appHistoryTiming(event)
  if (value.kind === 'exact') return formatDeviceTime(value.at)
  if (value.kind === 'window')
    return t('app_history.between', {
      from: formatDeviceDateTime(value.from),
      to: formatDeviceDateTime(value.to),
    })
  return t('app_history.noticed', { at: formatDeviceTime(value.at) })
}

onMounted(() => void load())
onUnmounted(() => {
  disposed = true
})
</script>
