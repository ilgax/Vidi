<template>
  <section v-if="hasScope" class="rounded-md border border-slate-200 bg-white p-4 shadow-sm dark:border-slate-800 dark:bg-slate-900">
    <div class="flex flex-wrap items-start justify-between gap-2 border-b border-slate-100 pb-3 dark:border-slate-800">
      <div>
        <h2 class="compact-heading">{{ $t('media_activity.title') }}</h2>
      </div>
      <span v-if="expanded" class="text-xs text-slate-400">{{ $t('media_activity.loaded_count', { count: activities.length }) }}</span>
    </div>

    <div v-if="!loading && mediaChartItems.length" class="media-chart mt-3">
      <ScreenTimePie
        :items="mediaChartItems"
        :labels="mediaChartLabels"
        :selected-id="selectedAppId"
        :format-duration="fmtPlayed"
        @select="selectApp"
      />
      <div class="mt-3 flex flex-wrap items-center justify-between gap-2 border-t border-slate-200 pt-2 text-xs dark:border-slate-700">
        <p aria-live="polite" class="min-w-0 break-words font-medium text-slate-600 dark:text-slate-300">
          {{ selectedChartItem ? selectedChartItem.label : $t('media_activity.all_apps') }}
        </p>
        <button v-if="selectedChartItem" type="button" class="text-action text-xs" @click="selectedAppId = null">{{ $t('media_activity.show_all_apps') }}</button>
      </div>
    </div>

    <div v-if="loading" class="mt-3 space-y-2" role="status" :aria-label="$t('media_activity.loading')">
      <div v-for="item in 3" :key="item" class="rounded-md border border-slate-100 px-3 py-2.5 dark:border-slate-800">
        <div class="skeleton h-3 w-32"></div>
        <div class="mt-2 skeleton h-2.5 w-48"></div>
      </div>
    </div>

    <div v-else class="mt-3">
      <div v-if="loadError" class="flex flex-wrap items-center justify-between gap-2 rounded-md border border-rose-200 bg-rose-50 px-3 py-2 text-xs text-rose-700 dark:border-rose-800/50 dark:bg-rose-950/20 dark:text-rose-300" role="alert">
        <span>{{ $t('media_activity.error') }}</span>
        <button type="button" class="btn-secondary px-2.5 py-1 text-xs" @click="reload">{{ $t('media_activity.retry') }}</button>
      </div>

      <ul v-if="activities.length" class="divide-y divide-slate-100 dark:divide-slate-800">
        <li v-for="activity in visibleActivities" :key="activity.id" class="media-entry flex gap-3 py-3 first:pt-0 last:pb-0" :class="activity.artwork_sha256 ? 'flex-col sm:flex-row' : ''">
          <!-- Artwork (dev only) is shown at video-thumbnail size: full width on phones, beside the details on larger screens. -->
          <MediaActivityImage :device-id="activity.device_id" :artwork-sha256="activity.artwork_sha256" :app-icon-sha256="activity.app_icon_sha256" :wide="!!activity.artwork_sha256" />
          <div class="min-w-0 flex-1">
            <p class="truncate text-xs text-slate-500 dark:text-slate-400" :title="formatAbsolute(activity.last_ended_at)">
              {{ $t('media_activity.entry_range', { range: rangeLabel(activity), app: activity.app_name || activity.package_name }) }}
            </p>
            <p class="truncate font-semibold text-slate-900 dark:text-slate-100" :title="activity.title ?? undefined">{{ activity.title ?? categoryName(activity) }}</p>
            <p v-if="secondaryLine(activity)" class="mt-0.5 truncate text-xs text-slate-500 dark:text-slate-400">{{ secondaryLine(activity) }}</p>
            <p v-if="categoryLine(activity)" class="media-category mt-0.5 truncate text-xs" :class="confident(activity) ? 'text-slate-600 dark:text-slate-300' : 'text-amber-700 dark:text-amber-400'">{{ categoryLine(activity) }}</p>
            <RouterLink v-if="globalScope && deviceStudents?.[activity.device_id]?.name" class="text-action text-xs" :to="'/students/' + deviceStudents[activity.device_id]!.id">{{ deviceStudents[activity.device_id]!.name }}</RouterLink>
            <p class="mt-0.5 text-xs text-slate-400">{{ $t('media_activity.played', { duration: fmtPlayed(activity.playing_ms) }) }}</p>
          </div>
        </li>
      </ul>

      <p v-else-if="!loadError" class="rounded-md border border-dashed border-slate-200 px-3 py-4 text-center text-sm text-slate-500 dark:border-slate-700 dark:text-slate-400">{{ $t('media_activity.empty') }}</p>

      <div v-if="loadMoreError" class="mt-3 flex flex-wrap items-center justify-between gap-2 rounded-md border border-amber-200 bg-amber-50 px-3 py-2 text-xs text-amber-800 dark:border-amber-800/50 dark:bg-amber-950/20 dark:text-amber-200" role="alert">
        <span>{{ $t('media_activity.load_more_error') }}</span>
        <button type="button" class="btn-secondary px-2.5 py-1 text-xs" :disabled="loadingMore" @click="loadMore">{{ $t('media_activity.retry') }}</button>
      </div>

      <div v-if="shouldShowControls" class="mt-3 flex flex-wrap justify-center gap-2">
        <button v-if="!expanded" type="button" class="btn-secondary px-3 py-1.5 text-xs" @click="expanded = true">{{ $t('media_activity.view_all') }}</button>
        <button v-else-if="nextCursor !== null" type="button" class="btn-secondary px-3 py-1.5 text-xs" :disabled="loadingMore" @click="loadMore">
          {{ loadingMore ? $t('media_activity.loading_more') : $t('media_activity.load_more') }}
        </button>
        <button v-if="expanded" type="button" class="px-3 py-1.5 text-xs font-semibold text-slate-500 hover:text-slate-800 dark:text-slate-400 dark:hover:text-slate-200" @click="expanded = false">{{ $t('media_activity.show_less') }}</button>
      </div>
    </div>
  </section>
