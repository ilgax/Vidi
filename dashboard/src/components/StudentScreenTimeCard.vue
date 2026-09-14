<template>
  <div class="card min-w-0" :aria-busy="loading" @keydown.esc="clearSelection">
    <div class="mb-4 flex items-start justify-between gap-3">
      <div>
        <h3 class="text-sm font-semibold text-slate-900 dark:text-white">{{ t('home.screen_time.title') }}</h3>
        <p class="mt-1 text-xs text-slate-500 dark:text-slate-400">{{ t('home.screen_time.description') }}</p>
        <span v-if="usageRefreshing" class="text-xs text-slate-500" role="status">{{ t('device_detail.screen_time.refreshing') }}</span>
      </div>
      <span class="today-badge">{{ t(rangeLabel) }}</span>
    </div>
    <p v-if="loading && !reports.length" class="empty-state" role="status">{{ t('home.screen_time.loading') }}</p>
    <div v-else-if="summary.studentCount" class="screen-time-content">
      <div class="screen-time-ring">
        <svg viewBox="0 0 220 220" role="group" :aria-label="$t('home.screen_time.chart_label', {duration: duration(summary.averageMs)})">
          <circle v-if="summary.averageMs === 0" cx="110" cy="110" r="88" fill="none" stroke="var(--line)" stroke-width="28" />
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
          <strong>{{ duration(highlightedCategory?.averageMs ?? summary.averageMs) }}</strong>
          <span v-if="highlightedCategory">{{ t(`home.screen_time.categories.${highlightedCategory.id}`) }} · {{ percent(highlightedCategory.share) }}</span>
          <span v-else>{{ t('home.screen_time.average') }}</span>
        </div>
      </div>
      <ul class="screen-time-legend">
        <li v-for="category in summary.categories" :key="category.id">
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
      <button v-if="selectedCategory" type="button" class="text-xs font-semibold underline underline-offset-2" @click="clearSelection">{{ t('home.screen_time.clear_selection') }}</button>
    </div>
    <div class="screen-time-footer">
      <p>{{ t('home.screen_time.coverage', {count: summary.studentCount, total: studentIds.length}) }}<span v-if="failed && summary.studentCount"> {{ t('home.screen_time.partial_error') }}</span></p>
      <button type="button" class="text-xs font-semibold underline underline-offset-2" :disabled="loading" @click="refresh">{{ t('home.screen_time.reload') }}</button>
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
import {summarizeStudentScreenTime, type StudentScreenTimeSnapshot} from './charts/studentScreenTime'

const props = defineProps<{devices: {id: string; student_id: string; platform?: string; enrollment_status: string}[]; studentIds: string[]; timezone: string; window?: DnsWindow}>()
const {t, locale} = useI18n()
const ws = useWsStore()
const reports = ref<{deviceId: string; studentId: string; snapshot: StudentScreenTimeSnapshot}[]>([])
const loading = ref(false)
const failed = ref(false)
const usageRefreshing = ref(false)
let usagePoll: ReturnType<typeof setTimeout> | undefined
let usagePollUntil = 0
const now = ref(Date.now())
let disposed = false
let refreshAgain = false
let generation = 0
const selectedWindow = computed(() => props.window ?? 'today')
const rangeLabel = computed(() => selectedWindow.value === '30d' ? 'home.analytics.range_30d' : selectedWindow.value === '7d' ? 'home.analytics.range_7d' : 'home.analytics.range_today')
let timer: ReturnType<typeof setInterval> | undefined
const emptyKey = computed(() => failed.value ? 'home.screen_time.error' : 'home.screen_time.empty')
const summary = computed(() => summarizeStudentScreenTime(reports.value, props.timezone, now.value, selectedWindow.value))
type Category = ReturnType<typeof summarizeStudentScreenTime>['categories'][number]
const hoveredId = ref<string | null>(null)
const focusedId = ref<string | null>(null)
const selectedId = ref<string | null>(null)
const highlightedId = computed(() => [hoveredId.value, focusedId.value, selectedId.value]
  .find(id => summary.value.categories.some(category => category.id === id && category.share > 0)))
