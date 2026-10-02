<template>
  <div
    class="relative flex flex-col"
    :data-reduced-motion="reducedMotion ? 'true' : 'false'"
  >
    <div class="mb-3 flex flex-wrap items-center gap-x-4 gap-y-2 text-sm font-medium">
      <button
        type="button"
        class="inline-flex items-center gap-2 rounded-full px-2.5 py-1 focus:outline-none focus-visible:ring-2 focus-visible:ring-brand-500 focus-visible:ring-offset-2 dark:focus-visible:ring-offset-slate-900"
        :class="activeStatus === 'allowed'
          ? 'bg-brand-100 text-brand-800 dark:bg-brand-500/20 dark:text-brand-200'
          : 'text-slate-600 hover:bg-brand-50 dark:text-slate-300 dark:hover:bg-brand-500/10'"
        :aria-pressed="activeStatus === 'allowed'"
        data-testid="dns-activity-allowed"
        @click="emit('select-status', 'allowed')"
      >
        <span class="h-2.5 w-2.5 rounded-full bg-brand-500"></span>
        {{ labels.allowed }}
      </button>
      <button
        type="button"
        class="inline-flex items-center gap-2 rounded-full px-2.5 py-1 focus:outline-none focus-visible:ring-2 focus-visible:ring-rose-500 focus-visible:ring-offset-2 dark:focus-visible:ring-offset-slate-900"
        :class="activeStatus === 'blocked'
          ? 'bg-rose-100 text-rose-800 dark:bg-rose-500/20 dark:text-rose-200'
          : 'text-slate-600 hover:bg-rose-50 dark:text-slate-300 dark:hover:bg-rose-500/10'"
        :aria-pressed="activeStatus === 'blocked'"
        data-testid="dns-activity-blocked"
        @click="emit('select-status', 'blocked')"
      >
        <span class="h-2.5 w-2.5 rounded-full bg-rose-500"></span>
        {{ labels.blocked }}
      </button>
    </div>

    <div ref="plotContainer" class="relative min-h-[188px] flex-1">
      <svg
        class="absolute inset-0 block h-full w-full overflow-visible"
        :viewBox="`0 0 ${chartWidth} ${chartHeight}`"
        role="group"
        :aria-labelledby="`${titleId} ${descriptionId}`"
      >
        <title :id="titleId">{{ labels.title }}</title>
        <desc :id="descriptionId">{{ labels.description }}</desc>
        <defs>
          <linearGradient :id="allowedGradientId" x1="0" y1="0" x2="0" y2="1">
            <stop offset="0%" stop-color="#3f7a5d" stop-opacity="0.36" />
            <stop offset="100%" stop-color="#3f7a5d" stop-opacity="0.04" />
          </linearGradient>
          <linearGradient :id="blockedGradientId" x1="0" y1="0" x2="0" y2="1">
            <stop offset="0%" stop-color="#c0604f" stop-opacity="0.3" />
            <stop offset="100%" stop-color="#c0604f" stop-opacity="0.04" />
          </linearGradient>
        </defs>
        <g v-if="hasActivity">
          <path class="chart-area" :d="geometry.allowedArea" :fill="`url(#${allowedGradientId})`" pointer-events="none" />
          <path class="chart-area" :d="geometry.blockedArea" :fill="`url(#${blockedGradientId})`" pointer-events="none" />
          <line
            v-for="tick in geometry.ticks"
            :key="`grid-${tick.value}`"
            x1="36"
            :x2="chartWidth - 18"
            :y1="tick.y"
            :y2="tick.y"
            class="stroke-slate-200 dark:stroke-slate-700/70"
            stroke-dasharray="3 5"
          />
          <text
            v-for="tick in geometry.ticks"
            :key="`label-${tick.value}`"
            x="30"
            :y="tick.y + 3"
            text-anchor="end"
            class="fill-slate-500 text-[12px] dark:fill-slate-400"
          >{{ formatAxisValue(tick.value) }}</text>

          <path
            :d="geometry.allowedLine"
            fill="none"
            stroke="#3f7a5d"
            stroke-linecap="round"
            stroke-linejoin="round"
            stroke-width="2.25"
            pathLength="1"
            class="chart-line dark:stroke-brand-300"
            :class="reducedMotion ? '' : 'transition-opacity duration-200'"
          />
          <path
            :d="geometry.blockedLine"
            fill="none"
            stroke="#c0604f"
            stroke-linecap="round"
            stroke-linejoin="round"
            stroke-width="2.25"
            pathLength="1"
            class="chart-line dark:stroke-rose-300"
            :class="reducedMotion ? '' : 'transition-opacity duration-200'"
          />

          <g v-for="point in geometry.points" :key="point.index">
            <rect
              :x="bucketHitX(point.index)"
              y="18"
              :width="bucketHitWidth(point.index)"
              :height="plotHeight"
              fill="transparent"
              role="button"
              tabindex="0"
              class="dns-activity-hit cursor-pointer"
              :aria-label="bucketLabel(point.index)"
              :data-testid="`dns-activity-bucket-${point.index}`"
              @mouseenter="showTooltip(point.index)"
              @mouseleave="hideTooltip(point.index)"
              @focus="showTooltip(point.index)"
              @blur="hideTooltip(point.index)"
              @keydown.enter.prevent="toggleTooltip(point.index)"
              @keydown.space.prevent="toggleTooltip(point.index)"
            />
          </g>

          <g v-if="tooltipPoint" data-testid="dns-activity-active-point" pointer-events="none">
            <line
              :x1="tooltipPoint.x"
              :x2="tooltipPoint.x"
              y1="18"
              :y2="plotBottom"
              class="stroke-slate-400/70 dark:stroke-slate-500/70"
              stroke-dasharray="2 4"
            />
            <circle
              :cx="tooltipPoint.x"
              :cy="activePointY"
              r="4"
              :class="activeSeries === 'blocked' ? 'fill-rose-500' : 'fill-brand-500'"
              class="stroke-white dark:stroke-slate-900"
              stroke-width="2"
            />
          </g>

          <text
            v-for="index in tickIndexes"
            :key="index"
            :x="geometry.points[index]?.x"
            :y="chartHeight - 12"
            :text-anchor="index === 0 ? 'start' : index === activity.length - 1 ? 'end' : 'middle'"
            class="fill-slate-500 text-[12px] dark:fill-slate-400"
          >{{ formatTick(activity[index]?.start ?? '') }}</text>
        </g>

        <g v-else>
          <rect x="36" y="18" :width="chartWidth - 54" :height="plotHeight" rx="8" class="fill-slate-50 dark:fill-slate-800/35" />
          <text :x="chartWidth / 2" :y="18 + plotHeight / 2 + 4" text-anchor="middle" class="fill-slate-500 text-xs dark:fill-slate-400">{{ labels.empty }}</text>
        </g>

        <g v-if="hasActivity && tooltipPoint" role="tooltip" data-testid="dns-activity-tooltip">
          <rect
            :x="tooltipX"
            :y="tooltipY"
            :width="tooltipWidth"
            height="42"
            rx="8"
            class="fill-slate-900/95 dark:fill-slate-950"
          />
          <text :x="tooltipX + 10" :y="tooltipY + 17" class="fill-white text-[12px] font-medium">{{ formatTick(tooltipPoint.start) }}</text>
          <text :x="tooltipX + 10" :y="tooltipY + 32" class="fill-slate-200 text-[12px]">{{ formatTooltip(tooltipPoint) }}</text>
        </g>
      </svg>
    </div>

    <ul class="sr-only" :aria-label="labels.chartLabel">
      <li v-for="point in activity" :key="point.start">
        {{ formatTick(point.start) }}: {{ labels.allowed }} {{ formatSeriesValue(point.allowed) }}; {{ labels.blocked }} {{ formatSeriesValue(point.blocked) }}
      </li>
    </ul>
  </div>
