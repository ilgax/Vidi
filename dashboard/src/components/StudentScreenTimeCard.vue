<template>
  <div class="card min-w-0" :aria-busy="loading" @keydown.esc="clearSelection">
    <div class="mb-4 flex items-start justify-between gap-3">
      <div>
        <h3 class="screen-time-title">{{ t('home.screen_time.title') }}</h3>
        <span v-if="usageRefreshing" class="text-xs text-slate-500" role="status">{{ t('device_detail.screen_time.refreshing') }}</span>
        <span v-if="collectionWarningKey" class="collection-warning mt-1 block text-xs font-medium text-amber-700 dark:text-amber-300" role="status">{{ t(collectionWarningKey) }}</span>
        <span v-if="periodWarning" class="period-warning mt-1 block text-xs font-medium text-amber-700 dark:text-amber-300" role="status">{{ periodWarning }}</span>
      </div>
      <span class="today-badge">{{ customRangeLabel || t(rangeLabel) }}</span>
    </div>
    <p v-if="loading && !summary" class="empty-state" role="status">{{ t('home.screen_time.loading') }}</p>
    <div v-else-if="reportingStudents" class="screen-time-content">
      <div class="screen-time-ring">
        <svg viewBox="0 0 220 220" role="group" :aria-label="$t('home.screen_time.chart_label', {duration: duration(averageMs)})">
          <circle v-if="averageMs === 0" cx="110" cy="110" r="88" fill="none" stroke="var(--line)" stroke-width="28" />
          <path v-for="segment in segments" :key="segment.id" :d="segment.path" :fill="segment.color"
            class="screen-time-segment" :class="{'is-highlighted': highlightedId === segment.id, 'is-muted': highlightedId && highlightedId !== segment.id}"
            :style="{'--offset-x': `${segment.offsetX}px`, '--offset-y': `${segment.offsetY}px`}"
            role="button" tabindex="0" :aria-label="categoryTooltip(segment)" :aria-pressed="selectedId === segment.id"
            @pointerenter="hoveredId = segment.id" @pointerleave="hoveredId = null"
            @focus="focusedId = segment.id" @blur="focusedId = null"
            @click="toggleSelection(segment.id)" @keydown.enter.prevent="toggleSelection(segment.id)" @keydown.space.prevent="toggleSelection(segment.id)">
            <title>{{ categoryTooltip(segment) }}</title>
          </path>
        </svg>
        <div class="ring-label" aria-hidden="true">
          <strong>{{ duration(highlightedCategory?.averageMs ?? averageMs) }}</strong>
          <span v-if="highlightedCategory">{{ t(`home.screen_time.categories.${highlightedCategory.id}`) }} · {{ percent(highlightedCategory.share) }}</span>
          <span v-else>{{ t('home.screen_time.average') }}</span>
        </div>
      </div>
      <ul class="screen-time-legend">
        <li v-for="category in categories" :key="category.id">
          <button type="button" class="category-button" :class="{'is-highlighted': highlightedId === category.id, 'is-selected': selectedId === category.id}"
            :disabled="category.share === 0" :aria-label="categoryTooltip(category)" :aria-pressed="selectedId === category.id" :title="categoryTooltip(category)"
            @pointerenter="hoveredId = category.share > 0 ? category.id : null" @pointerleave="hoveredId = null"
            @focus="focusedId = category.id" @blur="focusedId = null" @click="toggleSelection(category.id)">
            <span class="category-dot" :style="{background: category.color}" />
            <span>{{ t(`home.screen_time.categories.${category.id}`) }}</span>
            <strong>{{ percent(category.share) }}</strong><span class="category-duration">{{ duration(category.averageMs) }}</span>
          </button>
        </li>
      </ul>
    </div>
    <p v-else class="empty-state" role="status">{{ t(emptyKey) }}</p>
    <div v-if="selectedCategory" class="screen-time-selection">
      <span role="status">{{ t('home.screen_time.selected', {category: t(`home.screen_time.categories.${selectedCategory.id}`), duration: duration(selectedCategory.averageMs), percent: percent(selectedCategory.share)}) }}</span>
      <button type="button" class="text-action" @click="clearSelection">{{ t('home.screen_time.clear_selection') }}</button>
    </div>
    <div class="screen-time-footer">
      <p>{{ t('home.screen_time.coverage', {count: reportingStudents, total: totalStudents}) }}<span v-if="failed && reportingStudents"> {{ t('home.screen_time.partial_error') }}</span></p>
      <button type="button" class="text-action" :disabled="loading" @click="refresh">{{ t('home.screen_time.reload') }}</button>
    </div>
  </div>
