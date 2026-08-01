<template>
  <div :data-reduced-motion="reducedMotion ? 'true' : 'false'">
    <svg
      class="mx-auto block h-60 w-full max-w-[19rem] overflow-visible"
      viewBox="0 0 200 200"
      role="group"
      :aria-labelledby="`${titleId} ${descriptionId}`"
    >
      <title :id="titleId">{{ labels.title }}</title>
      <desc :id="descriptionId">{{ labels.description }}</desc>
      <defs>
        <linearGradient :id="`${gradientId}-0`" x1="0" x2="1" y1="0" y2="1">
          <stop offset="0%" stop-color="#2563eb" />
          <stop offset="100%" stop-color="#0ea5e9" />
        </linearGradient>
        <linearGradient :id="`${gradientId}-1`" x1="0" x2="1" y1="0" y2="1">
          <stop offset="0%" stop-color="#10b981" />
          <stop offset="100%" stop-color="#14b8a6" />
        </linearGradient>
        <linearGradient :id="`${gradientId}-2`" x1="0" x2="1" y1="0" y2="1">
          <stop offset="0%" stop-color="#f43f5e" />
          <stop offset="100%" stop-color="#fb7185" />
        </linearGradient>
        <linearGradient :id="`${gradientId}-3`" x1="0" x2="1" y1="0" y2="1">
          <stop offset="0%" stop-color="#8b5cf6" />
          <stop offset="100%" stop-color="#a78bfa" />
        </linearGradient>
        <linearGradient :id="`${gradientId}-4`" x1="0" x2="1" y1="0" y2="1">
          <stop offset="0%" stop-color="#f59e0b" />
          <stop offset="100%" stop-color="#fbbf24" />
        </linearGradient>
        <filter :id="glowId" x="-30%" y="-30%" width="160%" height="160%">
          <feGaussianBlur stdDeviation="2" result="blur" />
          <feMerge>
            <feMergeNode in="blur" />
            <feMergeNode in="SourceGraphic" />
          </feMerge>
        </filter>
      </defs>

      <g v-if="geometry.segments.length > 0">
        <path
          v-for="(segment, index) in geometry.segments"
          :key="segment.key"
          :d="segment.path"
          :fill="`url(#${gradientId}-${index % 5})`"
          :filter="isSelected(segment.selection) ? `url(#${glowId})` : undefined"
          :class="[
            'dns-donut-segment cursor-pointer stroke-white dark:stroke-slate-900',
            isSelected(segment.selection) ? 'opacity-100' : 'opacity-90 hover:opacity-100',
            reducedMotion ? '' : 'transition-opacity duration-200',
          ]"
          stroke-width="2"
          role="button"
          tabindex="0"
          :aria-pressed="isSelected(segment.selection)"
          :aria-label="segmentLabel(segment, index)"
          :data-testid="`dns-donut-segment-${index}`"
          @mouseenter="showTooltip(index)"
          @mouseleave="hideTooltip(index)"
          @focus="showTooltip(index)"
          @blur="hideTooltip(index)"
          @click="emit('select-segment', segment.selection)"
          @keydown.enter.prevent="emit('select-segment', segment.selection)"
          @keydown.space.prevent="emit('select-segment', segment.selection)"
        />
        <text x="100" y="94" text-anchor="middle" class="fill-slate-900 text-2xl font-bold dark:fill-white">{{ geometry.total.toLocaleString() }}</text>
        <text x="100" y="112" text-anchor="middle" class="fill-slate-500 text-[10px] uppercase tracking-[0.16em] dark:fill-slate-400">{{ labels.total }}</text>
      </g>

      <g v-else>
        <circle cx="100" cy="100" r="66" class="fill-slate-100 dark:fill-slate-800" />
        <circle cx="100" cy="100" r="42" class="fill-white dark:fill-slate-900" />
        <text x="100" y="105" text-anchor="middle" class="fill-slate-500 text-xs dark:fill-slate-400">{{ labels.empty }}</text>
      </g>

      <g v-if="tooltipSegment" role="tooltip" data-testid="dns-donut-tooltip">
        <rect x="16" y="156" width="168" height="28" rx="7" class="fill-slate-900/95 dark:fill-slate-950" />
        <text x="100" y="174" text-anchor="middle" class="fill-white text-[10px]">{{ formatTooltip(tooltipSegment.item, geometry.total) }}</text>
      </g>
    </svg>

    <ul v-if="geometry.segments.length > 0" class="mt-1 grid gap-1.5" :aria-label="labels.title">
      <li v-for="(segment, index) in geometry.segments" :key="segment.key">
        <button
          type="button"
          class="flex w-full items-center justify-between rounded-md px-2 py-1.5 text-left text-xs focus:outline-none focus-visible:ring-2 focus-visible:ring-blue-500 focus-visible:ring-offset-2 dark:focus-visible:ring-offset-slate-900"
          :class="isSelected(segment.selection)
            ? 'bg-blue-50 text-slate-900 dark:bg-blue-500/15 dark:text-white'
            : 'text-slate-600 hover:bg-slate-50 dark:text-slate-300 dark:hover:bg-slate-800/60'"
          :aria-pressed="isSelected(segment.selection)"
          :data-testid="`dns-donut-legend-${index}`"
          @click="emit('select-segment', segment.selection)"
        >
          <span class="inline-flex min-w-0 items-center gap-2">
            <span class="h-2.5 w-2.5 shrink-0 rounded-full" :style="{backgroundColor: legendColor(index)}"></span>
            <span class="truncate">{{ labelForSegment(segment.item) }}</span>
          </span>
          <span class="ml-3 shrink-0 font-semibold tabular-nums">{{ segment.count.toLocaleString() }}</span>
        </button>
      </li>
    </ul>
  </div>
