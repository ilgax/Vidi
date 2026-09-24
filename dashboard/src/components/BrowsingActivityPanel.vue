<template>
  <section v-if="hasScope" class="rounded-md border border-slate-200 bg-white p-4 shadow-sm dark:border-slate-800 dark:bg-slate-900">
    <div class="flex flex-wrap items-start justify-between gap-2 border-b border-slate-100 pb-3 dark:border-slate-800">
      <div>
        <h2 class="compact-heading">{{ $t('web_activity.title') }}</h2>
        <p class="mt-1 text-xs text-slate-400">{{ $t('web_activity.description') }}</p>
        <p v-if="studentId" class="mt-1 text-xs text-slate-500 dark:text-slate-400">{{ $t('web_activity.supported_android_note') }}</p>
      </div>
      <span v-if="expanded" class="text-xs text-slate-400">{{ $t('web_activity.loaded_count', { count: activities.length }) }}</span>
    </div>

    <div v-if="limitedVisibility" class="mt-3 flex items-start gap-2 rounded-md border border-amber-200 bg-amber-50 px-3 py-2 text-xs text-amber-800 dark:border-amber-800/50 dark:bg-amber-950/20 dark:text-amber-200" role="status">
      <svg xmlns="http://www.w3.org/2000/svg" class="mt-0.5 h-4 w-4 shrink-0" fill="none" viewBox="0 0 24 24" stroke="currentColor" aria-hidden="true">
        <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M12 9v3.75m0 3.75h.008M10.29 3.86l-8.1 14A2 2 0 003.92 21h16.16a2 2 0 001.73-3.14l-8.1-14a2 2 0 00-3.42 0z" />
      </svg>
      <div>
        <p class="font-semibold">{{ $t('web_activity.limited.title') }}</p>
        <p class="mt-0.5 leading-4">{{ $t('web_activity.limited.description') }}</p>
      </div>
    </div>

    <div v-if="loading" class="mt-3 space-y-2" role="status" :aria-label="$t('web_activity.loading')">
      <div v-for="item in 3" :key="item" class="rounded-md border border-slate-100 px-3 py-2.5 dark:border-slate-800">
        <div class="skeleton h-3 w-32"></div>
        <div class="mt-2 skeleton h-2.5 w-48"></div>
      </div>
    </div>

    <div v-else class="mt-3">
      <div v-if="loadError" class="flex flex-wrap items-center justify-between gap-2 rounded-md border border-rose-200 bg-rose-50 px-3 py-2 text-xs text-rose-700 dark:border-rose-800/50 dark:bg-rose-950/20 dark:text-rose-300" role="alert">
        <span>{{ $t('web_activity.error') }}</span>
        <button type="button" class="btn-secondary px-2.5 py-1 text-xs" @click="loadInitial">{{ $t('web_activity.retry') }}</button>
      </div>

      <ul v-if="activities.length" class="divide-y divide-slate-100 dark:divide-slate-800">
        <li v-for="activity in visibleActivities" :key="activity.id" class="flex gap-3 py-3 first:pt-0 last:pb-0">
          <span class="mt-0.5 flex h-7 w-7 shrink-0 items-center justify-center rounded-md border border-slate-200 text-slate-500 dark:border-slate-700 dark:text-slate-400" aria-hidden="true">
            <svg xmlns="http://www.w3.org/2000/svg" class="h-4 w-4" fill="none" viewBox="0 0 24 24" stroke="currentColor">
              <circle cx="12" cy="12" r="9" stroke-width="1.6" />
              <path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.6" d="M3 12h18M12 3c2.2 2.4 3.3 5.4 3.3 9s-1.1 6.6-3.3 9c-2.2-2.4-3.3-5.4-3.3-9S9.8 5.4 12 3z" />
            </svg>
          </span>
          <div class="min-w-0 flex-1">
            <p class="truncate font-semibold text-slate-900 dark:text-slate-100" :title="activity.site">{{ activity.site }}</p>
            <p class="mt-0.5 text-xs text-slate-500 dark:text-slate-400" :title="formatAbsolute(activity.started_at)">
              {{ $t('web_activity.visited', { time: formatRelative(activity.started_at), browser: browserLabel(activity) }) }}
            </p>
            <details v-if="isDev" class="mt-2 rounded-md border border-slate-200 px-2.5 py-2 text-xs dark:border-slate-700">
              <summary class="cursor-pointer font-semibold text-slate-500 dark:text-slate-400">{{ $t('web_activity.diagnostics.title') }}</summary>
              <dl class="mt-2 grid grid-cols-1 gap-1 text-slate-500 dark:text-slate-400 sm:grid-cols-2">
                <div><dt class="inline">{{ $t('web_activity.diagnostics.confidence') }} </dt><dd class="inline font-medium text-slate-700 dark:text-slate-300">{{ activity.confidence }}%</dd></div>
                <div><dt class="inline">{{ $t('web_activity.diagnostics.dns_queries') }} </dt><dd class="inline font-medium text-slate-700 dark:text-slate-300">{{ activity.dns_query_count }}</dd></div>
                <div class="break-all"><dt class="inline">{{ $t('web_activity.diagnostics.package') }} </dt><dd class="inline font-medium text-slate-700 dark:text-slate-300">{{ activity.foreground_package }}</dd></div>
                <div><dt class="inline">{{ $t('web_activity.diagnostics.started') }} </dt><dd class="inline font-medium text-slate-700 dark:text-slate-300">{{ formatAbsolute(activity.started_at) }}</dd></div>
                <div><dt class="inline">{{ $t('web_activity.diagnostics.last_observed') }} </dt><dd class="inline font-medium text-slate-700 dark:text-slate-300">{{ formatAbsolute(activity.last_observed_at) }}</dd></div>
              </dl>
            </details>
          </div>
        </li>
      </ul>

      <p v-else-if="!loadError" class="rounded-md border border-dashed border-slate-200 px-3 py-4 text-center text-sm italic text-slate-500 dark:border-slate-700 dark:text-slate-400">{{ $t('web_activity.empty') }}</p>

      <div v-if="loadMoreError" class="mt-3 flex flex-wrap items-center justify-between gap-2 rounded-md border border-amber-200 bg-amber-50 px-3 py-2 text-xs text-amber-800 dark:border-amber-800/50 dark:bg-amber-950/20 dark:text-amber-200" role="alert">
        <span>{{ $t('web_activity.load_more_error') }}</span>
        <button type="button" class="btn-secondary px-2.5 py-1 text-xs" :disabled="loadingMore" @click="loadMore">{{ $t('web_activity.retry') }}</button>
      </div>

      <div v-if="shouldShowControls" class="mt-3 flex flex-wrap justify-center gap-2">
        <button v-if="!expanded" type="button" class="btn-secondary px-3 py-1.5 text-xs" @click="expanded = true">{{ $t('web_activity.view_all') }}</button>
        <button v-else-if="nextCursor !== null" type="button" class="btn-secondary px-3 py-1.5 text-xs" :disabled="loadingMore" @click="loadMore">
          {{ loadingMore ? $t('web_activity.loading_more') : $t('web_activity.load_more') }}
        </button>
        <button v-if="expanded" type="button" class="px-3 py-1.5 text-xs font-semibold text-slate-500 hover:text-slate-800 dark:text-slate-400 dark:hover:text-slate-200" @click="expanded = false">{{ $t('web_activity.show_less') }}</button>
      </div>
    </div>
  </section>