</template>

<script setup lang="ts">
import {computed, onMounted, onUnmounted, ref, watch} from 'vue'
import {useI18n} from 'vue-i18n'
import api from '../api'
import {isAxiosError} from 'axios'
import type {DnsWindow} from './charts/types'
import {useWsStore} from '../stores/ws'
import {acquireRefreshResource, currentResourceKey} from '../composables/useRefreshResource'
import {monotonicNow, nextSchoolMidnight, normalizeOverviewScreenTime, overviewScreenTimeCategories, schoolLocalDay, type OverviewScreenTimeCategory, type OverviewScreenTimeResponse} from './charts/overviewScreenTime'

const props = defineProps<{window?: DnsWindow; scope?: Record<string, string | undefined>; customRangeLabel?: string}>()
const {t, locale} = useI18n()
const ws = useWsStore()

const summary = ref<OverviewScreenTimeResponse | null>(null)
const loading = ref(false)
const failed = ref(false)
const usageRefreshing = ref(false)
// Collection outcome is tracked separately from summary reads: a successful
// cached GET never proves a failed or response-lost collection succeeded.
const collectionStatus = ref<'idle' | 'observed' | 'uncertain' | 'partial'>('idle')
// True while the displayed summary belongs to a school-local period that is no
// longer current (midnight rollover not yet reconciled).
const periodStale = ref(false)

// Cancellation/generation guards stop stale responses from overwriting the
// current window or actor scope.
let disposed = false
let generation = 0
type AggregateRead = {data: OverviewScreenTimeResponse; observedCollection: boolean}
let resource: ReturnType<typeof acquireRefreshResource<AggregateRead>> | undefined
let stopSnapshot: (() => void) | undefined
let stopError: (() => void) | undefined
let stopLoading: (() => void) | undefined
let stopObserving: (() => void) | undefined
let boundaryTimer: ReturnType<typeof setTimeout> | undefined
let recoveryTimer: ReturnType<typeof setTimeout> | undefined
let observationDeadline = 0
const collectionRequestID = crypto.randomUUID()
let collectionSettled = false
let lastReadObservedCollection = false
let lastObservedPending: number | null = null
let dirtyRefresh = false
// A card may mount while the document is already hidden; initialize from the
// real state so the first visible transition consumes startup work.
let wasHidden = typeof document !== 'undefined' && document.hidden
let straddleRetry = false
let boundaryPending = false
let recoveryAttempt = 0
const boundaryRecoveryDelays = [5_000, 15_000, 30_000]
// Authenticated server-time anchor. Period boundaries and rollover scheduling
// follow server evidence plus monotonic elapsed time, never the browser clock.
let serverClock: {timezone: string; generatedMs: number; monotonicMs: number} | null = null
let summaryPeriodDay: string | null = null

