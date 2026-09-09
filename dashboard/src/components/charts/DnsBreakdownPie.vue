<template>
  <section class="dns-breakdown-pie" role="group" :aria-labelledby="titleId" :aria-describedby="descriptionId">
    <span :id="titleId" class="sr-only">{{ labels.title }}</span>
    <span :id="descriptionId" class="sr-only">{{ labels.description }}</span>

    <div v-if="geometry.items.length" class="breakdown-layout">
      <div class="breakdown-visual">
        <svg viewBox="0 0 240 240" class="breakdown-chart" role="group" :aria-label="labels.title">
          <path
            v-for="(slice, index) in geometry.items"
            :key="slice.key"
            :d="slice.path"
            :fill="sliceColor(index)"
            class="breakdown-slice"
            :class="{ 'is-highlighted': highlightedKey === slice.key, 'is-muted': highlightedKey && highlightedKey !== slice.key }"
            :style="{ '--offset-x': `${slice.offsetX}px`, '--offset-y': `${slice.offsetY}px` }"
            role="button"
            tabindex="0"
            :aria-label="formatTooltip(slice.item, geometry.total)"
            :aria-pressed="isSelected(slice.selection)"
            @pointerenter="hoveredKey = slice.key"
            @pointerleave="hoveredKey = null"
            @focus="focusedKey = slice.key"
            @blur="focusedKey = null"
            @click="emit('select-segment', slice.selection)"
            @keydown.enter.prevent="emit('select-segment', slice.selection)"
            @keydown.space.prevent="emit('select-segment', slice.selection)"
          />
        </svg>
        <div class="breakdown-readout" aria-hidden="true">
          <strong>{{ (highlightedSlice?.count ?? geometry.total).toLocaleString() }}</strong>
          <span>{{ highlightedSlice ? labelForSegment(highlightedSlice.item) : labels.total }}<template v-if="highlightedSlice"> · {{ percentageLabel(highlightedSlice) }}</template></span>
        </div>
      </div>

      <ul class="breakdown-legend" :aria-label="labels.title">
        <li v-for="(slice, index) in geometry.items" :key="slice.key">
          <button
            type="button"
            class="breakdown-legend-button"
            :class="{ 'is-highlighted': highlightedKey === slice.key, 'is-selected': isSelected(slice.selection) }"
            :aria-pressed="isSelected(slice.selection)"
            :aria-label="formatTooltip(slice.item, geometry.total)"
            @pointerenter="hoveredKey = slice.key"
            @pointerleave="hoveredKey = null"
            @focus="focusedKey = slice.key"
            @blur="focusedKey = null"
            @click="emit('select-segment', slice.selection)"
          >
            <span class="breakdown-legend-name"><i aria-hidden="true" :style="{ backgroundColor: sliceColor(index) }"></i><span>{{ labelForSegment(slice.item) }}</span></span>
            <span class="breakdown-legend-values"><strong>{{ slice.count.toLocaleString() }}</strong><span>{{ percentageLabel(slice) }}</span></span>
          </button>
        </li>
      </ul>
    </div>
    <div v-else class="empty-state" role="status">{{ labels.empty }}</div>
  </section>
</template>

<script setup lang="ts">
import {computed, ref, useId} from 'vue'
import {buildDnsPieGeometry, type DnsPieSlice} from './dnsBreakdownMath'
import {sameBreakdownSelection} from './dnsChartMath'
import type {DnsBreakdownItem, DnsBreakdownSelection} from './types'

const props = defineProps<{
  breakdown: readonly DnsBreakdownItem[]
  activeSegment: DnsBreakdownSelection | null
  labels: { title: string; description: string; total: string; empty: string }
  labelForSegment: (segment: DnsBreakdownItem) => string
  formatTooltip: (segment: DnsBreakdownItem, total: number) => string
}>()
const emit = defineEmits<{ 'select-segment': [selection: DnsBreakdownSelection] }>()
const titleId = useId(), descriptionId = useId()
const hoveredKey = ref<string | null>(null), focusedKey = ref<string | null>(null)
const geometry = computed(() => buildDnsPieGeometry(props.breakdown))
const highlightedKey = computed(() => hoveredKey.value ?? focusedKey.value ?? geometry.value.items.find(slice => isSelected(slice.selection))?.key)
const highlightedSlice = computed(() => geometry.value.items.find(slice => slice.key === highlightedKey.value))
const colors = ['#3b8f72', '#759dcc', '#c5a263', '#9a83ba', '#ba7772', '#639a9d', '#8b9e68']
function sliceColor(index: number): string { return colors[index % colors.length]! }
function isSelected(selection: DnsBreakdownSelection): boolean { return sameBreakdownSelection(props.activeSegment, selection) }
function percentageLabel(slice: DnsPieSlice): string { return `${Math.round(slice.percentage * 100)}%` }
</script>

<style scoped>
.dns-breakdown-pie { container-type: inline-size; }
.breakdown-layout { display: grid; grid-template-columns: minmax(140px, .9fr) minmax(0, 1.1fr); align-items: center; gap: 16px; }
.breakdown-visual { min-width: 0; text-align: center; }
.breakdown-chart { width: 100%; max-width: 240px; margin: 0 auto; overflow: visible; }
.breakdown-slice { cursor: pointer; stroke: var(--surface); stroke-width: 2; stroke-linejoin: round; transform-origin: 120px 120px; transition: transform 220ms cubic-bezier(.2,.8,.2,1), opacity 180ms, filter 220ms; }
.breakdown-slice.is-highlighted { transform: translate(var(--offset-x), var(--offset-y)) scale(1.02); filter: drop-shadow(0 3px 4px #001c1826); }
.breakdown-slice.is-muted { opacity: .45; }
.breakdown-slice:focus-visible { outline: none; stroke: var(--ink); stroke-width: 3; }
.breakdown-readout { display: grid; gap: 3px; min-height: 56px; padding: 4px 0 0; }
.breakdown-readout strong { color: var(--ink); font-size: 25px; font-weight: 550; letter-spacing: -.04em; line-height: 1.2; font-variant-numeric: tabular-nums; }
.breakdown-readout span { color: var(--muted); font-size: 12px; overflow-wrap: anywhere; }
.breakdown-legend { display: grid; gap: 3px; min-width: 0; }
.breakdown-legend-button { width: 100%; display: flex; align-items: center; justify-content: space-between; gap: 12px; padding: 10px; border-radius: 6px; color: var(--muted); font-size: 12px; text-align: left; transition: background 180ms; }
.breakdown-legend-button.is-highlighted { background: var(--surface-subtle); color: var(--ink); }
.breakdown-legend-button.is-selected { box-shadow: inset 2px 0 var(--accent); }
.breakdown-legend-name { min-width: 0; display: flex; align-items: center; gap: 8px; overflow-wrap: anywhere; }
.breakdown-legend-name i { width: 8px; height: 8px; border-radius: 2px; flex: 0 0 auto; }
.breakdown-legend-values { display: grid; gap: 1px; flex: 0 0 auto; text-align: right; font-variant-numeric: tabular-nums; }
.breakdown-legend-values strong { color: var(--ink); font-weight: 550; }
@container (max-width: 380px) {
  .breakdown-layout { grid-template-columns: 1fr; gap: 12px; }
  .breakdown-chart { max-width: 210px; }
  .breakdown-legend-values { display: flex; gap: 12px; }
}
@media (prefers-reduced-motion: reduce) {
  .breakdown-slice, .breakdown-legend-button { transition: none; }
  .breakdown-slice.is-highlighted { transform: none; filter: none; }
}
</style>
