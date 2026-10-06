<template>
  <div class="overview-page space-y-6">
    <header class="overview-hero">
      <div>
        <h2 class="overview-greeting">{{ greeting }}</h2>
        <p v-if="alertCount !== null" class="overview-status" :class="{ 'needs-attention': alertCount > 0 }" role="status">
          <span class="pulse-dot" aria-hidden="true"></span>
          <RouterLink v-if="alertCount > 0" to="/alerts">{{ $t('console.status_attention', { count: alertCount }, alertCount) }}</RouterLink>
          <span v-else>{{ $t('console.status_calm') }}</span>
        </p>
      </div>
      <div class="overview-header-actions"><RouterLink to="/students" class="btn-secondary"><UiIcon name="people" />{{ $t('console.manage_students') }}</RouterLink><RouterLink to="/tokens" class="btn-primary"><UiIcon name="plus" />{{ $t('console.enroll_device') }}</RouterLink></div>
    </header>
    <div v-if="maintenanceOn" class="rounded-xl bg-amber-50 px-5 py-3 text-sm text-amber-800 dark:bg-amber-900/30 dark:text-amber-200">
      <span class="font-semibold">{{ $t('home.maintenance.title') }} · {{ $t('home.maintenance.active') }}</span>
      <span class="ml-1">{{ $t('home.maintenance.active_desc') }}</span>
    </div>

    <div v-if="outdatedDevices.length > 0" role="status" class="rounded-xl bg-amber-50 px-5 py-3 text-sm text-amber-800 dark:bg-amber-900/30 dark:text-amber-200">
      <span class="font-semibold">{{ $t('app_update.home_notice', { count: outdatedDevices.length }, outdatedDevices.length) }}</span>
      <span class="ml-1"><template v-for="(d, index) in outdatedDevices" :key="d.id"><template v-if="index > 0">, </template><RouterLink :to="`/devices/${d.id}`" class="underline underline-offset-2">{{ studentNameForDevice(d.id) }}</RouterLink></template></span>
    </div>

    <template v-if="initialLoading">
      <div class="grid grid-cols-1 gap-4 md:grid-cols-3">
        <div v-for="i in 3" :key="i" class="space-y-3 rounded-xl border border-slate-200 bg-white p-6 dark:border-slate-800 dark:bg-slate-900">
          <div class="skeleton h-3 w-16"></div>
          <div class="skeleton h-8 w-12"></div>
        </div>
      </div>
      <div class="space-y-4 rounded-xl border border-slate-200 bg-white p-5 dark:border-slate-800 dark:bg-slate-900">
        <div class="skeleton h-4 w-32"></div>
        <div class="skeleton h-10 w-full"></div>
      </div>
    </template>

    <template v-else>
      <div class="overview-stats">
        <RouterLink to="/students" class="overview-stat"><div class="stat-label">{{ $t('home.summary.online') }}<UiIcon name="device" /></div><strong>{{ onlineDeviceCount?.toLocaleString() ?? '—' }}</strong><span class="stat-footnote stat-link"><span>{{ deviceCount === null ? '' : $t('home.summary.online_of', { count: deviceCount.toLocaleString() }) }}</span><UiIcon name="arrow" /></span></RouterLink>
        <div class="overview-stat overview-top-site"><div class="stat-label">{{ $t('home.summary.top_site') }}<UiIcon name="globe" /></div><strong class="stat-text" :title="topSite?.domain">{{ topSite?.domain ?? '—' }}</strong><span class="stat-footnote">{{ $t(dnsWindowLabel) }}<template v-if="topSite"> · {{ $t('home.summary.visits', { count: topSite.count.toLocaleString() }, topSite.count) }}</template></span></div>
        <div class="overview-stat"><div class="stat-label">{{ $t('console.dns_queries') }}<UiIcon name="globe" /></div><strong>{{ dnsTotal?.toLocaleString() ?? $t('app.not_available') }}</strong><span class="stat-footnote">{{ $t(dnsWindowLabel) }} · {{ dnsBlocked?.toLocaleString() ?? $t('app.not_available') }} {{ $t('home.analytics.blocked').toLocaleLowerCase() }}</span></div>
      </div>

      <p v-if="dataStale" role="status" class="text-xs text-amber-700 dark:text-amber-300">{{ $t('app.data_stale') }}</p>
      <p v-if="dnsIncomplete || dnsResource.error.value" role="status" class="text-xs text-amber-700 dark:text-amber-300">{{ $t('home.analytics.incomplete') }}</p>
      <div class="overview-primary-grid">
      <section class="flex flex-col overflow-hidden rounded-xl border border-slate-200 bg-white shadow-sm dark:border-slate-800 dark:bg-slate-900" :aria-busy="dnsRefreshing">
        <div class="flex flex-wrap items-start justify-between gap-4">
          <div class="min-w-0">
            <div class="flex flex-wrap items-baseline gap-x-4 gap-y-1">
              <h3>{{ $t('home.analytics.title') }}</h3>
              <span class="text-sm tabular-nums text-slate-500 dark:text-slate-400"><span class="font-semibold text-rose-600 dark:text-rose-300">{{ dnsBlocked?.toLocaleString() ?? $t('app.not_available') }}</span> {{ $t('home.analytics.blocked').toLocaleLowerCase() }}</span>
            </div>
          </div>
          <div class="inline-flex shrink-0 rounded-lg border border-slate-200 p-0.5 dark:border-slate-700" role="tablist" :aria-label="$t('home.analytics.title')">
            <button
              v-for="option in dnsWindowOptions"
              :key="option.value"
              type="button"
              role="tab"
              :aria-selected="dnsWindow === option.value"
              class="font-medium transition-all duration-300 focus:outline-none focus-visible:ring-2 focus-visible:ring-brand-500 motion-reduce:transition-none"
              :class="dnsWindow === option.value ? 'bg-white text-slate-900 shadow-sm dark:bg-slate-700 dark:text-white' : 'text-slate-500 hover:text-slate-900 dark:text-slate-400 dark:hover:text-white'"
              @click="setDnsWindow(option.value)"
            >{{ $t(option.labelKey) }}</button>
          </div>
        </div>
        <div class="flex flex-1 flex-col px-6 pb-6 pt-4">
          <DnsActivityArea
            class="flex-1"
            :activity="displayedDnsActivity"
            :active-status="dnsStatusFilter"
            :labels="activityLabels"
            :format-tick="formatActivityTick"
            :format-tooltip="formatActivityTooltip"
            @select-status="toggleStatusFilter"
          />
        </div>
      </section>

        <IncidentSummary class="overview-attention" />
      </div>

      <section class="grid min-w-0 grid-cols-1 gap-4 lg:grid-cols-2">
        <StudentScreenTimeCard :window="dnsWindow" />

        <div class="card min-w-0 top-domains-card">
          <div class="mb-3 flex flex-wrap items-baseline justify-between gap-3">
            <h3 class="card-title">{{ $t('home.analytics.top_domains') }}</h3>
            <span class="text-sm text-slate-500 dark:text-slate-400">{{ $t(dnsWindowLabel) }}</span>
          </div>
          <div v-if="topDomains.length === 0" class="rounded-lg border border-dashed border-slate-200 px-3 py-5 text-center text-xs text-slate-500 dark:border-slate-700 dark:text-slate-400">{{ $t('home.dns.empty') }}</div>
          <div v-else class="top-domains-scroll overflow-x-auto">
            <table class="top-domains-table">
              <thead>
                <tr>
                  <th scope="col" class="domain-rank"><span class="sr-only">{{ $t('home.analytics.rank') }}</span></th>
                  <th scope="col">{{ $t('home.live.domain') }}</th>
                  <th scope="col" class="numeric">{{ $t('home.analytics.visits') }}</th>
                  <th scope="col" class="numeric">{{ $t('home.analytics.blocked') }}</th>
                  <th scope="col" class="numeric">{{ $t('home.analytics.percent_total') }}</th>
                </tr>
              </thead>
              <tbody class="divide-y divide-slate-100 dark:divide-slate-800">
                <tr v-for="(domain, index) in topDomains" :key="domain.domain" class="hover:bg-slate-50 dark:hover:bg-slate-800/40">
                  <td class="domain-rank">{{ index + 1 }}</td>
                  <td class="domain-name" :title="domain.domain"><span class="domain-identity"><DomainIcon :domain="domain.domain" /><span class="truncate">{{ domain.domain }}</span></span></td>
                  <td class="numeric">{{ domain.count.toLocaleString() }}</td>
                  <td class="numeric" :class="domain.blocked_count > 0 ? 'text-rose-600 dark:text-rose-300' : 'text-slate-400 dark:text-slate-500'">{{ domain.blocked_count > 0 ? domain.blocked_count.toLocaleString() : '—' }}</td>
                  <td class="numeric domain-share"><span class="share-value">{{ topDomainPercent(domain) }}</span><span class="share-bar" aria-hidden="true"><span :style="{ width: `${(dnsQueryShare(domain.count, topDomainsTotal) * 100).toFixed(1)}%` }"></span></span></td>
                </tr>
              </tbody>
            </table>
          </div>
        </div>
      </section>

      <div class="table-wrapper flex flex-col">
        <div class="flex flex-wrap items-center justify-between gap-4 px-6 py-5">
          <div class="flex items-center gap-3">
            <h3 class="card-title">{{ $t('home.live.title') }}</h3>
            <span v-if="!dnsPaused && wsStore.status === 'connected'" class="inline-flex items-center gap-2 text-sm font-medium text-emerald-700 dark:text-emerald-300"><span class="h-2 w-2 animate-pulse rounded-full bg-emerald-500"></span> {{ $t('home.live.streaming') }}</span>
            <span v-else-if="dnsPaused" class="inline-flex items-center gap-2 text-sm font-medium text-amber-700 dark:text-amber-300"><span class="h-2 w-2 rounded-full bg-amber-500"></span> {{ $t('home.live.paused') }}</span>
            <span v-else class="text-sm text-slate-500">{{ $t('app.' + wsStore.status) }}</span>
          </div>

          <div class="flex flex-wrap items-center gap-3">
            <div class="flex rounded-full bg-slate-100 p-1 dark:bg-slate-800" role="group" :aria-label="$t('home.live.status')">
              <button
                v-for="filter in dnsFilters"
                :key="filter.value ?? 'all'"
                type="button"
                class="rounded-full px-4 py-1.5 text-sm font-medium transition-all duration-300 focus:outline-none focus-visible:ring-2 focus-visible:ring-brand-500 motion-reduce:transition-none"
                :class="dnsStatusFilter === filter.value ? 'bg-white text-slate-900 shadow-sm dark:bg-slate-700 dark:text-white' : 'text-slate-500 hover:text-slate-800 dark:text-slate-400 dark:hover:text-slate-200'"
                :aria-pressed="dnsStatusFilter === filter.value"
                @click="setStatusFilter(filter.value)"
              >{{ $t(filter.labelKey) }}</button>
            </div>

            <div class="h-5 w-px bg-slate-200 dark:bg-slate-700"></div>

            <button type="button" class="text-sm font-medium text-slate-500 transition-colors hover:text-slate-800 dark:text-slate-400 dark:hover:text-slate-200" @click="toggleDnsPause">
              {{ dnsPaused ? $t('home.live.btn_resume') : $t('home.live.btn_pause') }}
            </button>
            <button type="button" class="text-sm font-medium text-slate-500 transition-colors hover:text-slate-800 dark:text-slate-400 dark:hover:text-slate-200" @click="clearDnsLogs">{{ $t('home.live.btn_clear') }}</button>
          </div>
        </div>

        <div v-if="dnsStatusFilter" class="flex flex-wrap items-center gap-2 px-6 pb-3 text-sm">
          <span class="font-medium text-slate-500 dark:text-slate-400">{{ $t('home.analytics.active_filter') }}</span>
          <button v-if="dnsStatusFilter" type="button" class="inline-flex items-center gap-1 rounded-full bg-brand-50 px-3 py-0.5 font-medium text-brand-700 focus:outline-none focus-visible:ring-2 focus-visible:ring-brand-500 dark:bg-brand-900/40 dark:text-brand-200" @click="setStatusFilter(null)">
            {{ $t(dnsStatusFilter === 'allowed' ? 'home.analytics.allowed' : 'home.analytics.blocked') }} <span aria-hidden="true">×</span>
          </button>
          <button type="button" class="font-semibold text-slate-600 underline decoration-dotted underline-offset-2 hover:text-slate-900 dark:text-slate-300 dark:hover:text-white" @click="clearAnalyticsFilters">{{ $t('home.analytics.clear') }}</button>
        </div>

        <div class="overflow-x-auto">
          <table class="w-full min-w-[620px] text-left text-sm">
            <thead class="border-y border-slate-100 text-xs font-medium text-slate-500 dark:border-slate-800 dark:text-slate-400">
              <tr>
                <th class="w-28 px-6 py-3">{{ $t('home.live.time') }}</th>
                <th class="px-6 py-3">{{ $t('home.live.domain') }}</th>
                <th class="px-6 py-3">{{ $t('home.live.student') }}</th>
                <th class="px-6 py-3 text-right">{{ $t('home.live.status') }}</th>
              </tr>
            </thead>
            <tbody class="divide-y divide-slate-100 dark:divide-slate-800">
              <tr v-for="log in filteredPage" :key="log.id" class="live-row">
                <td class="whitespace-nowrap px-6 py-3 text-sm text-slate-500 tabular-nums dark:text-slate-400">{{ fmtTime(log.queried_at) }}</td>
                <td class="break-words px-6 py-3 text-slate-800 dark:text-slate-200"><span class="domain-identity"><DomainIcon :domain="log.domain" /><span>{{ log.domain }}</span></span></td>
                <td class="whitespace-nowrap px-6 py-3 text-slate-600 dark:text-slate-300">{{ studentNameForDevice(log.device_id) }}</td>
                <td class="whitespace-nowrap px-6 py-3 text-right">
                  <span v-if="log.blocked" class="inline-flex items-center gap-2 text-sm text-slate-500 dark:text-slate-400" :title="log.block_categories?.map(category => $t(`blocks.categories.names.${category}`)).join(', ')"><span class="h-1.5 w-1.5 rounded-full bg-red-500"></span><span class="text-red-600 dark:text-red-400">{{ $t('home.live.blocked') }}</span><template v-if="log.block_categories?.length"><span aria-hidden="true">·</span>{{ $t(`blocks.categories.names.${log.block_categories[0]}`) }}</template></span>
                  <span v-else class="inline-flex items-center gap-2 text-sm text-slate-500 dark:text-slate-400"><span class="h-1.5 w-1.5 rounded-full bg-emerald-500"></span>{{ $t('home.live.allowed') }}</span>
                </td>
              </tr>
              <tr v-if="filteredDnsLogs.length === 0">
                <td colspan="4" class="px-6 py-14 text-center text-slate-500 dark:text-slate-400">{{ liveDnsLogs.length === 0 ? $t('home.live.waiting') : $t('home.live.no_matches') }}</td>
              </tr>
            </tbody>
          </table>
        </div>

        <div v-if="filteredDnsLogs.length > DNS_PAGE" class="flex flex-wrap items-center justify-between gap-3 border-t border-slate-100 px-6 py-4 text-sm text-slate-500 dark:border-slate-800 dark:text-slate-400">
          <span class="font-medium">{{ $t('home.live.showing', { start: dnsPage * DNS_PAGE + 1, end: Math.min((dnsPage + 1) * DNS_PAGE, filteredDnsLogs.length), total: filteredDnsLogs.length }) }}</span>
          <div class="flex gap-2">
            <button type="button" class="btn-secondary" :disabled="dnsPage === 0" @click="dnsPage--">{{ $t('btn.prev') }}</button>
            <button type="button" class="btn-secondary" :disabled="(dnsPage + 1) * DNS_PAGE >= filteredDnsLogs.length" @click="dnsPage++">{{ $t('btn.next') }}</button>
          </div>
        </div>
      </div>
    </template>
  </div>