const selectedWindow = computed(() => props.window ?? 'today')
const rangeLabel = computed(() => selectedWindow.value === '30d' ? 'home.analytics.range_30d' : selectedWindow.value === '7d' ? 'home.analytics.range_7d' : 'home.analytics.range_today')
const emptyKey = computed(() => failed.value ? 'home.screen_time.error' : 'home.screen_time.empty')
const collectionWarningKey = computed(() => {
  if (collectionStatus.value === 'partial') return 'home.screen_time.collection_partial'
  if (collectionStatus.value === 'uncertain') return 'home.screen_time.collection_uncertain'
  return ''
})
const periodWarning = computed(() => {
  if (!periodStale.value || !summary.value) return ''
  return t('home.screen_time.previous_period', {date: formatSchoolDate(summary.value.generated_at, summary.value.timezone)})
})
const categories = computed(() => overviewScreenTimeCategories(summary.value))
const reportingStudents = computed(() => summary.value?.coverage.reporting_students ?? 0)
const totalStudents = computed(() => summary.value?.coverage.total_students ?? 0)
const averageMs = computed(() => summary.value?.average_ms ?? 0)
const hoveredId = ref<string | null>(null)
const focusedId = ref<string | null>(null)
const selectedId = ref<string | null>(null)
const highlightedId = computed(() => [hoveredId.value, focusedId.value, selectedId.value]
  .find(id => categories.value.some(category => category.id === id && category.share > 0)))
const highlightedCategory = computed(() => categories.value.find(category => category.id === highlightedId.value))
const selectedCategory = computed(() => categories.value.find(category => category.id === selectedId.value))

function categoryTooltip(category: OverviewScreenTimeCategory) {
  return t('home.screen_time.category_tooltip', {category: t(`home.screen_time.categories.${category.id}`), duration: duration(category.averageMs), percent: percent(category.share)})
}
function toggleSelection(id: string) { selectedId.value = selectedId.value === id ? null : id }
function clearSelection() { selectedId.value = null; hoveredId.value = null; focusedId.value = null }
watch(categories, value => {
  if (!value.some(category => category.id === selectedId.value && category.share > 0)) selectedId.value = null
})
const segments = computed(() => {
  let offset = 0
  return categories.value.filter(category => category.share > 0).map(category => {
    const start = offset * Math.PI * 2 - Math.PI / 2
    const end = start + category.share * Math.PI * 2
    const middle = (start + end) / 2
    const point = (radius: number, angle: number) => `${110 + radius * Math.cos(angle)} ${110 + radius * Math.sin(angle)}`
    const large = category.share > 0.5 ? 1 : 0
    // Actual ring-sector paths keep pointer hit areas confined to their category.
    // A full ring uses two arcs per edge because a single 360-degree arc collapses.
    const path = category.share === 1
      ? 'M110 8 A102 102 0 1 1 110 212 A102 102 0 1 1 110 8 Z M110 36 A74 74 0 1 0 110 184 A74 74 0 1 0 110 36 Z'
      : `M${point(102, start)} A102 102 0 ${large} 1 ${point(102, end)} L${point(74, end)} A74 74 0 ${large} 0 ${point(74, start)} Z`
    const segment = {...category, path, offsetX: Math.cos(middle) * 5, offsetY: Math.sin(middle) * 5}
    offset += category.share
    return segment
  })
})
function duration(ms: number) {
  const minutes = Math.floor(ms / 60_000)
  return minutes >= 60 ? t('home.screen_time.hours_minutes', {hours: Math.floor(minutes / 60), minutes: minutes % 60}) : t('home.screen_time.minutes', {minutes})
}
function percent(share: number) { return new Intl.NumberFormat(locale.value, {style: 'percent', maximumFractionDigits: 0}).format(share) }
function formatSchoolDate(iso: string, timezone: string): string {
  const parsed = Date.parse(iso)
  if (!Number.isFinite(parsed)) return iso
  try {
    return new Intl.DateTimeFormat(locale.value, {dateStyle: 'medium', timeZone: timezone}).format(parsed)
  } catch {
    return new Date(parsed).toLocaleDateString(locale.value)
  }
}