const highlightedCategory = computed(() => summary.value.categories.find(category => category.id === highlightedId.value))
const selectedCategory = computed(() => summary.value.categories.find(category => category.id === selectedId.value))
function categoryTooltip(category: Category) {
  return t('home.screen_time.category_tooltip', {category: t(`home.screen_time.categories.${category.id}`), duration: duration(category.averageMs), percent: percent(category.share)})
}
function toggleSelection(id: string) { selectedId.value = selectedId.value === id ? null : id }
function clearSelection() { selectedId.value = null; hoveredId.value = null; focusedId.value = null }
watch(summary, value => {
  if (!value.categories.some(category => category.id === selectedId.value && category.share > 0)) selectedId.value = null
})
const segments = computed(() => {
  let offset = 0
  return summary.value.categories.filter(category => category.share > 0).map(category => {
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
async function refresh() {
  if (disposed) return
  if (loading.value) { refreshAgain = true; return }
  loading.value = true
  failed.value = false
  const requestGeneration = generation
  const window = selectedWindow.value
  let readFailed = false
  const eligible = props.devices.filter(device => device.platform === 'android' && device.enrollment_status === 'enrolled' && props.studentIds.includes(device.student_id))
  const results: typeof reports.value = []
  let next = 0
  await Promise.all(Array.from({length: Math.min(4, eligible.length)}, async () => {
    while (next < eligible.length && !disposed) {
      const device = eligible[next++]!
      try {
        const response = await api.get(`/teacher/devices/${encodeURIComponent(device.id)}/screen-time`, {params: {window}, timeout: 10_000})
        const data = response.data?.data
        for (const snapshot of data?.snapshots ?? []) results.push({deviceId: device.id, studentId: device.student_id, snapshot})
      } catch (error) {
        readFailed = true
        // Preserve transient failures, but discard data when access or enrollment
        // is no longer valid (the device list may not have caught up yet).
        if (!isAxiosError(error) || ![401, 403, 404].includes(error.response?.status ?? 0)) {
          results.push(...reports.value.filter(report => report.deviceId === device.id && report.studentId === device.student_id))
        }
      }
    }
  }))
  if (disposed) return
  if (requestGeneration === generation) {
    reports.value = results
    failed.value = readFailed
    now.value = Date.now()
  }
  loading.value = false
  if (refreshAgain) { refreshAgain = false; void refresh() }
}
watch(selectedWindow, () => {
  generation++
  reports.value = []
  clearSelection()
  void refresh()
})
async function requestUsageRefresh() {
  usageRefreshing.value = true
  // Bound the fallback even when push is delayed or a device is powered off.
  usagePollUntil = Date.now() + 60_000
  try {
    const response = await api.post('/teacher/overview/usage-refresh', undefined, {timeout: 15_000})
    if (disposed) return
    if (!(response.data?.data?.pending > 0)) { usageRefreshing.value = false; return }
  } catch {
    // The response may have been lost after committing requests. Cached data
    // and the result-event subscription remain usable; polling is best effort.
  }
  if (!disposed) scheduleUsagePoll()
}
function scheduleUsagePoll() {
  if (disposed) return
  if (Date.now() >= usagePollUntil) { usageRefreshing.value = false; return }
  usagePoll = setTimeout(async () => {
    await refresh()
    scheduleUsagePoll()
  }, 5_000)
}
// Reconcile results that may have arrived while the existing socket was offline.
watch(() => ws.status, (status, previous) => {
  if (status === 'connected' && previous !== 'connected') void refresh()
})
onMounted(() => {
  void refresh()
  void requestUsageRefresh()
  ws.on('screen_time_result', refresh)
  timer = setInterval(() => { now.value = Date.now() }, 60_000)
})
onUnmounted(() => { disposed = true; ws.off('screen_time_result', refresh); clearInterval(timer); clearTimeout(usagePoll) })
</script>

<style scoped>
.today-badge { border: 1px solid var(--line); border-radius: 7px; padding: 6px 12px; font-size: 12px; color: var(--muted); }
.screen-time-content { display: flex; align-items: center; justify-content: space-between; gap: 28px; min-height: 224px; }
.screen-time-ring { position: relative; width: 220px; flex: 0 0 220px; }
.screen-time-ring svg { width: 100%; display: block; overflow: visible; }
.screen-time-segment { cursor: pointer; transition: transform 220ms cubic-bezier(.2,.8,.2,1), opacity 180ms; }
.screen-time-segment.is-highlighted { transform: translate(var(--offset-x), var(--offset-y)); }
.screen-time-segment.is-muted { opacity: .4; }
.screen-time-segment:focus-visible { outline: none; stroke: var(--ink); stroke-width: 2; }
.ring-label { position: absolute; inset: 0; display: flex; align-items: center; justify-content: center; flex-direction: column; pointer-events: none; color: var(--muted); font-size: 12px; }
.ring-label strong { font-size: 25px; color: var(--ink); font-weight: 650; letter-spacing: -1px; margin-bottom: 4px; }
.screen-time-legend { flex: 1; min-width: 0; display: grid; gap: 2px; font-size: 12px; color: var(--muted); }
.category-button { width: 100%; display: grid; grid-template-columns: 12px minmax(0, 1fr) 38px 62px; align-items: center; gap: 12px; text-align: left; padding: 8px; border-radius: 6px; transition: background 180ms; }
.category-button.is-highlighted { background: var(--surface-subtle); color: var(--ink); }
.category-button.is-selected { box-shadow: inset 2px 0 var(--accent); }
.category-button:focus-visible { outline: 2px solid var(--ink); outline-offset: 2px; }
.category-button:disabled { cursor: default; }
.screen-time-selection { display: flex; align-items: baseline; justify-content: space-between; gap: 12px; margin-top: 12px; min-height: 18px; color: var(--muted); font-size: 11px; }
.screen-time-selection button { flex-shrink: 0; }
.category-dot { width: 12px; height: 12px; border-radius: 50%; }
.screen-time-legend strong { color: var(--ink); text-align: right; font-variant-numeric: tabular-nums; }
.category-duration { text-align: right; white-space: nowrap; font-variant-numeric: tabular-nums; }
.screen-time-footer { display: flex; align-items: baseline; justify-content: space-between; gap: 16px; margin-top: 14px; font-size: 11px; color: var(--muted); }
.screen-time-footer button { flex-shrink: 0; }
.empty-state { display: grid; place-items: center; min-height: 224px; text-align: center; color: var(--muted); font-size: 12px; }
@media (max-width: 1250px) and (min-width: 1024px), (max-width: 600px) { .screen-time-content { flex-direction: column; gap: 16px; } .screen-time-legend { width: 100%; } }
@media (prefers-reduced-motion: reduce) { .screen-time-segment, .category-button { transition: none; } .screen-time-segment.is-highlighted { transform: none; } }
</style>