</template>

<script setup lang="ts">
import UiIcon from '../components/UiIcon.vue'
import IncidentSummary from '../components/IncidentSummary.vue'
import {computed, onUnmounted, ref, watch} from 'vue'
import {useI18n} from 'vue-i18n'
import api from '../api'
import {useIncidentCounts} from '../composables/useIncidentCounts'
import {acquireRefreshResource, currentResourceKey, useRefreshResource} from '../composables/useRefreshResource'
import {useWsStore} from '../stores/ws'
import {useAuthStore} from '../stores/auth'
import {appIsOutdated, type AppUpdateStatus} from '../teacherDevice'
import {useConfirm} from '../composables/useConfirm'
import {greetingMessage} from '../greeting'
import DnsActivityArea from '../components/charts/DnsActivityArea.vue'
import StudentScreenTimeCard from '../components/StudentScreenTimeCard.vue'
import DomainIcon from '../components/DomainIcon.vue'
import {
  applyLiveDnsLog,
  dnsQueryShare,
  DNS_LIVE_BUFFER_LIMIT,
  DNS_SEEN_ID_LIMIT,
  eventsAfterCutoff,
  filterDnsLogs,
  mergeRecentDnsLogs,
  rememberDnsLogId,
  visibleDnsActivity,
} from '../components/charts/dnsAnalytics'
import type {
  DnsActivityPoint,
  DnsBreakdownItem,
  DnsLogEntry,
  DnsStatsSnapshot,
  DnsStatusFilter,
  DnsWindow,
} from '../components/charts/types'