// The screen_time_result stream is coalesced: at most one aggregate read in
// flight and at most one trailing read, and a continuous stream cannot postpone
// the 300 ms timer forever. While hidden, refresh reasons fold into one dirty
// flag instead of starting hidden-page reads.
function requestRefresh() {
  if (disposed) return
  if (document.hidden) dirtyRefresh = true
  resource?.refresh()
}
function stopObservation() { resource?.stopObservation(); usageRefreshing.value = false }
function ensureObservationActive() {
  if (disposed || !usageRefreshing.value) return
  const remaining = observationDeadline - monotonicNow()
  if (remaining <= 0) { stopObservation(); return }
  if (resource && !resource.observing.value) resource.observe(remaining)
}

function settleObservationFromRead(observedCollection: boolean, pendingRequests: number) {
  lastObservedPending = pendingRequests
  lastReadObservedCollection = observedCollection
  if (!collectionSettled || !observedCollection) {
    // The collection POST may still commit requests; a cached zero cannot end
    // the observation window yet.
    ensureObservationActive()
    return
  }
  if (pendingRequests === 0) { stopObservation(); return }
  ensureObservationActive()
}

// ── Authenticated server-time calendar context ────────────────────────────────
// Period boundaries use the last validated school timezone plus monotonic
// elapsed time from the accepted response's generated_at. The browser wall
// clock never decides which reporting period is current.

function estimatedServerNow(): number | null {
  if (!serverClock) return null
  return serverClock.generatedMs + (monotonicNow() - serverClock.monotonicMs)
}

function currentServerDay(): string | null {
  if (!serverClock) return null
  const estimated = estimatedServerNow()
  return estimated === null ? null : schoolLocalDay(serverClock.timezone, estimated)
}

function clearBoundaryTimer() {
  if (boundaryTimer !== undefined) { clearTimeout(boundaryTimer); boundaryTimer = undefined }
}

function clearRecoveryTimer() {
  if (recoveryTimer !== undefined) { clearTimeout(recoveryTimer); recoveryTimer = undefined }
}

function markPeriodStaleIfNeeded() {
  if (!summaryPeriodDay) return
  const day = currentServerDay()
  if (day !== null && day !== summaryPeriodDay) periodStale.value = true
}

function scheduleBoundary() {
  clearBoundaryTimer()
  if (disposed || !serverClock || props.customRangeLabel) return
  const estimated = estimatedServerNow()
  if (estimated === null) return
  const next = nextSchoolMidnight(serverClock.timezone, Math.floor(estimated))
  if (next === null) return
  boundaryTimer = setTimeout(handleBoundary, Math.max(1_000, next + 1_000 - estimated))
}

// Bounded recovery for a failed midnight reconciliation. At most one retry is
// queued; after exhaustion the stale state stays explicit and the next school
// midnight is still scheduled.
function scheduleBoundaryRecovery() {
  if (disposed || !serverClock || recoveryTimer !== undefined) return
  if (recoveryAttempt >= boundaryRecoveryDelays.length) { scheduleBoundary(); return }
  const delay = boundaryRecoveryDelays[recoveryAttempt]
  recoveryAttempt += 1
  recoveryTimer = setTimeout(() => {
    recoveryTimer = undefined
    if (disposed) return
    if (document.hidden) { dirtyRefresh = true; return }
    void readAggregate()
  }, delay)
}

function handleBoundary() {
  boundaryTimer = undefined
  if (disposed) return
  boundaryPending = true
  straddleRetry = false
  markPeriodStaleIfNeeded()
  // Keep the daily cadence independent of any single successful read.
  scheduleBoundary()
  requestRefresh()
}

function resetCalendarState() {
  clearBoundaryTimer()
  clearRecoveryTimer()
  serverClock = null
  summaryPeriodDay = null
  periodStale.value = false
  boundaryPending = false
  recoveryAttempt = 0
  straddleRetry = false
}

