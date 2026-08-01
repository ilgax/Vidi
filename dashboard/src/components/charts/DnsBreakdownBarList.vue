<template>
  <section
    class="dns-breakdown-bar-list"
    role="group"
    :aria-labelledby="titleId"
    :aria-describedby="descriptionId"
    :data-reduced-motion="reducedMotion ? 'true' : 'false'"
  >
    <span :id="titleId" class="sr-only">{{ labels.title }}</span>
    <span :id="descriptionId" class="sr-only">{{ labels.description }}</span>

    <div v-if="geometry.items.length > 0" class="space-y-3">
      <div class="flex items-baseline justify-between gap-3">
        <span class="text-xs font-medium text-slate-500 dark:text-slate-400">{{ labels.total }}</span>
        <span class="text-sm font-semibold tabular-nums text-slate-900 dark:text-white">{{ geometry.total.toLocaleString() }}</span>
      </div>

      <div
        class="flex h-2 w-full overflow-hidden rounded-full bg-slate-100 dark:bg-slate-800"
        aria-hidden="true"
      >
        <span
          v-for="(segment, index) in geometry.items"
          :key="segment.key"
          class="h-full shrink-0"
          :style="{width: `${segment.width}%`, backgroundColor: barColor(index)}"
        ></span>
      </div>

      <p :id="summaryId" class="sr-only">{{ screenReaderSummary }}</p>

      <ul class="grid gap-1.5" :aria-label="labels.title">
        <li v-for="(segment, index) in geometry.items" :key="segment.key">
          <button
            type="button"
            class="flex w-full items-center justify-between gap-3 rounded-md px-2 py-1.5 text-left text-xs focus:outline-none focus-visible:ring-2 focus-visible:ring-blue-500 focus-visible:ring-offset-2 dark:focus-visible:ring-offset-slate-900 motion-reduce:transition-none"
            :class="isSelected(segment.selection)
              ? 'bg-blue-50 text-slate-900 dark:bg-blue-500/15 dark:text-white'
              : 'text-slate-600 hover:bg-slate-50 dark:text-slate-300 dark:hover:bg-slate-800/60'"
            :aria-pressed="isSelected(segment.selection)"
            :aria-label="segmentLabel(segment)"
            :title="formatTooltip(segment.item, geometry.total)"
            :data-testid="`dns-breakdown-row-${index}`"
            @click="selectSegment(segment.selection)"
          >
            <span class="inline-flex min-w-0 items-center gap-2">
              <span
                class="h-2.5 w-2.5 shrink-0 rounded-sm"
                aria-hidden="true"
                :style="{backgroundColor: barColor(index)}"
              ></span>
              <span class="truncate">{{ labelForSegment(segment.item) }}</span>
            </span>
            <span class="ml-3 inline-flex shrink-0 items-baseline gap-2 tabular-nums">
              <span class="font-semibold">{{ segment.count.toLocaleString() }}</span>
              <span class="text-slate-500 dark:text-slate-400">{{ percentageLabel(segment) }}</span>
            </span>
          </button>
        </li>
      </ul>
    </div>

    <div
      v-else
      class="rounded-md border border-dashed border-slate-200 bg-slate-50 px-3 py-4 text-center text-xs text-slate-500 dark:border-slate-700 dark:bg-slate-800/40 dark:text-slate-400"
      role="status"
    >
      {{ labels.empty }}
      <span class="sr-only">{{ screenReaderSummary }}</span>
    </div>
  </section>
</template>

<script setup lang="ts">
import {computed} from 'vue'
import {
  buildDnsBreakdownGeometry,
  type DnsBreakdownBarItem,
} from './dnsBreakdownMath'
import type {DnsBreakdownItem, DnsBreakdownSelection} from './types'
import {sameBreakdownSelection} from './dnsChartMath'
import {useReducedMotion} from './useReducedMotion'

interface DnsBreakdownBarLabels {
  title: string
  description: string
  total: string
  empty: string
}

const props = defineProps<{
  breakdown: readonly DnsBreakdownItem[]
  activeSegment: DnsBreakdownSelection | null
  labels: DnsBreakdownBarLabels
  labelForSegment: (segment: DnsBreakdownItem) => string
  formatTooltip: (segment: DnsBreakdownItem, total: number) => string
}>()

const emit = defineEmits<{
  (event: 'select-segment', selection: DnsBreakdownSelection): void
}>()

let instanceCount = 0
const instanceId = ++instanceCount
const titleId = `dns-breakdown-title-${instanceId}`
const descriptionId = `dns-breakdown-description-${instanceId}`
const summaryId = `dns-breakdown-summary-${instanceId}`
const reducedMotion = useReducedMotion()
const geometry = computed(() => buildDnsBreakdownGeometry(props.breakdown))

const barColors = ['#2563eb', '#0f766e', '#be123c', '#7c3aed', '#b45309']

function barColor(index: number): string {
  return barColors[index % barColors.length] ?? '#2563eb'
}

function isSelected(selection: DnsBreakdownSelection): boolean {
  return sameBreakdownSelection(props.activeSegment, selection)
}

function percentageLabel(segment: DnsBreakdownBarItem): string {
  return `${Math.round(segment.percentage * 100)}%`
}

function segmentLabel(segment: DnsBreakdownBarItem): string {
  return `${props.labelForSegment(segment.item)}: ${segment.count.toLocaleString()} (${percentageLabel(segment)})`
}

function selectSegment(selection: DnsBreakdownSelection) {
  emit('select-segment', selection)
}

const screenReaderSummary = computed(() => geometry.value.items.length === 0
  ? `${props.labels.title}: ${props.labels.empty}`
  : geometry.value.items.map(segmentLabel).join('; '))
</script>