</template>

<script setup lang="ts">
import {computed, onMounted, onUnmounted, ref, watch} from 'vue'
import {useI18n} from 'vue-i18n'
import api from '../api'
import {useAuthStore} from '../stores/auth'
import {useWsStore} from '../stores/ws'
import {acquireRefreshResource, currentResourceKey} from '../composables/useRefreshResource'
import {formatDeviceDateTime, formatRelativeTime, type RelativeTimeLabels} from '../deviceDetailFormatting'
import {
  browserKeyForPackage,
  browsingActivityBelongsToScope,
  browsingActivityRequestParams,
  mergeBrowsingActivities,
  normalizeBrowsingActivity,
  normalizeBrowsingActivityPage,
  upsertBrowsingActivity,
  type BrowsingActivity,
  type BrowsingActivityPage,
} from '../browsingActivity'

const props = withDefaults(defineProps<{
  deviceId?: string
  globalScope?: boolean
  groupId?: string
  deviceNames?: Record<string, string>
  studentId?: string
  deviceIds?: readonly string[]
  since?: string
  until?: string
  limitedVisibility?: boolean
}>(), {
  deviceIds: () => [],
  limitedVisibility: false,
})

const {t} = useI18n()
const auth = useAuthStore()
const wsStore = useWsStore()

const activities = ref<BrowsingActivity[]>([])
const nextCursor = ref<string | null>(null)
const loading = ref(true)
const loadingMore = ref(false)
const loadError = ref(false)
const loadMoreError = ref(false)
const expanded = ref(false)
const isDev = computed(() => auth.effectiveRole === 'dev')
const hasScope = computed(() => Boolean(props.globalScope || props.deviceId || props.studentId))
const visibleActivities = computed(() => expanded.value ? activities.value : activities.value.slice(0, 8))
const shouldShowControls = computed(() => activities.value.length > 8 || nextCursor.value !== null || expanded.value)
const relativeLabels = computed<RelativeTimeLabels>(() => ({
  justNow: t('web_activity.just_now'),
  minutesAgo: (minutes) => minutes === 1
    ? t('web_activity.minute_ago')
    : t('web_activity.minutes_ago', {minutes}),
  hoursAgo: (hours) => hours === 1
    ? t('web_activity.hour_ago')
    : t('web_activity.hours_ago', {hours}),
  daysAgo: (days) => days === 1
    ? t('web_activity.day_ago')
    : t('web_activity.days_ago', {days}),
  unavailable: t('app.not_available'),
}))

const relativeNow = ref(Date.now())
let relativeClock: ReturnType<typeof setInterval> | null = null
let resource: ReturnType<typeof acquireRefreshResource<BrowsingActivityPage>> | undefined
let stopSnapshot: (() => void) | undefined
let stopLoading: (() => void) | undefined
let stopError: (() => void) | undefined
let scopeGeneration = 0
let pageController: AbortController | undefined