// A response older than the server-time estimate is never committed as the
// current period. One coalesced retry covers ambiguous latency near midnight.
function isPreviousPeriodResponse(data: OverviewScreenTimeResponse): boolean {
  if (!serverClock || serverClock.timezone !== data.timezone) return false
  const estimated = estimatedServerNow()
  if (estimated === null) return false
  const estimatedDay = schoolLocalDay(data.timezone, estimated)
  const generatedDay = schoolLocalDay(data.timezone, Date.parse(data.generated_at))
  if (estimatedDay === null || generatedDay === null) return false
  return generatedDay < estimatedDay
}

function commitSummary(data: OverviewScreenTimeResponse, observedCollection: boolean) {
  const generatedMs = Date.parse(data.generated_at)
  serverClock = {timezone: data.timezone, generatedMs, monotonicMs: monotonicNow()}
  summaryPeriodDay = schoolLocalDay(data.timezone, generatedMs)
  summary.value = data
  failed.value = false
  periodStale.value = false
  boundaryPending = false
  straddleRetry = false
  recoveryAttempt = 0
  clearRecoveryTimer()
  scheduleBoundary()
  settleObservationFromRead(observedCollection, data.pending_requests)
}

function bindAggregate() {
  stopSnapshot?.(); stopError?.(); stopLoading?.(); stopObserving?.(); resource?.release()
  const requestWindow = selectedWindow.value
  const scope = {...props.scope}
  resource = acquireRefreshResource(currentResourceKey('overview-screen-time', JSON.stringify(scope), requestWindow), {
    async read(signal) {
      const observedCollection = collectionSettled
      const response = await api.get('/teacher/overview/screen-time', {params: {window: requestWindow, ...scope}, timeout: 10_000, signal})
      const data = normalizeOverviewScreenTime(response.data?.data, requestWindow)
      if (!data) throw new Error('malformed overview summary')
      return {data, observedCollection}
    },
    // Aggregate collection has its own bounded read budget and no slow domain
    // monitoring. Keep that policy explicit now that read recovery is separate
    // from the coordinator's fast observation deadline.
    recoverWhen: () => monotonicNow() < observationDeadline && (usageRefreshing.value || summary.value === null),
    // A zero observed before acceptance commits cannot settle collection.
    pending: value => !value.observedCollection || value.data.pending_requests > 0 || isPreviousPeriodResponse(value.data),
  })
  stopSnapshot = watch(resource.snapshot, value => {
    if (!value || disposed) return
    if (isPreviousPeriodResponse(value.data)) {
      scheduleBoundary(); markPeriodStaleIfNeeded(); boundaryPending = true
      if (!straddleRetry) {straddleRetry = true; requestRefresh()}
      else {straddleRetry = false; scheduleBoundaryRecovery()}
      return
    }
    commitSummary(value.data, value.observedCollection)
  })
  stopError = watch(resource.settled, () => {
    const error = resource?.error.value
    failed.value = Boolean(error)
    if (!error || disposed) return
    if (isAxiosError(error) && [401, 403, 404].includes(error.response?.status ?? 0)) {
      summary.value = null; stopObservation(); resetCalendarState(); return
    }
    if (boundaryPending) scheduleBoundaryRecovery()
  })
  stopLoading = watch(resource.loading, value => {loading.value = value}, {immediate: true})
  stopObserving = watch(resource.observing, value => {if (!value) usageRefreshing.value = false})
  ensureObservationActive()
}
async function readAggregate(): Promise<void> {
  if (disposed) return
  if (!resource) bindAggregate()
  if (document.hidden) {dirtyRefresh = true; return}
  await resource!.readNow()
}

async function refresh() {
  await resource?.readNow(true)
}