interface Device {
  id: string
  student_id: string
  name: string | null
  platform?: string
  udid: string
  enrollment_status: 'enrolled' | 'removed'
  management_status: 'online' | 'offline'
  dns_status: 'active' | 'silent' | 'degraded' | 'unknown'
  vpn_suspected: boolean
  app_update?: AppUpdateStatus | null
}

interface Student {
  id: string
  name: string | null
  surname: string | null
}

const DNS_PAGE = 15
const confirm = useConfirm()
const wsStore = useWsStore()
const authStore = useAuthStore()
const {t, tm, locale} = useI18n()
const isDev = computed(() => authStore.effectiveRole === 'dev')
// Re-evaluated every minute so an open tab moves from morning to evening.
const greetingNow = ref(new Date())
const greetingClock = setInterval(() => { greetingNow.value = new Date() }, 60_000)
const greeting = computed(() => {
  const user = authStore.impersonateUser ?? authStore.user
  const phrasings = (period: string) => {
    const list = tm(`console.greetings.${period}`)
    return Array.isArray(list) ? list.length : 0
  }
  const message = greetingMessage(greetingNow.value, user?.name, user?.id ?? '', phrasings)
  return t(message.key, message.params)
})

const deviceCount = ref<number | null>(null)
const outdatedDevices = ref<Device[]>([])
const onlineDeviceCount = ref<number | null>(null)
const incidentCounts = useIncidentCounts()
const alertCount = computed(() => incidentCounts.counts.value?.teacher ?? null)
const deviceMap = ref<Map<string, Device>>(new Map())
const studentMap = ref<Map<string, Student>>(new Map())
const dnsSnapshot = ref<DnsStatsSnapshot | null>(null)
const dnsWindow = ref<DnsWindow>('today')
const dnsRefreshing = ref(false)
const liveDnsLogs = ref<DnsLogEntry[]>([])
const dnsPaused = ref(false)
const pendingLogs = ref<DnsLogEntry[]>([])
const dnsStatusFilter = ref<DnsStatusFilter>(null)
const dnsPage = ref(0)
const maintenanceOn = ref(false)

