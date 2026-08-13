<template>
  <div class="space-y-6">
    <div class="flex flex-wrap items-center justify-between gap-4">
      <h2 class="text-xl font-semibold text-slate-900 dark:text-white">{{ $t('home.title') }}</h2>

      <div v-if="isDev" class="flex items-center gap-3 text-xs">
        <span class="font-medium text-slate-600 dark:text-slate-400">{{ $t('home.maintenance.title') }}</span>
        <span :class="maintenanceOn ? 'text-amber-700 dark:text-amber-300' : 'text-slate-500 dark:text-slate-400'">
          {{ maintenanceOn ? $t('home.maintenance.status_on') : $t('home.maintenance.status_off') }}
        </span>
        <button
          @click="toggleMaintenance"
          :disabled="maintenanceLoading"
          type="button"
          role="switch"
          :aria-checked="maintenanceOn"
          :aria-label="$t('home.maintenance.title')"
          class="relative inline-flex h-6 w-11 shrink-0 cursor-pointer rounded-full border border-slate-300 p-0.5 transition-colors duration-200 ease-in-out focus:outline-none focus-visible:ring-2 focus-visible:ring-blue-500 focus-visible:ring-offset-2 disabled:cursor-not-allowed disabled:opacity-50 dark:border-slate-600 motion-reduce:transition-none"
          :class="maintenanceOn ? 'bg-amber-500' : 'bg-slate-200 dark:bg-slate-700'"
        >
          <span
            aria-hidden="true"
            class="pointer-events-none inline-block h-4 w-4 rounded-full bg-white ring-0 transition duration-200 ease-in-out"
            :class="maintenanceOn ? 'translate-x-5' : 'translate-x-0 dark:bg-slate-200'"
          ></span>
        </button>
      </div>
    </div>

    <div v-if="maintenanceOn" class="border-l-2 border-amber-500 px-3 py-2 text-xs text-amber-700 dark:text-amber-300">
      <span class="font-semibold">{{ $t('home.maintenance.title') }} · {{ $t('home.maintenance.active') }}</span>
      <span class="ml-1">{{ $t('home.maintenance.active_desc') }}</span>
    </div>

    <template v-if="loading">
      <div class="grid grid-cols-1 gap-4 md:grid-cols-3">
        <div v-for="i in 3" :key="i" class="space-y-3 rounded-xl border border-slate-200 bg-white p-4 dark:border-slate-800 dark:bg-slate-900">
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
      <div class="grid grid-cols-1 gap-4 md:grid-cols-3">
        <div class="card min-w-0 p-4">
          <div class="mb-1 text-xs font-medium text-slate-500 dark:text-slate-400">{{ $t('home.summary.students') }}</div>
          <div class="text-2xl font-semibold tabular-nums text-slate-900 dark:text-white">{{ studentCount }}</div>
        </div>
        <div class="card min-w-0 p-4">
          <div class="mb-1 text-xs font-medium text-slate-500 dark:text-slate-400">{{ $t('home.summary.devices') }}</div>
          <div class="text-2xl font-semibold tabular-nums text-slate-900 dark:text-white">{{ deviceCount }}</div>
        </div>
        <div class="card min-w-0 p-4">
          <div class="mb-1 flex items-center gap-2 text-xs font-medium text-slate-500 dark:text-slate-400">
            <span class="h-2 w-2 rounded-full" :class="alertCount > 0 ? 'bg-rose-500' : 'bg-slate-300 dark:bg-slate-600'" aria-hidden="true"></span>
            {{ $t('home.summary.alerts') }}
          </div>
          <div class="text-2xl font-semibold tabular-nums" :class="alertCount > 0 ? 'text-rose-600 dark:text-rose-400' : 'text-slate-900 dark:text-white'">{{ alertCount }}</div>
        </div>
      </div>

      <section class="overflow-hidden rounded-xl border border-slate-200 bg-white shadow-sm dark:border-slate-800 dark:bg-slate-900" :aria-busy="dnsRefreshing">
        <div class="flex flex-wrap items-start justify-between gap-4 border-b border-slate-200 px-5 py-4 dark:border-slate-800">
          <div class="min-w-0">
            <div class="flex flex-wrap items-baseline gap-x-4 gap-y-1">
              <h3 class="text-base font-semibold text-slate-900 dark:text-white">{{ $t('home.analytics.title') }}</h3>
              <span class="text-xs tabular-nums text-slate-500 dark:text-slate-400"><span class="font-semibold text-slate-900 dark:text-slate-100">{{ dnsTotal.toLocaleString() }}</span> {{ $t('home.analytics.queries') }}</span>
              <span class="text-xs tabular-nums text-slate-500 dark:text-slate-400"><span class="font-semibold text-rose-600 dark:text-rose-400">{{ dnsBlocked.toLocaleString() }}</span> {{ $t('home.analytics.blocked') }}</span>
            </div>
            <p class="mt-1 max-w-2xl text-xs leading-5 text-slate-500 dark:text-slate-400">{{ $t('home.analytics.description') }}</p>
          </div>
          <div class="inline-flex shrink-0 rounded-lg border border-slate-200 p-0.5 dark:border-slate-700" role="tablist" :aria-label="$t('home.analytics.title')">
            <button
              v-for="option in dnsWindowOptions"
              :key="option.value"
              type="button"
              role="tab"
              :aria-selected="dnsWindow === option.value"
              class="rounded-md px-3 py-1.5 text-xs font-semibold transition-colors focus:outline-none focus-visible:ring-2 focus-visible:ring-blue-500 focus-visible:ring-offset-2 dark:focus-visible:ring-offset-slate-900 motion-reduce:transition-none"
              :class="dnsWindow === option.value ? 'bg-slate-900 text-white dark:bg-white dark:text-slate-900' : 'text-slate-500 hover:bg-slate-100 hover:text-slate-900 dark:text-slate-400 dark:hover:bg-slate-800 dark:hover:text-white'"
              @click="setDnsWindow(option.value)"
            >{{ $t(option.labelKey) }}</button>
          </div>
        </div>
        <div class="px-5 pb-5 pt-4">
          <DnsActivityArea
            :activity="displayedDnsActivity"
            :active-status="dnsStatusFilter"
            :labels="activityLabels"
            :format-tick="formatActivityTick"
            :format-tooltip="formatActivityTooltip"
            @select-status="toggleStatusFilter"
          />
        </div>
      </section>

      <section class="grid min-w-0 grid-cols-1 gap-4 lg:grid-cols-2">
        <div class="card min-w-0">
          <div class="mb-4 flex items-center justify-between gap-3">
            <div>
              <h3 class="text-sm font-semibold text-slate-900 dark:text-white">{{ $t('home.analytics.breakdown') }}</h3>
              <p class="mt-1 text-xs text-slate-500 dark:text-slate-400">{{ $t('home.analytics.breakdown_description') }}</p>
            </div>
            <span class="text-xs font-medium tabular-nums text-slate-500 dark:text-slate-400">{{ dnsBlocked.toLocaleString() }}</span>
          </div>
          <DnsBreakdownBarList
            :breakdown="dnsSnapshot?.chart.breakdown ?? []"
            :active-segment="dnsBreakdownFilter"
            :labels="breakdownLabels"
            :label-for-segment="breakdownLabel"
            :format-tooltip="formatBreakdownTooltip"
            @select-segment="toggleBreakdownFilter"
          />
        </div>

        <div class="card min-w-0">
          <div class="mb-4 flex flex-wrap items-start justify-between gap-3">
            <div>
              <h3 class="text-sm font-semibold text-slate-900 dark:text-white">{{ $t('home.analytics.top_domains') }}</h3>
              <p class="mt-1 text-xs text-slate-500 dark:text-slate-400">{{ $t('home.analytics.top_domains_description') }}</p>
            </div>
            <span class="text-xs font-medium text-slate-500 dark:text-slate-400">{{ $t('home.analytics.range_label') }}: {{ $t(dnsWindow === 'today' ? 'home.analytics.range_today' : 'home.analytics.range_7d') }}</span>
          </div>
          <div v-if="topDomains.length === 0" class="rounded-lg border border-dashed border-slate-200 px-3 py-5 text-center text-xs text-slate-500 dark:border-slate-700 dark:text-slate-400">{{ $t('home.dns.empty') }}</div>
          <div v-else class="overflow-x-auto">
            <table class="w-full min-w-[34rem] text-sm">
              <thead class="border-b border-slate-200 text-left text-[11px] font-medium text-slate-500 dark:border-slate-700 dark:text-slate-400">
                <tr>
                  <th class="w-10 pb-2 font-medium">{{ $t('home.analytics.rank') }}</th>
                  <th class="pb-2 font-semibold">{{ $t('home.live.domain') }}</th>
                  <th class="pb-2 text-right font-semibold">{{ $t('home.analytics.queries') }}</th>
                  <th class="pb-2 text-right font-semibold">{{ $t('home.analytics.blocked') }}</th>
                  <th class="w-36 pb-2 pl-4 text-right font-medium">{{ $t('home.analytics.relative_volume') }}</th>
                </tr>
              </thead>
              <tbody class="divide-y divide-slate-100 dark:divide-slate-800/60">
                <tr v-for="(domain, index) in topDomains" :key="domain.domain" class="hover:bg-slate-50 dark:hover:bg-slate-800/40">
                  <td class="py-2.5 pr-2 text-xs tabular-nums text-slate-400 dark:text-slate-500">{{ index + 1 }}</td>
                  <td class="max-w-[18rem] truncate py-2.5 pr-4 font-medium text-slate-700 dark:text-slate-200" :title="domain.domain">{{ domain.domain }}</td>
                  <td class="py-2.5 text-right tabular-nums text-slate-600 dark:text-slate-300">{{ domain.count.toLocaleString() }}</td>
                  <td class="py-2.5 text-right tabular-nums text-rose-600 dark:text-rose-300">{{ domain.blocked_count.toLocaleString() }}</td>
                  <td class="py-2.5 pl-4">
                    <div
                      class="flex min-w-32 items-center justify-end gap-2"
                      role="meter"
                      aria-valuemin="0"
                      aria-valuemax="100"
                      :aria-valuenow="topDomainPercent(domain)"
                      :aria-label="`${$t('home.analytics.relative_volume')}: ${topDomainPercent(domain)}%`"
                    >
                      <span class="h-1.5 min-w-12 flex-1 overflow-hidden rounded-full bg-slate-100 dark:bg-slate-800">
                        <span class="block h-full rounded-full bg-blue-500" :style="{width: `${topDomainPercent(domain)}%`}"></span>
                      </span>
                      <span class="w-9 text-right text-[11px] tabular-nums text-slate-500 dark:text-slate-400">{{ topDomainPercent(domain) }}%</span>
                    </div>
                  </td>
                </tr>
              </tbody>
            </table>
          </div>
        </div>
      </section>

      <div v-if="alerts.length > 0" class="table-wrapper">
        <div class="flex flex-wrap items-center justify-between gap-3 border-b border-slate-100 px-5 py-4 dark:border-slate-800">
          <h3 class="text-sm font-semibold text-slate-800 dark:text-slate-200">{{ $t('home.alerts.title') }}</h3>
          <RouterLink to="/alerts" class="text-xs font-medium text-blue-600 hover:text-blue-700 dark:text-blue-400 dark:hover:text-blue-300">{{ $t('home.alerts.view_all') }}</RouterLink>
        </div>
        <div class="overflow-x-auto">
          <table class="w-full min-w-[36rem] text-sm">
            <tbody class="divide-y divide-slate-100 dark:divide-slate-800/50">
              <tr v-for="alert in alerts.slice(0, 5)" :key="alert.id" class="hover:bg-slate-50 dark:hover:bg-slate-800/30">
                <td class="px-5 py-3">
                  <RouterLink :to="`/students/${deviceMap.get(alert.device_id)?.student_id}`" class="font-medium text-slate-900 hover:text-blue-600 dark:text-slate-100 dark:hover:text-blue-400">{{ studentNameForDevice(alert.device_id) }}</RouterLink>
                </td>
                <td class="px-5 py-3 text-slate-500 dark:text-slate-400">{{ deviceMap.get(alert.device_id)?.name ?? $t('home.script.unknown_device') }}</td>
                <td class="px-5 py-3"><span :class="typeBadge(alert.type)">{{ alertTypeLabel(alert.type) }}</span></td>
                <td class="px-5 py-3">
                  <UserSwitchStatusBadge
                    v-if="alert.type === 'android_user_switch'"
                    :summary="userSwitchSummaries[alert.device_id] ?? null"
                    :loading="userSwitchLoading[alert.device_id] ?? false"
                  />
                  <span v-else class="text-xs text-slate-400 dark:text-slate-500">{{ $t('user_switch.not_available') }}</span>
                </td>
                <td class="px-5 py-3 text-right text-xs text-slate-400 dark:text-slate-500">{{ fmtDate(alert.triggered_at) }}</td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>

      <div class="table-wrapper flex flex-col">
        <div class="flex flex-wrap items-center justify-between gap-4 border-b border-slate-100 px-5 py-4 dark:border-slate-800">
          <div class="flex items-center gap-3">
            <h3 class="text-sm font-semibold text-slate-800 dark:text-slate-200">{{ $t('home.live.title') }}</h3>
            <span v-if="!dnsPaused" class="inline-flex items-center gap-2 text-xs font-medium text-emerald-700 dark:text-emerald-300"><span class="h-1.5 w-1.5 animate-pulse rounded-full bg-emerald-500"></span> {{ $t('home.live.streaming') }}</span>
            <span v-else class="inline-flex items-center gap-2 text-xs font-medium text-amber-700 dark:text-amber-300"><span class="h-1.5 w-1.5 rounded-full bg-amber-500"></span> {{ $t('home.live.paused') }}</span>
          </div>

          <div class="flex flex-wrap items-center gap-3">
            <div class="flex rounded-lg border border-slate-200 p-0.5 dark:border-slate-700" role="group" :aria-label="$t('home.live.status')">
              <button
                v-for="filter in dnsFilters"
                :key="filter.value ?? 'all'"
                type="button"
                class="rounded-md px-2.5 py-1.5 text-[11px] font-medium transition-colors focus:outline-none focus-visible:ring-2 focus-visible:ring-blue-500 motion-reduce:transition-none"
                :class="dnsStatusFilter === filter.value ? 'bg-slate-900 text-white dark:bg-white dark:text-slate-900' : 'text-slate-500 hover:bg-slate-100 hover:text-slate-700 dark:text-slate-400 dark:hover:bg-slate-800 dark:hover:text-slate-200'"
                :aria-pressed="dnsStatusFilter === filter.value"
                @click="setStatusFilter(filter.value)"
              >{{ $t(filter.labelKey) }}</button>
            </div>

            <div class="h-4 w-px bg-slate-300 dark:bg-slate-700"></div>

            <button type="button" class="text-xs font-medium text-slate-500 transition-colors hover:text-slate-800 dark:text-slate-400 dark:hover:text-slate-200" @click="toggleDnsPause">
              {{ dnsPaused ? $t('home.live.btn_resume') : $t('home.live.btn_pause') }}
            </button>
            <button type="button" class="text-xs font-medium text-slate-500 transition-colors hover:text-slate-800 dark:text-slate-400 dark:hover:text-slate-200" @click="clearDnsLogs">{{ $t('home.live.btn_clear') }}</button>
          </div>
        </div>

        <div v-if="dnsStatusFilter || dnsBreakdownFilter" class="flex flex-wrap items-center gap-2 border-b border-slate-100 px-5 py-2.5 text-xs dark:border-slate-800/60">
          <span class="font-medium text-slate-500 dark:text-slate-400">{{ $t('home.analytics.active_filter') }}</span>
          <button v-if="dnsStatusFilter" type="button" class="inline-flex items-center gap-1 border-b border-blue-300 px-1 py-0.5 font-medium text-blue-700 focus:outline-none focus-visible:ring-2 focus-visible:ring-blue-500 dark:border-blue-700 dark:text-blue-300" @click="setStatusFilter(null)">
            {{ $t(dnsStatusFilter === 'allowed' ? 'home.analytics.allowed' : 'home.analytics.blocked') }} <span aria-hidden="true">×</span>
          </button>
          <button v-if="dnsBreakdownFilter" type="button" class="inline-flex items-center gap-1 border-b border-violet-300 px-1 py-0.5 font-medium text-violet-700 focus:outline-none focus-visible:ring-2 focus-visible:ring-violet-500 dark:border-violet-700 dark:text-violet-300" @click="clearBreakdownFilter">
            {{ breakdownLabel(dnsBreakdownFilter) }} <span aria-hidden="true">×</span>
          </button>
          <button type="button" class="font-semibold text-slate-600 underline decoration-dotted underline-offset-2 hover:text-slate-900 dark:text-slate-300 dark:hover:text-white" @click="clearAnalyticsFilters">{{ $t('home.analytics.clear') }}</button>
        </div>

        <div class="overflow-x-auto">
          <table class="w-full text-left text-sm">
            <thead class="border-b border-slate-200 text-xs font-medium text-slate-500 dark:border-slate-700/50 dark:text-slate-400">
              <tr>
                <th class="w-24 px-5 py-3">{{ $t('home.live.time') }}</th>
                <th class="px-5 py-3">{{ $t('home.live.domain') }}</th>
                <th class="px-5 py-3">{{ $t('home.live.student') }}</th>
                <th class="px-5 py-3 text-right">{{ $t('home.live.status') }}</th>
              </tr>
            </thead>
            <tbody class="divide-y divide-slate-100 dark:divide-slate-800/50">
              <tr v-for="log in filteredPage" :key="log.id" class="hover:bg-slate-50 dark:hover:bg-slate-800/40">
                <td class="whitespace-nowrap px-5 py-2.5 text-xs text-slate-400 dark:text-slate-500">{{ fmtTime(log.queried_at) }}</td>
                <td class="break-all px-5 py-2.5 text-slate-700 dark:text-slate-300">{{ log.domain }}</td>
                <td class="whitespace-nowrap px-5 py-2.5 font-medium text-slate-600 dark:text-slate-400">{{ studentNameForDevice(log.device_id) }}</td>
                <td class="whitespace-nowrap px-5 py-2.5 text-right">
                  <div v-if="log.blocked" class="flex items-center justify-end gap-2">
                    <span v-if="log.block_categories?.length" class="inline-flex items-center rounded-md border border-amber-200 bg-amber-50 px-2 py-0.5 text-xs font-medium text-amber-800 dark:border-amber-800/50 dark:bg-amber-900/30 dark:text-amber-300" :title="log.block_categories.map(category => $t(`blocks.categories.names.${category}`)).join(', ')">{{ $t(`blocks.categories.names.${log.block_categories[0]}`) }}</span>
                    <span class="inline-flex items-center rounded-md border border-rose-200 bg-rose-50 px-2 py-0.5 text-xs font-medium text-rose-800 dark:border-rose-800/50 dark:bg-rose-900/30 dark:text-rose-300">{{ $t('home.live.blocked') }}</span>
                  </div>
                  <span v-else class="inline-flex items-center rounded-md border border-emerald-200 bg-emerald-50 px-2 py-0.5 text-xs font-medium text-emerald-800 dark:border-emerald-800/50 dark:bg-emerald-900/30 dark:text-emerald-300">{{ $t('home.live.allowed') }}</span>
                </td>
              </tr>
              <tr v-if="filteredDnsLogs.length === 0">
                <td colspan="4" class="px-5 py-12 text-center italic text-slate-400 dark:text-slate-500">{{ liveDnsLogs.length === 0 ? $t('home.live.waiting') : $t('home.live.no_matches') }}</td>
              </tr>
            </tbody>
          </table>
        </div>

        <div v-if="filteredDnsLogs.length > DNS_PAGE" class="flex flex-wrap items-center justify-between gap-3 border-t border-slate-100 px-5 py-3 text-xs text-slate-500 dark:border-slate-800/50 dark:text-slate-400">
          <span class="font-medium">{{ $t('home.live.showing', { start: dnsPage * DNS_PAGE + 1, end: Math.min((dnsPage + 1) * DNS_PAGE, filteredDnsLogs.length), total: filteredDnsLogs.length }) }}</span>
          <div class="flex gap-2">
            <button type="button" class="btn-secondary px-3 py-1 text-xs" :disabled="dnsPage === 0" @click="dnsPage--">{{ $t('btn.prev') }}</button>
            <button type="button" class="btn-secondary px-3 py-1 text-xs" :disabled="(dnsPage + 1) * DNS_PAGE >= filteredDnsLogs.length" @click="dnsPage++">{{ $t('btn.next') }}</button>
          </div>
        </div>
      </div>
    </template>
  </div>