let receiptUnconfirmed = false
let receiptReadInFlight = false
async function recoverCollectionAcceptance() {
  if (disposed || document.hidden || !receiptUnconfirmed || receiptReadInFlight) return
  receiptReadInFlight = true
  try {
    const response = await api.get('/teacher/operations/lookup', {params: {client_request_id: collectionRequestID}, timeout: 15_000})
    if (disposed) return
    const receipt = response.data?.data
    const counts = receipt?.acceptance
    if (receipt?.confirmed !== true || receipt.kind !== 'overview_collection' || !counts || !['requested', 'pending', 'failed'].every(key => Number.isSafeInteger(counts[key]) && counts[key] >= 0)) return
    receiptUnconfirmed = false
    collectionStatus.value = counts.failed > 0 ? 'partial' : 'observed'
    requestRefresh() // Does not restart the original observation deadline.
  } catch { /* A missing read is not evidence that the mutation failed. */ }
  finally {receiptReadInFlight = false}
}
async function requestCollection() {
  if (disposed) return
  usageRefreshing.value = true
  collectionSettled = false
  observationDeadline = monotonicNow() + 60_000
  ensureObservationActive()
  try {
    const response = await api.post('/teacher/overview/usage-refresh', undefined, {timeout: 15_000, headers: {'Idempotency-Key': collectionRequestID}})
    if (disposed) return
    const payload = response.data?.data
    const pending = payload?.pending
    const failedRequests = payload?.failed
    // The collection boundary is settled now. A partial collection failure is
    // reported separately from cached-read success, and zero pending alone is
    // never treated as proof that every device request succeeded.
    collectionSettled = true
    if (typeof failedRequests === 'number' && failedRequests > 0) {
      collectionStatus.value = 'partial'
    } else if (collectionStatus.value === 'idle') {
      collectionStatus.value = 'observed'
    }
    if (typeof pending === 'number' && pending === 0 && lastReadObservedCollection && lastObservedPending === 0) {
      stopObservation()
      return
    }
    ensureObservationActive()
    requestRefresh()
  } catch {
    if (disposed) return
    // The response may have been lost after committing requests. A coalesced
    // recovery read and bounded polling resolve it without another POST; the
    // uncertain state stays visible because a cached GET cannot confirm it.
    collectionSettled = true
    if (collectionStatus.value === 'idle') collectionStatus.value = 'uncertain'
    receiptUnconfirmed = true
    void recoverCollectionAcceptance()
    ensureObservationActive()
    requestRefresh()
  }
}

watch(() => [selectedWindow.value, JSON.stringify(props.scope)], () => {
  generation++
  clearSelection()
  resetCalendarState()
  bindAggregate()
  dirtyRefresh = false
  summary.value = null
  failed.value = false
  void readAggregate()
})
// Reconcile results that may have arrived while the existing socket was offline.
watch(() => ws.status, (status, previous) => {
  if (status === 'connected' && previous !== 'connected') requestRefresh()
})

function handleVisibilityChange() {
  if (document.hidden) {
    wasHidden = true
    return
  }
  if (disposed || !wasHidden) return
  wasHidden = false
  void recoverCollectionAcceptance()
  // An expired observation must stop presenting a spinner even when the
  // returning read fails or is malformed.
  if (monotonicNow() >= observationDeadline) {
    stopObservation()
  } else if (usageRefreshing.value) {
    // Resume the unfinished observation window before the returning read, so
    // its outcome (success, failure, or malformed payload) cannot strand the
    // bounded scheduler. The original deadline still bounds it, and settled
    // zero-pending collections stay settled.
    ensureObservationActive()
  }
  const deferred = dirtyRefresh
  dirtyRefresh = false
  // One reconciliation on return. Zero pending is not proof that the cached
  // summary is current, so this runs even after the observation settled or the
  // deadline passed; the original deadline is never extended. A deferred
  // hidden refresh (events, reconnect, boundary, recovery) folds into the same
  // coalesced read.
  if (deferred) { requestRefresh(); return }
  void readAggregate()
}

onMounted(() => {
  void readAggregate()
  void requestCollection()
  ws.on('screen_time_result', requestRefresh)
  ws.on('reconcile', requestRefresh); ws.on('resync_required', requestRefresh)
  document.addEventListener('visibilitychange', handleVisibilityChange)
})
onUnmounted(() => {
  disposed = true
  ws.off('screen_time_result', requestRefresh)
  document.removeEventListener('visibilitychange', handleVisibilityChange)
  ws.off('reconcile', requestRefresh); ws.off('resync_required', requestRefresh)
  stopSnapshot?.(); stopError?.(); stopLoading?.(); stopObserving?.(); resource?.release()
  clearBoundaryTimer()
  clearRecoveryTimer()
})
</script>