const dnsWindowOptions = [
  {value: 'today' as const, labelKey: 'home.analytics.range_today'},
  {value: '7d' as const, labelKey: 'home.analytics.range_7d'},
  {value: '30d' as const, labelKey: 'home.analytics.range_30d'},
]
const dnsWindowLabel = computed(() => dnsWindowOptions.find(option => option.value === dnsWindow.value)!.labelKey)
const dnsFilters: ReadonlyArray<{value: DnsStatusFilter; labelKey: string}> = [
  {value: null, labelKey: 'home.analytics.all'},
  {value: 'allowed', labelKey: 'home.analytics.allowed'},
  {value: 'blocked', labelKey: 'home.analytics.blocked'},
]

const dnsTotal = computed(() => dnsSnapshot.value?.total ?? null)
const dnsBlocked = computed(() => dnsSnapshot.value?.blocked ?? null)
const topDomains = computed(() => (dnsSnapshot.value?.top_domains ?? []).slice(0, 4))
const topSite = computed(() => dnsSnapshot.value?.top_domains?.[0] ?? null)
const topDomainsTotal = computed(() => topDomains.value.reduce((sum, domain) => sum + domain.count, 0))
const percentFormatter = computed(() => new Intl.NumberFormat(locale.value, {style: 'percent', maximumFractionDigits: 1}))
const displayedDnsActivity = computed(() => {
  const chart = dnsSnapshot.value?.chart
  return chart ? visibleDnsActivity(chart) : []
})
const filteredDnsLogs = computed(() => filterDnsLogs(liveDnsLogs.value, dnsStatusFilter.value, null))
const filteredPage = computed(() => {
  const start = dnsPage.value * DNS_PAGE
  return filteredDnsLogs.value.slice(start, start + DNS_PAGE)
})
const activityLabels = computed(() => ({
  title: t('home.analytics.chart_label'),
  description: t('home.analytics.description'),
  chartLabel: t('home.analytics.chart_label'),
  allowed: t('home.analytics.allowed'),
  blocked: t('home.analytics.blocked'),
  empty: t('home.analytics.empty'),
}))