</template>

<script setup lang="ts">
import {computed, onMounted, onUnmounted, ref, watch} from 'vue'
import {useI18n} from 'vue-i18n'
import api from '../api'
import {useWsStore} from '../stores/ws'
import {useAuthStore} from '../stores/auth'
import {useToast} from '../composables/useToast'
import {useConfirm} from '../composables/useConfirm'
import DnsActivityArea from '../components/charts/DnsActivityArea.vue'
import DnsBreakdownBarList from '../components/charts/DnsBreakdownBarList.vue'
import UserSwitchStatusBadge from '../components/UserSwitchStatusBadge.vue'
import {
  applyLiveDnsLog,
  DNS_LIVE_BUFFER_LIMIT,
  DNS_SEEN_ID_LIMIT,
  eventsAfterCutoff,
  filterDnsLogs,
  mergeRecentDnsLogs,
  rememberDnsLogId,
  visibleDnsActivity,
} from '../components/charts/dnsAnalytics'
import {sameBreakdownSelection} from '../components/charts/dnsChartMath'
import type {
  DnsActivityPoint,
  DnsBreakdownItem,
  DnsBreakdownSelection,
  DnsLogEntry,
  DnsStatsSnapshot,
  DnsStatusFilter,
  DnsWindow,
} from '../components/charts/types'
import {mergeUserSwitchLiveSummary, normalizeUserSwitchHistory, type UserSwitchHistory, type UserSwitchLiveSummary} from '../userSwitches'