</template>

<script setup lang="ts">
import {computed, ref, onMounted, onUnmounted, useId} from 'vue'
import {buildActivityGeometry} from './dnsChartMath'
import type {DnsActivityPoint, DnsStatusFilter} from './types'
import {useReducedMotion} from './useReducedMotion'

interface ActivityLabels {
  title: string
  description: string
  chartLabel: string
  allowed: string
  blocked: string
  empty: string
}

const props = defineProps<{
  activity: readonly DnsActivityPoint[]
  activeStatus: DnsStatusFilter
  labels: ActivityLabels
  formatTick: (start: string) => string
  formatTooltip: (point: DnsActivityPoint) => string
}>()

const emit = defineEmits<{
  (event: 'select-status', status: Exclude<DnsStatusFilter, null>): void
}>()

const instanceId = useId()
const titleId = `dns-activity-title-${instanceId}`
const descriptionId = `dns-activity-description-${instanceId}`
const allowedGradientId = `dns-allowed-gradient-${instanceId}`
const blockedGradientId = `dns-blocked-gradient-${instanceId}`
const reducedMotion = useReducedMotion()
const tooltipIndex = ref<number | null>(null)
const plotContainer = ref<HTMLElement>()
const chartWidth = ref(760)
// Grows to fill the card; the floor matches the min-h-[188px] class on the plot container.
const chartHeight = ref(188)
const plotBottom = computed(() => chartHeight.value - 32)
const plotHeight = computed(() => plotBottom.value - 18)
let resizeObserver: ResizeObserver | undefined
onMounted(() => {
  if (!plotContainer.value) return
  resizeObserver = new ResizeObserver(([entry]) => {
    if (!entry) return
    chartWidth.value = Math.max(280, Math.round(entry.contentRect.width))
    chartHeight.value = Math.max(188, Math.round(entry.contentRect.height))
  })
  resizeObserver.observe(plotContainer.value)
})
onUnmounted(() => resizeObserver?.disconnect())