const seenDnsIds = new Set<number>()
const seenDnsOrder: number[] = []
const pendingDnsEvents = new Map<number, DnsLogEntry>()
const dnsIncomplete = ref(false)
let pendingDnsBytes = 0
let dnsReconciliationEpoch = 0
let homeDisposed = false
const dnsBuffer: DnsLogEntry[] = []
let dnsRaf: number | null = null
let lastFlush = performance.now()
let dnsRequestSerial = 0

function finiteNumber(value: unknown): number {
  return typeof value === 'number' && Number.isFinite(value) ? Math.max(0, value) : 0
}

function fallbackChartRange(windowName: DnsWindow): {start: string; end: string} {
  const end = new Date()
  const start = new Date(end)
  if (windowName === 'today') {
    start.setHours(0, 0, 0, 0)
  } else {
    start.setHours(0, 0, 0, 0)
    start.setDate(start.getDate() - (windowName === '30d' ? 29 : 6))
  }
  return {start: start.toISOString(), end: end.toISOString()}
}

function normalizeDnsStats(raw: unknown, windowName: DnsWindow): DnsStatsSnapshot {
  const source = (raw && typeof raw === 'object' ? raw : {}) as Record<string, any>
  if (typeof source.total !== 'number' || !Number.isFinite(source.total) || typeof source.blocked !== 'number' || !Array.isArray(source.top_domains) || source.chart?.window !== windowName || !Array.isArray(source.chart?.activity) || !Array.isArray(source.chart?.breakdown) || !Number.isFinite(Date.parse(source.chart?.generated_at))) throw new Error('Invalid DNS snapshot')
  const chart = source.chart && typeof source.chart === 'object' ? source.chart as Record<string, any> : {}
  const fallback = fallbackChartRange(windowName)
  return {
    total: finiteNumber(source.total),
    blocked: finiteNumber(source.blocked),
    top_domains: Array.isArray(source.top_domains)
      ? source.top_domains.map((domain) => ({
        domain: String(domain?.domain ?? ''),
        count: finiteNumber(domain?.count),
        blocked_count: finiteNumber(domain?.blocked_count),
      })).filter((domain) => domain.domain.length > 0)
      : [],
    chart: {
      window: chart.window === '7d' || chart.window === '30d' || chart.window === 'today' ? chart.window : windowName,
      timezone: String(chart.timezone ?? Intl.DateTimeFormat().resolvedOptions().timeZone ?? 'UTC'),
      range_start: String(chart.range_start ?? fallback.start),
      range_end: String(chart.range_end ?? fallback.end),
      generated_at: String(chart.generated_at ?? fallback.end),
      granularity: chart.granularity === 'day' ? 'day' : 'hour',
      through_log_id: typeof chart.through_log_id === 'number' ? chart.through_log_id : null,
      activity: Array.isArray(chart.activity)
        ? chart.activity.map((point): DnsActivityPoint => ({
          start: String(point?.start ?? ''),
          total: finiteNumber(point?.total),
          allowed: finiteNumber(point?.allowed),
          blocked: finiteNumber(point?.blocked),
        })).filter((point) => point.start.length > 0)
        : [],
      breakdown: Array.isArray(chart.breakdown)
        ? chart.breakdown.map((item): DnsBreakdownItem => ({
          kind: item?.kind === 'category' || item?.kind === 'manual' ? item.kind : 'other',
          ...(item?.kind === 'category' ? {category_id: item?.category_id ?? null} : {}),
          count: finiteNumber(item?.count),
        }))
        : [],
    },
  }
}