interface Alert {
  id: string
  device_id: string
  type: string
  score: number
  triggered_at: string
  acknowledged: boolean
}

interface Device {
  id: string
  student_id: string
  name: string | null
  udid: string
  enrollment_status: 'enrolled' | 'removed'
  management_status: 'online' | 'offline'
  dns_status: 'active' | 'silent' | 'degraded' | 'unknown'
  vpn_suspected: boolean
}

interface Student {
  id: string
  name: string | null
  surname: string | null
}

const DNS_PAGE = 15
const toast = useToast()
const confirm = useConfirm()
const wsStore = useWsStore()
const authStore = useAuthStore()
const {t} = useI18n()
const isDev = computed(() => authStore.effectiveRole === 'dev')

const loading = ref(true)
const studentCount = ref(0)
const deviceCount = ref(0)
const alertCount = ref(0)
const alerts = ref<Alert[]>([])
const deviceMap = ref<Map<string, Device>>(new Map())
const studentMap = ref<Map<string, Student>>(new Map())
const userSwitchSummaries = ref<Record<string, UserSwitchHistory>>({})
const userSwitchLoading = ref<Record<string, boolean>>({})
const dnsSnapshot = ref<DnsStatsSnapshot | null>(null)
const dnsWindow = ref<DnsWindow>('today')
const dnsRefreshing = ref(false)
const liveDnsLogs = ref<DnsLogEntry[]>([])
const dnsPaused = ref(false)
const pendingLogs = ref<DnsLogEntry[]>([])
const dnsStatusFilter = ref<DnsStatusFilter>(null)
const dnsBreakdownFilter = ref<DnsBreakdownSelection | null>(null)
const dnsPage = ref(0)
const maintenanceOn = ref(false)
const maintenanceLoading = ref(false)

