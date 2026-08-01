<template>
  <div
    class="relative"
    :data-reduced-motion="reducedMotion ? 'true' : 'false'"
  >
    <div class="mb-3 flex flex-wrap items-center gap-x-4 gap-y-2 text-xs font-medium">
      <button
        type="button"
        class="inline-flex items-center gap-2 rounded-full px-2.5 py-1 focus:outline-none focus-visible:ring-2 focus-visible:ring-emerald-500 focus-visible:ring-offset-2 dark:focus-visible:ring-offset-slate-900"
        :class="activeStatus === 'allowed'
          ? 'bg-emerald-100 text-emerald-800 dark:bg-emerald-500/20 dark:text-emerald-200'
          : 'text-slate-600 hover:bg-emerald-50 dark:text-slate-300 dark:hover:bg-emerald-500/10'"
        :aria-pressed="activeStatus === 'allowed'"
        data-testid="dns-activity-allowed"
        @click="emit('select-status', 'allowed')"
      >
        <span class="h-2.5 w-2.5 rounded-full bg-emerald-500 shadow-[0_0_10px_rgba(16,185,129,0.65)]"></span>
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
        <span class="h-2.5 w-2.5 rounded-full bg-rose-500 shadow-[0_0_10px_rgba(244,63,94,0.6)]"></span>
        {{ labels.blocked }}
      </button>
    </div>

    <svg
      class="block h-60 w-full overflow-visible"
      viewBox="0 0 760 236"
      role="group"
      :aria-labelledby="`${titleId} ${descriptionId}`"
    >
      <title :id="titleId">{{ labels.title }}</title>
      <desc :id="descriptionId">{{ labels.description }}</desc>
      <defs>
        <linearGradient :id="allowedGradientId" x1="0" x2="0" y1="0" y2="1">
          <stop offset="0%" stop-color="#0ea5e9" stop-opacity="0.9" />
          <stop offset="100%" stop-color="#10b981" stop-opacity="0.22" />
        </linearGradient>
        <linearGradient :id="blockedGradientId" x1="0" x2="0" y1="0" y2="1">
          <stop offset="0%" stop-color="#fb7185" stop-opacity="0.9" />
          <stop offset="100%" stop-color="#e11d48" stop-opacity="0.24" />
        </linearGradient>
        <filter :id="glowId" x="-30%" y="-30%" width="160%" height="160%">
          <feGaussianBlur stdDeviation="3" result="blur" />
          <feMerge>
            <feMergeNode in="blur" />
            <feMergeNode in="SourceGraphic" />
          </feMerge>
        </filter>
      </defs>

      <g v-if="hasActivity">
        <line
          v-for="line in gridLines"
          :key="line"
          x1="36"
          x2="742"
          :y1="line"
          :y2="line"
          class="stroke-slate-200 dark:stroke-slate-700/70"
          stroke-dasharray="3 5"
        />

        <path
          :d="geometry.allowedArea"
          :fill="`url(#${allowedGradientId})`"
          :class="reducedMotion ? '' : 'transition-opacity duration-200'"
        />
        <path
          :d="geometry.blockedArea"
          :fill="`url(#${blockedGradientId})`"
          :class="reducedMotion ? '' : 'transition-opacity duration-200'"
        />
        <path
          :d="allowedLine"
          fill="none"
          stroke="#0f9f75"
          stroke-linecap="round"
          stroke-linejoin="round"
          stroke-width="2"
          :filter="`url(#${glowId})`"
        />
        <path
          :d="totalLine"
          fill="none"
          stroke="#e11d48"
          stroke-linecap="round"
          stroke-linejoin="round"
          stroke-width="2"
          :filter="`url(#${glowId})`"
        />

        <g v-for="point in geometry.points" :key="point.index">
          <circle
            :cx="point.x"
            :cy="point.totalY"
            r="3"
            class="fill-rose-500 stroke-white dark:stroke-slate-900"
            stroke-width="1.5"
          />
          <rect
            :x="bucketHitX(point.index)"
            y="18"
            :width="bucketHitWidth(point.index)"
            height="186"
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

        <text
          v-for="index in tickIndexes"
          :key="index"
          :x="geometry.points[index]?.x"
          y="224"
          text-anchor="middle"
          class="fill-slate-500 text-[10px] dark:fill-slate-400"
        >{{ formatTick(activity[index]?.start ?? '') }}</text>
      </g>

      <g v-else>
        <rect x="36" y="18" width="706" height="186" rx="12" class="fill-slate-50 dark:fill-slate-800/35" />
        <text x="389" y="115" text-anchor="middle" class="fill-slate-500 text-sm dark:fill-slate-400">{{ labels.empty }}</text>
      </g>

      <g v-if="tooltipPoint" role="tooltip" data-testid="dns-activity-tooltip">
        <rect
          :x="tooltipX"
          :y="tooltipY"
          width="220"
          height="42"
          rx="8"
          class="fill-slate-900/95 dark:fill-slate-950"
        />
        <text :x="tooltipX + 10" :y="tooltipY + 17" class="fill-white text-[10px] font-medium">{{ formatTick(tooltipPoint.start) }}</text>
        <text :x="tooltipX + 10" :y="tooltipY + 32" class="fill-slate-200 text-[10px]">{{ formatTooltip(tooltipPoint) }}</text>
      </g>
    </svg>

    <ul class="sr-only" :aria-label="labels.chartLabel">
      <li v-for="point in activity" :key="point.start">
        {{ formatTick(point.start) }}: {{ formatTooltip(point) }}
      </li>
    </ul>
  </div>
