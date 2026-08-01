<template>
  <div
    class="min-w-0 max-w-full overflow-hidden"
    :data-reduced-motion="reducedMotion ? 'true' : 'false'"
  >
    <p
      v-if="items.length === 0"
      class="rounded-md border border-dashed border-slate-200 bg-slate-50 px-4 py-5 text-sm italic text-slate-500 dark:border-slate-700 dark:bg-slate-800/40 dark:text-slate-400"
    >
      {{ labels.empty }}
    </p>

    <template v-else>
      <svg
        class="block h-auto w-full max-w-full"
        :viewBox="`0 0 ${VIEWBOX_WIDTH} ${chartHeight}`"
        preserveAspectRatio="xMinYMin meet"
        role="group"
        :aria-labelledby="`${titleId} ${descriptionId}`"
      >
        <title :id="titleId">{{ labels.title }}</title>
        <desc :id="descriptionId">{{ labels.description }}</desc>
        <g v-for="(item, index) in items" :key="item.id" :transform="`translate(0 ${rowY(index)})`">
          <title>{{ barTooltip(item) }}</title>
          <text
            x="12"
            y="23"
            class="fill-slate-700 text-[13px] font-medium dark:fill-slate-200"
          >
            {{ compactLabel(item.label) }}
          </text>

          <rect
            :x="BAR_X"
            y="6"
            :width="BAR_WIDTH"
            height="22"
            rx="5"
            class="fill-slate-100 dark:fill-slate-800"
          />
          <rect
            :x="BAR_X"
            y="6"
            :width="barWidth(item.percentage)"
            height="22"
            rx="5"
            :class="[
              reducedMotion ? '' : 'transition-all duration-200',
              item.isOtherApps ? 'fill-cyan-600 dark:fill-cyan-400' : 'fill-brand-600 dark:fill-brand-400',
            ]"
          />
          <text
            x="628"
            y="23"
            text-anchor="end"
            class="fill-slate-500 text-[12px] font-semibold tabular-nums dark:fill-slate-400"
          >
            {{ formatPercentage(item.percentage) }}
          </text>

          <rect
            :x="BAR_X"
            y="2"
            :width="BAR_WIDTH"
            height="30"
            rx="7"
            tabindex="0"
            role="button"
            :aria-pressed="selectedId === item.id"
            :aria-label="barAriaLabel(item)"
            :aria-describedby="activeItem?.id === item.id ? tooltipId : undefined"
            :class="[
              'horizontal-bar-hit cursor-pointer fill-transparent outline-none focus-visible:stroke-2 focus-visible:stroke-slate-900 dark:focus-visible:stroke-white',
              reducedMotion ? '' : 'transition-[stroke,stroke-width] duration-150',
              selectedId === item.id ? 'stroke-slate-900 stroke-2 dark:stroke-white' : 'stroke-transparent',
            ]"
            @mouseenter="hoveredId = item.id"
            @mouseleave="clearHoveredItem(item.id)"
            @focus="focusedId = item.id"
            @blur="clearFocusedItem(item.id)"
            @click="selectItem(item.id)"
            @keydown.enter.prevent="selectItem(item.id)"
            @keydown.space.prevent="selectItem(item.id)"
          />
        </g>
      </svg>

      <p
        v-if="activeItem"
        :id="tooltipId"
        role="status"
        aria-live="polite"
        class="mt-3 flex max-w-full flex-wrap items-baseline gap-x-2 gap-y-1 rounded-md border border-slate-200 bg-slate-50 px-3 py-2 text-xs text-slate-600 shadow-sm dark:border-slate-700 dark:bg-slate-800/70 dark:text-slate-300"
      >
        <span class="font-semibold text-slate-800 dark:text-slate-100">{{ activeItem.label }}</span>
        <span class="tabular-nums">{{ formatDuration(activeItem.durationMs) }}</span>
        <span class="tabular-nums">{{ labels.percent }}: {{ formatPercentage(activeItem.percentage) }}</span>
        <span v-if="selectedId === activeItem.id" class="font-medium text-brand-700 dark:text-brand-300">{{ labels.selected }}</span>
      </p>

      <ul class="sr-only">
        <li v-for="item in items" :key="`text-${item.id}`">
          {{ item.label }}: {{ formatDuration(item.durationMs) }}. {{ labels.percent }}: {{ formatPercentage(item.percentage) }}.
        </li>
      </ul>
    </template>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, useId } from 'vue'
import { useReducedMotion } from './useReducedMotion'

export interface HorizontalBarChartItem {
  id: string
  label: string
  durationMs: number
  percentage: number
  isOtherApps?: boolean
}

export interface HorizontalBarChartLabels {
  title: string
  description: string
  empty: string
  percent: string
  selected: string
}

const VIEWBOX_WIDTH = 640
const BAR_X = 196
const BAR_WIDTH = 356
const ROW_HEIGHT = 38
const CHART_PADDING = 4
const MAX_LABEL_LENGTH = 24

const props = withDefaults(defineProps<{
  items: readonly HorizontalBarChartItem[]
  labels: HorizontalBarChartLabels
  selectedId?: string | null
  formatDuration: (milliseconds: number) => string
}>(), {
  selectedId: null,
})

const emit = defineEmits<{
  select: [id: string]
}>()

const instanceId = useId()
const titleId = `horizontal-bar-chart-title-${instanceId}`
const descriptionId = `horizontal-bar-chart-description-${instanceId}`
const tooltipId = `horizontal-bar-chart-tooltip-${instanceId}`
const focusedId = ref<string | null>(null)
const hoveredId = ref<string | null>(null)
const reducedMotion = useReducedMotion()

const chartHeight = computed(() => Math.max(ROW_HEIGHT + CHART_PADDING, props.items.length * ROW_HEIGHT + CHART_PADDING))
const activeItem = computed(() => {
  const activeId = focusedId.value ?? hoveredId.value
  return props.items.find((item) => item.id === activeId) ?? null
})

function rowY(index: number): number {
  return index * ROW_HEIGHT
}

function barWidth(percentage: number): number {
  return (safePercentage(percentage) / 100) * BAR_WIDTH
}

function formatPercentage(percentage: number): string {
  const safe = safePercentage(percentage)
  return `${safe % 1 === 0 ? safe.toFixed(0) : safe.toFixed(1)}%`
}

function compactLabel(label: string): string {
  return label.length > MAX_LABEL_LENGTH ? `${label.slice(0, MAX_LABEL_LENGTH - 1)}…` : label
}

function barAriaLabel(item: HorizontalBarChartItem): string {
  return barTooltip(item)
}

function barTooltip(item: HorizontalBarChartItem): string {
  return `${item.label}: ${props.formatDuration(item.durationMs)}. ${props.labels.percent}: ${formatPercentage(item.percentage)}.`
}

function selectItem(id: string): void {
  emit('select', id)
}

function clearFocusedItem(id: string): void {
  if (focusedId.value === id) focusedId.value = null
}

function clearHoveredItem(id: string): void {
  if (hoveredId.value === id) hoveredId.value = null
}

function safePercentage(value: number): number {
  if (!Number.isFinite(value)) return 0
  return Math.min(100, Math.max(0, value))
}
</script>