</template>

<script setup lang="ts">
import {computed, onMounted, ref, watch} from 'vue'
import {useI18n} from 'vue-i18n'
import api from '../api'
import MediaActivityImage from './MediaActivityImage.vue'
import ScreenTimePie from './charts/ScreenTimePie.vue'
import {buildScreenTimeChartItems} from './charts/screenTimeChartMath'
import {formatDeviceDateTime, formatDeviceShortDate, formatDeviceTime} from '../deviceDetailFormatting'
import {
  MEDIA_CATEGORY_CONFIDENT,
  mediaActivityBelongsToScope,
  mediaAppChartEntries,
  mediaActivityRequestParams,
  mediaDurationParts,
  mediaRangeNeedsDate,
  mergeMediaActivities,
  normalizeMediaActivityPage,
  type MediaActivity,
  type MediaActivityPage,
  type MediaActivitySummary,
} from '../mediaActivity'

const props = withDefaults(defineProps<{
  globalScope?: boolean
  groupId?: string
  /** Student per device; media rows name the student, never the device. */
  deviceStudents?: Record<string, {id: string; name: string}>
  studentId?: string
  deviceId?: string
  deviceIds?: readonly string[]
  since?: string
  until?: string
}>(), {
  deviceIds: () => [],
})

const {t} = useI18n()

const activities = ref<MediaActivity[]>([])
const summary = ref<MediaActivitySummary>({total_playing_ms: 0, apps: []})
const nextCursor = ref<string | null>(null)
const loading = ref(true)
const loadingMore = ref(false)
const loadError = ref(false)
const loadMoreError = ref(false)
const expanded = ref(false)

const hasScope = computed(() => Boolean(props.globalScope || props.deviceId || props.studentId))
const selectedAppId = ref<string | null>(null)
// Per-app time as the screen-time donut; the readout total sums the apps.
const mediaChartItems = computed(() => buildScreenTimeChartItems(
  mediaAppChartEntries(summary.value.apps),
  summary.value.total_playing_ms,
  t('media_activity.other_apps'),
).filter(item => item.durationMs > 0))
const mediaChartLabels = computed(() => ({
  title: t('media_activity.chart_label'),
  description: t('media_activity.chart_description'),
  empty: t('media_activity.empty'),
  total: t('media_activity.total_label'),
}))
const selectedChartItem = computed(() => mediaChartItems.value.find(item => item.id === selectedAppId.value) ?? null)
const filteredActivities = computed(() => {
  const packages = selectedChartItem.value && new Set(selectedChartItem.value.entries.map(entry => entry.package_name))
  return packages ? activities.value.filter(activity => packages.has(activity.package_name)) : activities.value
})
const visibleActivities = computed(() => expanded.value ? filteredActivities.value : filteredActivities.value.slice(0, 8))
const shouldShowControls = computed(() => filteredActivities.value.length > 8 || nextCursor.value !== null || expanded.value)