</template>

<script setup lang="ts">
import {computed, ref} from 'vue'
import {buildActivityGeometry, smoothActivityLinePath} from './dnsChartMath'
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

let instanceCount = 0
const instanceId = ++instanceCount
const titleId = `dns-activity-title-${instanceId}`
const descriptionId = `dns-activity-description-${instanceId}`
const allowedGradientId = `dns-activity-allowed-${instanceId}`
const blockedGradientId = `dns-activity-blocked-${instanceId}`
const glowId = `dns-activity-glow-${instanceId}`
const reducedMotion = useReducedMotion()
const tooltipIndex = ref<number | null>(null)

const geometry = computed(() => buildActivityGeometry(props.activity, {
  width: 760,
  height: 236,
  left: 36,
  right: 18,
  top: 18,
  bottom: 32,
}))
const hasActivity = computed(() => props.activity.some((point) => point.total > 0 || point.allowed > 0 || point.blocked > 0))
const gridLines = [18, 80, 142, 204]
const tooltipPoint = computed(() => tooltipIndex.value === null ? null : geometry.value.points[tooltipIndex.value] ?? null)
const tooltipX = computed(() => {
  if (!tooltipPoint.value) return 0
  return Math.min(522, Math.max(40, tooltipPoint.value.x - 110))
})
const tooltipY = computed(() => tooltipPoint.value ? Math.max(22, tooltipPoint.value.totalY - 52) : 0)
const tickIndexes = computed(() => {
  const count = geometry.value.points.length
  if (count <= 7) return Array.from({length: count}, (_, index) => index)
  return [...new Set([0, Math.floor((count - 1) / 2), count - 1])]
})
const allowedLine = computed(() => smoothActivityLinePath(geometry.value.points, (point) => point.allowedY))
const totalLine = computed(() => smoothActivityLinePath(geometry.value.points, (point) => point.totalY))

function bucketHitWidth(index: number): number {
  const points = geometry.value.points
  if (points.length <= 1) return 706
  const previous = points[index - 1]?.x ?? 36
  const next = points[index + 1]?.x ?? 742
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
.dns-activity-hit:focus-visible {
  outline: none;
  stroke: #2563eb;
  stroke-width: 2;
}

@media (prefers-reduced-motion: reduce) {
  .dns-activity-hit {
    transition: none !important;
  }
}
</style>