const geometry = computed(() => buildActivityGeometry(props.activity, {
  width: chartWidth.value,
  height: chartHeight.value,
  left: 36,
  right: 18,
  top: 18,
  bottom: 32,
}))
const hasActivity = computed(() => props.activity.some((point) => (
  (Number.isFinite(point.allowed) && point.allowed > 0)
  || (Number.isFinite(point.blocked) && point.blocked > 0)
)))
const tooltipPoint = computed(() => tooltipIndex.value === null ? null : geometry.value.points[tooltipIndex.value] ?? null)
const activeSeries = computed(() => props.activeStatus === 'blocked' ? 'blocked' : 'allowed')
const activePointY = computed(() => {
  if (!tooltipPoint.value) return 0
  return activeSeries.value === 'blocked' ? tooltipPoint.value.blockedY : tooltipPoint.value.allowedY
})
const tooltipWidth = computed(() => Math.min(360, chartWidth.value - 44))
const tooltipX = computed(() => {
  if (!tooltipPoint.value) return 0
  return Math.min(chartWidth.value - tooltipWidth.value - 18, Math.max(22, tooltipPoint.value.x - tooltipWidth.value / 2))
})
const tooltipY = computed(() => tooltipPoint.value ? Math.max(22, activePointY.value - 52) : 0)
const tickIndexes = computed(() => {
  const count = geometry.value.points.length
  const labelCount = Math.min(count, chartWidth.value >= 500 ? 7 : 3)
  return Array.from({length: labelCount}, (_, index) => Math.round(index * (count - 1) / Math.max(1, labelCount - 1)))
})

function formatAxisValue(value: number): string {
  return value.toLocaleString()
}

function formatSeriesValue(value: number): string {
  return Number.isFinite(value) ? Math.max(0, value).toLocaleString() : '0'
}

function bucketHitWidth(index: number): number {
  const points = geometry.value.points
  if (points.length <= 1) return chartWidth.value - 54
  const previous = points[index - 1]?.x ?? 36
  const next = points[index + 1]?.x ?? chartWidth.value - 18
  return Math.max(24, (next - previous) / 2)
}

function bucketHitX(index: number): number {
  return Math.max(36, (geometry.value.points[index]?.x ?? 36) - bucketHitWidth(index) / 2)
}

function bucketLabel(index: number): string {
  const point = geometry.value.points[index]
  return point ? `${props.formatTick(point.start)}. ${props.formatTooltip(point)}` : ''
}

function showTooltip(index: number) {
  tooltipIndex.value = index
}

function hideTooltip(index: number) {
  if (tooltipIndex.value === index) tooltipIndex.value = null
}

function toggleTooltip(index: number) {
  tooltipIndex.value = tooltipIndex.value === index ? null : index
}
</script>

<style scoped>
.chart-line { stroke-dasharray: 1; animation: chart-draw 1.4s cubic-bezier(.22, .8, .24, 1) both; }
@keyframes chart-draw { from { stroke-dashoffset: 1; } to { stroke-dashoffset: 0; } }
.chart-area { animation: chart-area-in 1s cubic-bezier(.22, .8, .24, 1) both .15s; }
@keyframes chart-area-in { from { opacity: 0; } to { opacity: 1; } }

.dns-activity-hit:focus-visible {
  outline: none;
  stroke: var(--accent);
  stroke-width: 2;
}

@media (prefers-reduced-motion: reduce) {
  .dns-activity-hit {
    transition: none !important;
  }
}
</style>