function reconcileDnsSnapshot(base: DnsStatsSnapshot): DnsStatsSnapshot {
  const cutoff = base.chart.through_log_id ?? -1
  let next = base
  for (const event of eventsAfterCutoff([...pendingDnsEvents.values()], cutoff)) {
    next = applyLiveDnsLog(next, event)
  }
  const settledCutoff = next.chart.through_log_id ?? cutoff
  for (const [id] of pendingDnsEvents) {
    if (id <= settledCutoff) pendingDnsEvents.delete(id)
  }
  pendingDnsBytes = [...pendingDnsEvents.values()].reduce((sum, event) => sum + new TextEncoder().encode(JSON.stringify(event)).byteLength, 0)
  return next
}

function isDnsLog(value: unknown): value is DnsLogEntry {
  if (!value || typeof value !== 'object') return false
  const log = value as Partial<DnsLogEntry>
  return Number.isFinite(log.id) && typeof log.device_id === 'string' && typeof log.domain === 'string' && typeof log.queried_at === 'string' && typeof log.blocked === 'boolean'
}

function flushDns() {
  if (homeDisposed) return
  if (dnsSnapshot.value && !dnsIncomplete.value) {
    let next = dnsSnapshot.value
    for (const event of eventsAfterCutoff([...pendingDnsEvents.values()], next.chart.through_log_id ?? -1)) next = applyLiveDnsLog(next, event)
    dnsSnapshot.value = next
  }
  if (dnsBuffer.length === 0) {
    dnsRaf = null
    return
  }
  if (dnsPaused.value) {
    pendingLogs.value = mergeRecentDnsLogs(pendingLogs.value, dnsBuffer, DNS_LIVE_BUFFER_LIMIT)
  } else {
    liveDnsLogs.value = mergeRecentDnsLogs(liveDnsLogs.value, dnsBuffer, DNS_LIVE_BUFFER_LIMIT)
  }
  wsStore.pendingCount = Math.max(0, wsStore.pendingCount - dnsBuffer.length)
  dnsBuffer.length = 0
  dnsRaf = null
}

function handleWsMessage(data: unknown) {
  if (homeDisposed || document.hidden || !isDnsLog(data) || !rememberDnsLogId(seenDnsIds, seenDnsOrder, data.id, DNS_SEEN_ID_LIMIT)) return

  const currentCutoff = dnsSnapshot.value?.chart.through_log_id ?? -1
  if (data.id > currentCutoff) {
    {
      pendingDnsEvents.set(data.id, data)
      pendingDnsBytes += new TextEncoder().encode(JSON.stringify(data)).byteLength
      if (pendingDnsEvents.size > 2000 || pendingDnsBytes > 1024 * 1024) {
        pendingDnsEvents.clear(); pendingDnsBytes = 0; dnsIncomplete.value = true; dnsReconciliationEpoch++
        refreshDnsAnalytics()
      }
    }
  }

  dnsBuffer.unshift(data)
  if (dnsBuffer.length > DNS_LIVE_BUFFER_LIMIT) {
    const dropped = dnsBuffer.splice(DNS_LIVE_BUFFER_LIMIT)
    wsStore.pendingCount = Math.max(0, wsStore.pendingCount - dropped.length)
  }
  if (!dnsRaf) {
    const loop = (time: number) => {
      if (time - lastFlush >= 500) {
        flushDns()
        lastFlush = time
      } else {
        dnsRaf = requestAnimationFrame(loop)
      }
    }
    dnsRaf = requestAnimationFrame(loop)
  }
}

function createDnsResource(windowName: DnsWindow) {
  return acquireRefreshResource(currentResourceKey('dns-statistics', undefined, windowName), {
    async read(signal) {
      const epoch = dnsReconciliationEpoch
      const response = await api.get('/teacher/dns-stats', {params: {window: windowName, top_n: 4}, signal})
      if (epoch !== dnsReconciliationEpoch) throw new Error('DNS snapshot predates dropped deltas')
      return normalizeDnsStats(response.data?.data, windowName)
    },
    coalesceMs: 1000,
    passiveMs: 60_000,
  })
}
let dnsResource = createDnsResource(dnsWindow.value)
let stopDnsSnapshot = watch(dnsResource.snapshot, acceptDnsSnapshot)
let stopDnsLoading = watch(dnsResource.loading, value => { dnsRefreshing.value = value })
function acceptDnsSnapshot(value: DnsStatsSnapshot | null) {
  if (homeDisposed) return
  if (!value) { dnsSnapshot.value = null; return }
  if (value.chart.window !== dnsWindow.value) return
  dnsSnapshot.value = reconcileDnsSnapshot(value); dnsIncomplete.value = false
}
function refreshDnsAnalytics() { dnsResource.refresh() }
const dnsFeedResource = acquireRefreshResource(currentResourceKey('dns-recent-feed'), {
  async read(signal) {
    const response = await api.get('/teacher/dns-logs', {params: {limit: DNS_LIVE_BUFFER_LIMIT}, signal})
    const rows = response.data?.data?.items
    if (!Array.isArray(rows) || rows.some(row => !isDnsLog(row))) throw new Error('Invalid DNS feed')
    return rows as DnsLogEntry[]
  },
  retryMs: 60_000,
})
const stopDnsFeed = watch(dnsFeedResource.snapshot, rows => {
  if (!rows) { liveDnsLogs.value = []; return }
  for (const log of rows) rememberDnsLogId(seenDnsIds, seenDnsOrder, log.id, DNS_SEEN_ID_LIMIT)
  if (dnsPaused.value) pendingLogs.value = mergeRecentDnsLogs(pendingLogs.value, rows, DNS_LIVE_BUFFER_LIMIT)
  else liveDnsLogs.value = mergeRecentDnsLogs(liveDnsLogs.value, rows, DNS_LIVE_BUFFER_LIMIT)
})
function resyncDns() {
  dnsReconciliationEpoch++; dnsIncomplete.value = true
  pendingDnsEvents.clear(); pendingDnsBytes = 0; dnsBuffer.length = 0
  dnsResource.fenceRead(); dnsFeedResource.fenceRead()
}