</template>

<script setup lang="ts">
import {computed, ref} from 'vue'
import {buildDonutGeometry, sameBreakdownSelection} from './dnsChartMath'
import type {DonutSegmentGeometry} from './dnsChartMath'
import type {DnsBreakdownItem, DnsBreakdownSelection} from './types'
import {useReducedMotion} from './useReducedMotion'

interface DonutLabels {
  title: string
  description: string
  total: string
  empty: string
}

const props = defineProps<{
  breakdown: readonly DnsBreakdownItem[]
  activeSegment: DnsBreakdownSelection | null
  labels: DonutLabels
  labelForSegment: (segment: DnsBreakdownItem) => string
  formatTooltip: (segment: DnsBreakdownItem, total: number) => string
}>()

const emit = defineEmits<{
  (event: 'select-segment', selection: DnsBreakdownSelection): void
}>()

let instanceCount = 0
const instanceId = ++instanceCount
const titleId = `dns-donut-title-${instanceId}`
const descriptionId = `dns-donut-description-${instanceId}`
const gradientId = `dns-donut-gradient-${instanceId}`
const glowId = `dns-donut-glow-${instanceId}`
const reducedMotion = useReducedMotion()
const tooltipIndex = ref<number | null>(null)
const geometry = computed(() => buildDonutGeometry(props.breakdown, {
  cx: 100,
  cy: 100,
  outerRadius: 68,
  innerRadius: 42,
}))
const tooltipSegment = computed(() => tooltipIndex.value === null ? null : geometry.value.segments[tooltipIndex.value] ?? null)

function isSelected(selection: DnsBreakdownSelection): boolean {
  return sameBreakdownSelection(props.activeSegment, selection)
}

function segmentLabel(segment: DonutSegmentGeometry, index: number): string {
  return `${props.labelForSegment(segment.item)}: ${segment.count.toLocaleString()} (${Math.round(segment.percentage * 100)}%) ${index + 1}`
}

function legendColor(index: number): string {
  return ['#2563eb', '#10b981', '#f43f5e', '#8b5cf6', '#f59e0b'][index % 5] ?? '#2563eb'
}

function showTooltip(index: number) {
  tooltipIndex.value = index
}

function hideTooltip(index: number) {
  if (tooltipIndex.value === index) tooltipIndex.value = null
}
</script>

<style scoped>
.dns-donut-segment:focus-visible {
  outline: none;
  stroke: #1d4ed8;
  stroke-width: 3;
}

@media (prefers-reduced-motion: reduce) {
  .dns-donut-segment {
    transition: none !important;
  }
}
</style>
