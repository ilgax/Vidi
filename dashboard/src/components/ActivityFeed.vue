<template>
  <p
    v-if="!items.length"
    class="rounded-md border border-dashed border-slate-200 p-5 text-center text-sm text-slate-500 dark:border-slate-700"
  >
    {{ t('activity.empty') }}
  </p>
  <ol v-else class="divide-y divide-slate-100 dark:divide-slate-800">
    <li
      v-for="event in items"
      :key="event.key"
      class="flex min-w-0 flex-wrap items-start justify-between gap-2 py-3"
    >
      <div class="min-w-0 flex-1">
        <p class="text-xs font-semibold text-slate-500">
          {{ t('activity.types.' + event.type) }}
        </p>
        <RouterLink
          class="block truncate text-sm font-medium text-slate-900 dark:text-slate-100 hover:underline"
          :to="eventLocation(event)"
          :title="title(event)"
          >{{ title(event) }}</RouterLink
        >
        <p v-if="!compact" class="mt-1 text-xs text-slate-500 break-words">
          <RouterLink :to="'/students/' + event.student_id">{{
            event.student_name
          }}</RouterLink>
          ·
          <RouterLink :to="'/devices/' + event.device_id">{{
            event.device_name
          }}</RouterLink>
        </p>
        <p v-if="!compact && event.reason" class="mt-1 text-xs text-slate-500">
          {{ t('activity.reasons.' + event.reason) }}
        </p>
        <p
          v-if="!compact && event.categories?.length"
          class="mt-1 text-xs text-slate-500"
        >
          {{
            event.categories
              .map((category) => t('blocks.categories.names.' + category))
              .join(', ')
          }}
        </p>
        <p
          v-if="!compact && (event.uploaded || event.downloaded)"
          class="mt-1 text-xs text-slate-500"
        >
          {{
            t('activity.traffic', {
              upload: bytes(event.uploaded),
              download: bytes(event.downloaded),
              count: event.connections,
            })
          }}
        </p>
      </div>
      <time
        :datetime="event.timestamp"
        :title="new Date(event.timestamp).toLocaleString()"
        class="shrink-0 text-xs text-slate-500"
        >{{
          compact
            ? relative(event.timestamp)
            : new Date(event.timestamp).toLocaleString()
        }}</time
      >
    </li>
  </ol>
</template>
<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { activityLocation, type ActivityEvent } from '../activityNavigation'
import { formatRelativeTime } from '../deviceDetailFormatting'
import { isMediaCategory } from '../mediaActivity'
defineProps<{ items: ActivityEvent[]; compact?: boolean }>()
const { t } = useI18n()
function eventLocation(event: ActivityEvent) {
  const at = new Date(event.timestamp)
  const day = `${at.getFullYear()}-${String(at.getMonth() + 1).padStart(2, '0')}-${String(at.getDate()).padStart(2, '0')}`
  return {
    ...(activityLocation(event.target, event.device_id) as {
      path: string
      query: Record<string, string>
    }),
    query: { device_id: event.device_id, from: day, to: day },
  }
}
const title = (e: ActivityEvent) =>
  e.type === 'device'
    ? t('activity.profile_switch')
    : [e.type === 'media' && isMediaCategory(e.subtitle) ? t(`media_activity.categories.${e.subtitle}`) : e.subtitle, e.title].filter(Boolean).join(' · ')
const bytes = (n: number) =>
  n < 1024
    ? `${n} B`
    : n < 1048576
      ? `${(n / 1024).toFixed(1)} KB`
      : `${(n / 1048576).toFixed(1)} MB`
const relative = (value: string) =>
  formatRelativeTime(value, Date.now(), {
    justNow: t('device_detail.relative.just_now'),
    minutesAgo: (n) => t('device_detail.relative.minutes', { minutes: n }),
    hoursAgo: (n) => t('device_detail.relative.hours', { hours: n }),
    daysAgo: (n) => t('device_detail.relative.days', { days: n }),
    unavailable: t('device_detail.info.none'),
  })
</script>