function selectApp(id: string): void {
  selectedAppId.value = selectedAppId.value === id ? null : id
}

function inScope(activity: MediaActivity): boolean {
  return (props.globalScope && !props.deviceId) || mediaActivityBelongsToScope(activity, {
    deviceId: props.deviceId,
    deviceIds: props.deviceIds,
  })
}

async function fetchPage(before: string | null = null): Promise<MediaActivityPage> {
  const response = await api.get('/teacher/media-activities', {
    params: {student_id: props.studentId, group_id: props.groupId, ...mediaActivityRequestParams({
      deviceId: props.deviceId,
      studentId: props.studentId,
      since: props.since,
      until: props.until,
      before,
    })},
  })
  const page = normalizeMediaActivityPage(response.data?.data)
  return {
    items: page.items.filter(inScope),
    next_cursor: page.next_cursor,
    summary: page.summary,
  }
}

async function reload(): Promise<void> {
  if (!hasScope.value) return
  loading.value = true
  loadError.value = false
  loadMoreError.value = false
  expanded.value = false
  try {
    const page = await fetchPage()
    activities.value = page.items
    summary.value = page.summary
    nextCursor.value = page.next_cursor
  } catch {
    loadError.value = true
  } finally {
    loading.value = false
  }
}

async function loadMore(): Promise<void> {
  if (nextCursor.value === null || loadingMore.value) return
  loadingMore.value = true
  loadMoreError.value = false
  try {
    const page = await fetchPage(nextCursor.value)
    activities.value = mergeMediaActivities(activities.value, page.items)
    nextCursor.value = page.next_cursor
  } catch {
    loadMoreError.value = true
  } finally {
    loadingMore.value = false
  }
}

function rangeLabel(activity: MediaActivity): string {
  const start = formatDeviceTime(activity.first_started_at)
  const end = formatDeviceTime(activity.last_ended_at)
  if (mediaRangeNeedsDate(activity.first_started_at)) {
    return `${formatDeviceShortDate(activity.first_started_at)} ${start}–${end}`
  }
  return `${start}–${end}`
}

function secondaryLine(activity: MediaActivity): string | null {
  const parts = [activity.creator, activity.subtitle].filter((part): part is string => Boolean(part))
  return parts.length > 0 ? parts.join(' · ') : null
}

function categoryName(activity: MediaActivity): string {
  return activity.category ? t(`media_activity.categories.${activity.category}`) : t('media_activity.uncategorized')
}

/** Categories tagged by app (music, other) carry no confidence and are certain. */
function confident(activity: MediaActivity): boolean {
  return activity.category_confidence == null || activity.category_confidence >= MEDIA_CATEGORY_CONFIDENT
}

/** With a title (dev view) the line names the category; otherwise the title line already does. */
function categoryLine(activity: MediaActivity): string | null {
  if (!activity.category) return null
  if (activity.category_confidence == null) return activity.title ? categoryName(activity) : null
  const confidence = t('media_activity.confidence', {value: activity.category_confidence})
  const label = confident(activity) ? confidence : t('media_activity.uncertain', {confidence})
  return activity.title ? `${categoryName(activity)} · ${label}` : label
}

function fmtPlayed(milliseconds: number): string {
  const {hours, minutes, seconds} = mediaDurationParts(milliseconds)
  if (hours > 0) return t('media_activity.duration_hours', {hours, minutes})
  if (minutes > 0) return t('media_activity.duration_minutes', {minutes, seconds})
  return t('media_activity.duration_seconds', {seconds})
}

function formatAbsolute(iso: string): string {
  return formatDeviceDateTime(iso)
}

watch(() => [props.since, props.until], () => {
  void reload()
})

onMounted(() => {
  void reload()
})
</script>