function inScope(activity: BrowsingActivity): boolean {
  return (props.globalScope && !props.deviceId) || browsingActivityBelongsToScope(activity, {
    deviceId: props.deviceId,
    deviceIds: props.deviceIds,
  })
}

function scopedPage(page: BrowsingActivityPage): BrowsingActivityPage {
  return {
    items: page.items.filter(inScope),
    next_cursor: page.next_cursor,
  }
}

function bindResource() {
  scopeGeneration++; pageController?.abort()
  stopSnapshot?.(); stopLoading?.(); stopError?.(); resource?.release(); resource = undefined
  wsStore.off('browsing_activity', handleWsBrowsingActivity)
  activities.value = []; nextCursor.value = null; loadError.value = false; loadingMore.value = false
  if (!hasScope.value) { loading.value = false; return }
  const scope = {deviceId: props.deviceId, studentId: props.studentId, groupId: props.groupId, since: props.since, until: props.until}
  const descriptor = props.deviceId ? {device: props.deviceId} : props.studentId ? {student: props.studentId} : {authorized: true as const}
  wsStore.on('browsing_activity', handleWsBrowsingActivity, descriptor)
  resource = acquireRefreshResource(currentResourceKey('browsing-activities', JSON.stringify(descriptor), JSON.stringify([props.groupId, props.since, props.until])), {
    async read(signal) { return fetchPage(scope, null, signal) },
  })
  loading.value = true
  stopSnapshot = watch(resource.snapshot, page => {
    if (!page) { activities.value = []; nextCursor.value = null; return }
    const first = activities.value.length === 0
    activities.value = mergeBrowsingActivities(activities.value, page.items)
    // A newest-page recovery never moves an existing oldest-history cursor.
    if (first) nextCursor.value = page.next_cursor
  }, {immediate: true})
  stopLoading = watch(resource.loading, value => { loading.value = value && activities.value.length === 0 })
  stopError = watch(resource.error, value => { loadError.value = Boolean(value) })
}
async function fetchPage(scope: {deviceId?: string; studentId?: string; groupId?: string; since?: string; until?: string}, before: string | null, signal: AbortSignal): Promise<BrowsingActivityPage> {
  const response = await api.get('/teacher/browsing-activities', {params: {...browsingActivityRequestParams({...scope, before}), group_id: scope.groupId}, signal})
  const value = response.data?.data
  if (!value || !Array.isArray(value.items) || value.items.some((item: unknown) => !normalizeBrowsingActivity(item)) || (value.next_cursor !== null && typeof value.next_cursor !== 'string')) throw new Error('Invalid browsing activity page')
  return scopedPage(normalizeBrowsingActivityPage(value))
}
function loadInitial() { resource?.refresh() }
function refreshNewest() { resource?.fenceRead() }

async function loadMore(): Promise<void> {
  if (document.hidden || nextCursor.value === null || loadingMore.value) return
  const generation = scopeGeneration
  pageController = new AbortController()
  loadingMore.value = true
  loadMoreError.value = false
  try {
    const page = await fetchPage({deviceId: props.deviceId, studentId: props.studentId, groupId: props.groupId, since: props.since, until: props.until}, nextCursor.value, pageController.signal)
    if (generation !== scopeGeneration) return
    activities.value = mergeBrowsingActivities(activities.value, page.items)
    nextCursor.value = page.next_cursor
  } catch {
    if (generation === scopeGeneration) loadMoreError.value = true
  } finally {
    if (generation === scopeGeneration) loadingMore.value = false
  }
}

function handleWsBrowsingActivity(data: unknown): void {
  if (props.globalScope) { void refreshNewest(); return }
  const activity = normalizeBrowsingActivity(data)
  if (!activity || !inScope(activity)) return
  activities.value = upsertBrowsingActivity(activities.value, activity)
}

function formatRelative(iso: string): string {
  return formatRelativeTime(iso, relativeNow.value, relativeLabels.value)
}

function formatAbsolute(iso: string): string {
  return formatDeviceDateTime(iso)
}

function browserLabel(activity: BrowsingActivity): string {
  return t(`web_activity.browser.${browserKeyForPackage(activity.foreground_package)}`)
}

wsStore.on('reconcile', refreshNewest)
wsStore.on('resync_required', refreshNewest)
watch(() => [props.deviceId, props.studentId, props.groupId, props.globalScope, props.since, props.until], bindResource, {immediate: true})

onMounted(() => {
  relativeClock = setInterval(() => {
    relativeNow.value = Date.now()
  }, 60_000)
})

onUnmounted(() => {
  scopeGeneration++; pageController?.abort()
  stopSnapshot?.(); stopLoading?.(); stopError?.(); resource?.release()
  wsStore.off('reconcile', refreshNewest); wsStore.off('resync_required', refreshNewest)
  if (relativeClock !== null) {
    clearInterval(relativeClock)
    relativeClock = null
  }
  wsStore.off('browsing_activity', handleWsBrowsingActivity)
})
</script>