function setDnsWindow(windowName: DnsWindow) {
  if (dnsWindow.value === windowName) return
  dnsWindow.value = windowName
}

function setStatusFilter(filter: DnsStatusFilter) {
  dnsStatusFilter.value = filter
  dnsPage.value = 0
}

function toggleStatusFilter(filter: Exclude<DnsStatusFilter, null>) {
  setStatusFilter(dnsStatusFilter.value === filter ? null : filter)
}

function clearAnalyticsFilters() {
  dnsStatusFilter.value = null
  dnsPage.value = 0
}

function formatActivityTick(start: string): string {
  const date = new Date(start)
  if (Number.isNaN(date.getTime())) return ''
  const timeZone = dnsSnapshot.value?.chart.timezone
  return dnsWindow.value === 'today'
    ? date.toLocaleTimeString(locale.value, {hour: 'numeric', minute: '2-digit', timeZone})
    : date.toLocaleDateString(locale.value, dnsWindow.value === '30d'
      ? {month: 'short', day: 'numeric', timeZone}
      : {weekday: 'short', timeZone})
}

function formatActivityTooltip(point: DnsActivityPoint): string {
  return `${point.total.toLocaleString()} ${t('home.analytics.queries')} · ${point.allowed.toLocaleString()} ${t('home.analytics.allowed')} · ${point.blocked.toLocaleString()} ${t('home.analytics.blocked')}`
}

function topDomainPercent(domain: {count: number}): string {
  return percentFormatter.value.format(dnsQueryShare(domain.count, topDomainsTotal.value))
}

async function clearDnsLogs() {
  if (liveDnsLogs.value.length === 0) return
  if (!(await confirm.show(t('home.script.confirm_clear')))) return
  liveDnsLogs.value = []
  pendingLogs.value = []
  dnsPage.value = 0
}

function studentNameForDevice(deviceId: string): string {
  const student = studentMap.value.get(deviceMap.value.get(deviceId)?.student_id ?? '')
  if (!student) return t('home.script.none')
  if (student.name && student.surname) return `${student.name} ${student.surname}`
  return student.name ?? student.surname ?? t('home.script.none')
}

function fmtTime(iso: string): string {
  return new Date(iso).toLocaleTimeString()
}

function toggleDnsPause() {
  dnsPaused.value = !dnsPaused.value
  if (!dnsPaused.value) {
    liveDnsLogs.value = mergeRecentDnsLogs(liveDnsLogs.value, pendingLogs.value, DNS_LIVE_BUFFER_LIMIT)
    pendingLogs.value = []
  }
}

watch(dnsWindow, (windowName) => {
  dnsPage.value = 0
  dnsRequestSerial++
  pendingDnsEvents.clear(); pendingDnsBytes = 0; dnsBuffer.length = 0
  dnsIncomplete.value = true
  stopDnsSnapshot(); stopDnsLoading(); dnsResource.release()
  dnsResource = createDnsResource(windowName)
  stopDnsSnapshot = watch(dnsResource.snapshot, acceptDnsSnapshot, {immediate: true})
  stopDnsLoading = watch(dnsResource.loading, value => { dnsRefreshing.value = value })
})

wsStore.on('dns_log', handleWsMessage)
wsStore.on('dns_statistics', refreshDnsAnalytics)
wsStore.on('reconcile', resyncDns)
wsStore.on('resync_required', resyncDns)