<style scoped>
.screen-time-title { font-family: var(--font-display); font-size: 21px; font-weight: 480; letter-spacing: -.015em; color: var(--ink); }
.today-badge { border-radius: 999px; padding: 4px 14px; font-size: 14px; color: var(--muted); background: var(--surface-subtle); white-space: nowrap; }
.screen-time-content { display: flex; align-items: center; justify-content: space-between; gap: 32px; min-height: 224px; }
.screen-time-ring { position: relative; width: 210px; flex: 0 0 210px; animation: ring-in .9s cubic-bezier(.22, .8, .24, 1) both .1s; }
.screen-time-ring svg { width: 100%; display: block; overflow: visible; }
@keyframes ring-in { from { opacity: 0; transform: rotate(-40deg) scale(.9); } to { opacity: 1; transform: none; } }
.screen-time-segment { cursor: pointer; transition: transform 300ms cubic-bezier(.22,.8,.24,1), opacity 250ms; }
.screen-time-segment.is-highlighted { transform: translate(var(--offset-x), var(--offset-y)); }
.screen-time-segment.is-muted { opacity: .35; }
.screen-time-segment:focus-visible { outline: none; stroke: var(--ink); stroke-width: 2; }
.ring-label { position: absolute; inset: 0; display: flex; align-items: center; justify-content: center; flex-direction: column; pointer-events: none; color: var(--muted); font-size: 14px; }
.ring-label strong { font-family: var(--font-display); font-size: 32px; color: var(--ink); font-weight: 450; letter-spacing: -.02em; margin-bottom: 2px; }
.screen-time-legend { flex: 1; min-width: 0; display: grid; gap: 2px; font-size: 15px; color: var(--ink-soft); }
.category-button { width: 100%; display: grid; grid-template-columns: 12px minmax(0, 1fr) 44px 66px; align-items: center; gap: 12px; text-align: left; padding: 8px 10px; border-radius: 10px; transition: background 200ms; }
.category-button.is-highlighted { background: var(--surface-subtle); color: var(--ink); }
.category-button.is-selected { box-shadow: inset 3px 0 var(--accent); }
.category-button:focus-visible { outline: 2px solid var(--accent); outline-offset: 2px; }
.category-button:disabled { cursor: default; opacity: .55; }
.screen-time-selection { display: flex; align-items: baseline; justify-content: space-between; gap: 12px; margin-top: 12px; min-height: 18px; color: var(--muted); font-size: 14px; }
.screen-time-selection button { flex-shrink: 0; }
.category-dot { width: 12px; height: 12px; border-radius: 50%; }
.screen-time-legend strong { color: var(--ink); font-weight: 600; text-align: right; font-variant-numeric: tabular-nums; }
.category-duration { text-align: right; white-space: nowrap; color: var(--muted); font-variant-numeric: tabular-nums; }
.screen-time-footer { display: flex; align-items: baseline; justify-content: space-between; gap: 16px; margin-top: 14px; font-size: 14px; color: var(--muted); }
.screen-time-footer button { flex-shrink: 0; }
.empty-state { display: grid; place-items: center; min-height: 224px; text-align: center; color: var(--muted); font-size: 15px; }
@media (max-width: 1250px) and (min-width: 1024px), (max-width: 600px) { .screen-time-content { flex-direction: column; gap: 16px; } .screen-time-legend { width: 100%; } }
@media (prefers-reduced-motion: reduce) { .screen-time-segment, .category-button { transition: none; } .screen-time-segment.is-highlighted { transform: none; } .screen-time-ring { animation: none; } }
</style>