const dnsWindowOptions = [
  {value: 'today' as const, labelKey: 'home.analytics.range_today'},
  {value: '7d' as const, labelKey: 'home.analytics.range_7d'},
]
const dnsFilters: ReadonlyArray<{value: DnsStatusFilter; labelKey: string}> = [
  {value: null, labelKey: 'home.analytics.all'},
  {value: 'allowed', labelKey: 'home.analytics.allowed'},
  {value: 'blocked', labelKey: 'home.analytics.blocked'},
]

const dnsTotal = computed(() => dnsSnapshot.value?.total ?? 0)
const dnsBlocked = computed(() => dnsSnapshot.value?.blocked ?? 0)
const topDomains = computed(() => dnsSnapshot.value?.top_domains ?? [])
const maxTopDomainCount = computed(() => topDomains.value.reduce((max, domain) => Math.max(max, domain.count), 0))
const displayedDnsActivity = computed(() => {
  const chart = dnsSnapshot.value?.chart
  return chart ? visibleDnsActivity(chart) : []
})
const filteredDnsLogs = computed(() => filterDnsLogs(liveDnsLogs.value, dnsStatusFilter.value, dnsBreakdownFilter.value))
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
const breakdownLabels = computed(() => ({
  title: t('home.analytics.breakdown_chart_label'),
  description: t('home.analytics.breakdown_description'),
  total: t('home.analytics.blocked'),
  empty: t('home.analytics.empty'),
}))