const studentsResource = useRefreshResource(currentResourceKey('workspace-students'), {
  async read(signal) {
    const response = await api.get('/teacher/students', {signal})
    const rows = response.data?.data
    if (!Array.isArray(rows) || rows.some(row => !row || typeof row.id !== 'string')) throw new Error('Invalid student list')
    return rows as Student[]
  },
  retryMs: 60_000,
})
const devicesResource = useRefreshResource(currentResourceKey('workspace-devices'), {
  async read(signal) {
    const response = await api.get('/teacher/devices', {signal})
    const rows = response.data?.data
    if (!Array.isArray(rows) || rows.some(row => !row || typeof row.id !== 'string' || typeof row.student_id !== 'string')) throw new Error('Invalid device list')
    return rows as Device[]
  },
  retryMs: 60_000,
})
watch(studentsResource.snapshot, rows => {studentMap.value = new Map((rows ?? []).map(row => [row.id, row]))})
watch(devicesResource.snapshot, rows => {
  const enrolled = rows?.filter(row => row.enrollment_status !== 'removed') ?? null
  deviceCount.value = enrolled?.length ?? null
  onlineDeviceCount.value = enrolled?.filter(row => row.management_status === 'online').length ?? null
  deviceMap.value = new Map((rows ?? []).map(row => [row.id, row]))
  outdatedDevices.value = enrolled?.filter(row => appIsOutdated(row.app_update)) ?? []
})
// Resource loading covers both the first read and every later refresh. The
// page skeleton represents the absence of an initial result, so a resource
// with a snapshot or an initial error must keep the dashboard mounted while
// its next read is in flight.
const initialLoading = computed(() =>
  (studentsResource.snapshot.value === null && studentsResource.error.value === null) ||
  (devicesResource.snapshot.value === null && devicesResource.error.value === null),
)
if (isDev.value) {
  const maintenance = useRefreshResource(currentResourceKey('maintenance'), {
    async read(signal) {const response = await api.get('/teacher/maintenance', {signal}); const value = response.data?.data; if (typeof value?.enabled !== 'boolean') throw new Error('Invalid maintenance state'); return value.enabled as boolean},
  })
  watch(maintenance.snapshot, value => {if (value !== null) maintenanceOn.value = value})
}
// One notice for every Home read that is showing its last good value.
const dataStale = computed(() => Boolean(
  incidentCounts.error.value || dnsFeedResource.error.value || dnsFeedResource.snapshot.value && dnsFeedResource.stale.value ||
  studentsResource.error.value || devicesResource.error.value,
))
function reconcileHomeReads() {studentsResource.fenceRead(); devicesResource.fenceRead()}
wsStore.on('reconcile', reconcileHomeReads); wsStore.on('resync_required', reconcileHomeReads)

onUnmounted(() => {
  clearInterval(greetingClock)
  homeDisposed = true; dnsRequestSerial++; dnsFeedResource.release(); stopDnsFeed(); dnsResource.release(); stopDnsSnapshot(); stopDnsLoading()
  pendingDnsEvents.clear(); dnsBuffer.length = 0
  wsStore.off('reconcile', reconcileHomeReads); wsStore.off('resync_required', reconcileHomeReads)
  wsStore.off('dns_statistics', refreshDnsAnalytics)
  wsStore.off('reconcile', resyncDns)
  wsStore.off('resync_required', resyncDns)
  wsStore.off('dns_log', handleWsMessage)
  if (dnsRaf !== null) {
    cancelAnimationFrame(dnsRaf)
    dnsRaf = null
  }
})
</script>

<style scoped>
.domain-identity { display: flex; align-items: center; gap: 10px; min-width: 0; }
.top-domains-table { width: 100%; min-width: 420px; border-collapse: collapse; color: var(--muted); }
.top-domains-table th, .top-domains-table td { padding: 10px 12px; text-align: left; }
.top-domains-table th { font-size: 13px; font-weight: 500; }
.top-domains-table th { color: var(--muted); border-bottom: 1px solid var(--line); }
.top-domains-table .numeric { text-align: right; white-space: nowrap; font-variant-numeric: tabular-nums; }
.top-domains-table .domain-rank { width: 52px; }
.top-domains-table .domain-name { max-width: 240px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; color: var(--ink); font-weight: 500; }
.top-domains-table .domain-share { color: var(--ink); width: 130px; }
.top-domains-table tbody tr { transition: background .2s; }
.top-domains-table tbody td { padding-block: 14px; }
.top-domains-table .domain-rank { color: var(--muted); font-family: var(--font-display); font-size: 17px; }
.share-value { display: block; }
.share-bar { display: block; height: 4px; margin-top: 6px; margin-left: auto; width: 100%; max-width: 110px; border-radius: 4px; background: var(--surface-subtle); overflow: hidden; }
.share-bar > span { display: block; height: 100%; margin-left: auto; border-radius: 4px; background: var(--accent); opacity: .75; transform-origin: right; animation: share-grow 1s var(--ease) both .3s; }
@keyframes share-grow { from { transform: scaleX(0); } to { transform: scaleX(1); } }
.card-title { font-family: var(--font-display); font-size: 21px; font-weight: 480; letter-spacing: -.015em; color: var(--ink); }
.live-row { animation: live-in .5s var(--ease) both; }
@keyframes live-in { from { opacity: 0; background: var(--accent-soft); } to { opacity: 1; } }
@media (min-width: 1024px) {
  .top-domains-card { contain: size; display: flex; flex-direction: column; min-height: 0; }
  .top-domains-card > :first-child { flex-shrink: 0; }
  .top-domains-scroll { flex: 1; min-height: 0; overflow: auto; }
  .top-domains-table thead { position: sticky; top: 0; background: var(--surface); z-index: 1; }
}
</style>