const seenDnsIds = new Set<number>()
const seenDnsOrder: number[] = []
const pendingDnsEvents = new Map<number, DnsLogEntry>()
const dnsBuffer: DnsLogEntry[] = []
let dnsRaf: number | null = null
let lastFlush = performance.now()
let dnsRefreshTimer: ReturnType<typeof setInterval> | null = null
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
    start.setDate(start.getDate() - 6)
  }
  return {start: start.toISOString(), end: end.toISOString()}
}

function normalizeDnsStats(raw: unknown, windowName: DnsWindow): DnsStatsSnapshot {
  const source = (raw && typeof raw === 'object' ? raw : {}) as Record<string, any>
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
      window: chart.window === '7d' ? '7d' : windowName,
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
  return next
}

function isDnsLog(value: unknown): value is DnsLogEntry {
  if (!value || typeof value !== 'object') return false
  const log = value as Partial<DnsLogEntry>
  return Number.isFinite(log.id) && typeof log.device_id === 'string' && typeof log.domain === 'string' && typeof log.queried_at === 'string' && typeof log.blocked === 'boolean'
}

function flushDns() {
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
  if (!isDnsLog(data) || !rememberDnsLogId(seenDnsIds, seenDnsOrder, data.id, DNS_SEEN_ID_LIMIT)) return

  const currentCutoff = dnsSnapshot.value?.chart.through_log_id ?? -1
  if (data.id > currentCutoff) {
    pendingDnsEvents.set(data.id, data)
    if (dnsSnapshot.value) dnsSnapshot.value = applyLiveDnsLog(dnsSnapshot.value, data)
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

function handleWsAlert(data: unknown) {
  const alert = data as Alert
  if (!alerts.value.find((item) => item.id === alert.id)) {
    alerts.value.unshift(alert)
    alertCount.value = alerts.value.length
    if (alert.type === 'android_user_switch') void fetchUserSwitchSummary(alert.device_id, true)
  }
}

function handleWsAlertResolved(data: unknown) {
  const resolved = data as {id: string}
  alerts.value = alerts.value.filter((alert) => alert.id !== resolved.id)
  alertCount.value = alerts.value.length
}

function handleWsUserSwitch(data: unknown) {
  const update = data as Partial<UserSwitchLiveSummary>
  if (typeof update.device_id !== 'string') return
  const merged = mergeUserSwitchLiveSummary(userSwitchSummaries.value[update.device_id], update)
  if (merged) userSwitchSummaries.value = {...userSwitchSummaries.value, [update.device_id]: merged}
  void fetchUserSwitchSummary(update.device_id, true)
}

async function refreshDnsAnalytics(windowName: DnsWindow = dnsWindow.value) {
  const serial = ++dnsRequestSerial
  dnsRefreshing.value = true
  try {
    const response = await api.get('/teacher/dns-stats', {params: {window: windowName, top_n: 10}})
    if (serial !== dnsRequestSerial) return
    dnsSnapshot.value = reconcileDnsSnapshot(normalizeDnsStats(response.data?.data, windowName))
  } catch (error: any) {
    if (serial === dnsRequestSerial) toast.add(t('home.script.err_load'))
  } finally {
    if (serial === dnsRequestSerial) dnsRefreshing.value = false
  }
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

function toggleBreakdownFilter(selection: DnsBreakdownSelection) {
  dnsBreakdownFilter.value = sameBreakdownSelection(dnsBreakdownFilter.value, selection) ? null : selection
  dnsPage.value = 0
}

function clearBreakdownFilter() {
  dnsBreakdownFilter.value = null
  dnsPage.value = 0
}

function clearAnalyticsFilters() {
  dnsStatusFilter.value = null
  dnsBreakdownFilter.value = null
  dnsPage.value = 0
}

function breakdownLabel(value: DnsBreakdownItem | DnsBreakdownSelection): string {
  if (value.kind === 'manual') return t('home.analytics.manual')
  if (value.kind === 'other') return t('home.analytics.other')
  if (!value.category_id) return t('home.analytics.other')
  return t(`blocks.categories.names.${value.category_id}`, value.category_id)
}

function formatActivityTick(start: string): string {
  const date = new Date(start)
  if (Number.isNaN(date.getTime())) return ''
  return dnsWindow.value === 'today'
    ? date.toLocaleTimeString(undefined, {hour: 'numeric', minute: '2-digit'})
    : date.toLocaleDateString(undefined, {weekday: 'short'})
}

function formatActivityTooltip(point: DnsActivityPoint): string {
  return `${point.total.toLocaleString()} ${t('home.analytics.queries')} · ${point.allowed.toLocaleString()} ${t('home.analytics.allowed')} · ${point.blocked.toLocaleString()} ${t('home.analytics.blocked')}`
}

function formatBreakdownTooltip(item: DnsBreakdownItem, total: number): string {
  const percentage = total > 0 ? Math.round((item.count / total) * 100) : 0
  return `${breakdownLabel(item)}: ${item.count.toLocaleString()} (${percentage}%)`
}

function topDomainPercent(domain: {count: number}): number {
  const largest = maxTopDomainCount.value
  return largest > 0 ? Math.round((domain.count / largest) * 100) : 0
}

async function toggleMaintenance() {
  if (!isDev.value) return
  const action = maintenanceOn.value ? t('home.script.action_disable') : t('home.script.action_enable')
  const state = maintenanceOn.value ? t('home.script.state_resumes') : t('home.script.state_pauses')
  if (!(await confirm.show(t('home.script.confirm_maint', {action, state})))) return
  maintenanceLoading.value = true
  try {
    const response = await api.post('/teacher/maintenance', {enabled: !maintenanceOn.value})
    const data = response.data.data as any
    maintenanceOn.value = data.enabled !== undefined ? data.enabled : Boolean(data)
  } catch (error: any) {
    toast.add(t('home.script.err_toggle_maint'))
  } finally {
    maintenanceLoading.value = false
  }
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

function fmtDate(iso: string): string {
  return new Date(iso).toLocaleString()
}

function fmtTime(iso: string): string {
  return new Date(iso).toLocaleTimeString()
}

function typeBadge(type: string): string {
  const base = 'inline-flex items-center rounded-md border px-2 py-0.5 text-xs font-medium'
  const map: Record<string, string> = {
    vpn_suspected: 'border-rose-200 bg-rose-50 text-rose-700 dark:border-rose-800/60 dark:bg-rose-950/30 dark:text-rose-300',
    silent: 'border-amber-200 bg-amber-50 text-amber-700 dark:border-amber-800/60 dark:bg-amber-950/30 dark:text-amber-300',
    removed: 'border-slate-200 bg-slate-50 text-slate-600 dark:border-slate-700 dark:bg-slate-800/60 dark:text-slate-300',
    protection_degraded: 'border-rose-200 bg-rose-50 text-rose-700 dark:border-rose-800/60 dark:bg-rose-950/30 dark:text-rose-300',
    android_user_switch: 'border-amber-200 bg-amber-50 text-amber-700 dark:border-amber-800/60 dark:bg-amber-950/30 dark:text-amber-300',
  }
  return `${base} ${map[type] ?? map.removed}`
}

function alertTypeLabel(type: string): string {
  return t(`alerts.types.${type}`, type.replaceAll('_', ' '))
}

function loadVisibleUserSwitchSummaries(alertsToCheck: Alert[]): void {
  const deviceIds = [...new Set(
    alertsToCheck
      .filter((alert) => alert.type === 'android_user_switch')
      .map((alert) => alert.device_id),
  )]
  void Promise.all(deviceIds.map((deviceId) => fetchUserSwitchSummary(deviceId)))
}

async function fetchUserSwitchSummary(deviceId: string, force = false): Promise<void> {
  if (!force && (userSwitchSummaries.value[deviceId] || userSwitchLoading.value[deviceId])) return
  userSwitchLoading.value = {...userSwitchLoading.value, [deviceId]: true}
  try {
    const response = await api.get(`/teacher/devices/${encodeURIComponent(deviceId)}/user-switches`, {params: {limit: 1}})
    userSwitchSummaries.value = {
      ...userSwitchSummaries.value,
      [deviceId]: normalizeUserSwitchHistory(response.data?.data),
    }
  } catch {
    // Keep the home view usable when an older Core has not deployed T85 yet.
  } finally {
    userSwitchLoading.value = {...userSwitchLoading.value, [deviceId]: false}
  }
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
  if (!loading.value) void refreshDnsAnalytics(windowName)
})

wsStore.on('dns_log', handleWsMessage)
wsStore.on('alert', handleWsAlert)
wsStore.on('alert_resolved', handleWsAlertResolved)
wsStore.on('android_user_switch', handleWsUserSwitch)

onMounted(async () => {
  dnsRefreshTimer = setInterval(() => void refreshDnsAnalytics(), 60_000)
  try {
    const [studentsResponse, devicesResponse, alertsResponse, statsResponse, maintenanceResponse, logsResponse] = await Promise.all([
      api.get('/teacher/students'),
      api.get('/teacher/devices'),
      api.get('/teacher/alerts'),
      api.get('/teacher/dns-stats', {params: {window: dnsWindow.value, top_n: 10}}),
      isDev.value ? api.get('/teacher/maintenance') : Promise.resolve({data: {data: {enabled: false}}}),
      api.get('/teacher/dns-logs', {params: {limit: DNS_LIVE_BUFFER_LIMIT}}),
    ])

    const students = studentsResponse.data.data as Student[]
    const devices = devicesResponse.data.data as Device[]
    studentCount.value = students.length
    deviceCount.value = devices.length
    deviceMap.value = new Map(devices.map((device) => [device.id, device]))
    studentMap.value = new Map(students.map((student) => [student.id, student]))

    alerts.value = alertsResponse.data.data as Alert[]
    alertCount.value = alerts.value.length
    loadVisibleUserSwitchSummaries(alerts.value.slice(0, 5))
    dnsSnapshot.value = reconcileDnsSnapshot(normalizeDnsStats(statsResponse.data?.data, dnsWindow.value))

    const maintenanceData = maintenanceResponse.data.data as any
    maintenanceOn.value = maintenanceData.enabled !== undefined ? maintenanceData.enabled : Boolean(maintenanceData)

    const initialLogs = (logsResponse.data.data?.items ?? []) as DnsLogEntry[]
    for (const log of initialLogs) {
      if (isDnsLog(log)) rememberDnsLogId(seenDnsIds, seenDnsOrder, log.id, DNS_SEEN_ID_LIMIT)
    }
    liveDnsLogs.value = mergeRecentDnsLogs([], initialLogs, DNS_LIVE_BUFFER_LIMIT)
  } catch (error: any) {
    toast.add(t('home.script.err_load'))
  } finally {
    loading.value = false
  }
})

onUnmounted(() => {
  wsStore.off('dns_log', handleWsMessage)
  wsStore.off('alert', handleWsAlert)
  wsStore.off('alert_resolved', handleWsAlertResolved)
  wsStore.off('android_user_switch', handleWsUserSwitch)
  if (dnsRaf !== null) {
    cancelAnimationFrame(dnsRaf)
    dnsRaf = null
  }
  if (dnsRefreshTimer !== null) {
    clearInterval(dnsRefreshTimer)
    dnsRefreshTimer = null
  }
})
</script>

<style scoped>
</style>
