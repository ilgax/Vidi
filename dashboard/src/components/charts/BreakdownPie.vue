<template>
  <section class="breakdown-pie" role="group" :aria-labelledby="titleId" :aria-describedby="descriptionId">
    <span :id="titleId" class="sr-only">{{ labels.title }}</span>
    <span :id="descriptionId" class="sr-only">{{ labels.description }}</span>
    <span v-if="slices.length" class="sr-only">{{ labels.total }}: {{ formatValue(total) }}</span>

    <div v-if="slices.length" class="breakdown-layout">
      <div class="breakdown-visual">
        <svg viewBox="0 0 240 240" class="breakdown-chart" role="group" :aria-label="labels.title">
          <path
            v-for="(slice, index) in slices"
            :key="slice.key"
            :d="slice.path"
            :fill="sliceColor(index)"
            class="breakdown-slice"
            :class="{ 'is-highlighted': highlightedKey === slice.key, 'is-muted': highlightedKey && highlightedKey !== slice.key }"
            :style="{ '--offset-x': `${slice.offsetX}px`, '--offset-y': `${slice.offsetY}px` }"
            role="button"
            tabindex="0"
            :aria-label="slice.tooltip"
            :aria-pressed="selectedKeys.includes(slice.key)"
            @pointerenter="hoveredKey = slice.key"
            @pointerleave="hoveredKey = null"
            @focus="focusedKey = slice.key"
            @blur="focusedKey = null"
            @click="emit('select', slice.key)"
            @keydown.enter.prevent="emit('select', slice.key)"
            @keydown.space.prevent="emit('select', slice.key)"
          ><title>{{ slice.tooltip }}</title></path>
        </svg>
        <div class="breakdown-readout" aria-hidden="true">
          <strong>{{ formatValue(highlightedSlice?.count ?? total) }}</strong>
          <span>{{ highlightedSlice ? highlightedSlice.label : labels.total }}<template v-if="highlightedSlice"> · {{ percentageLabel(highlightedSlice) }}</template></span>
        </div>
      </div>

      <ul class="breakdown-legend" :aria-label="labels.title">
        <li v-for="(slice, index) in slices" :key="slice.key">
          <button
            type="button"
            class="breakdown-legend-button"
            :class="{ 'is-highlighted': highlightedKey === slice.key, 'is-selected': selectedKeys.includes(slice.key) }"
            :aria-pressed="selectedKeys.includes(slice.key)"
            :aria-label="slice.tooltip"
            :title="slice.tooltip"
            @pointerenter="hoveredKey = slice.key"
            @pointerleave="hoveredKey = null"
            @focus="focusedKey = slice.key"
            @blur="focusedKey = null"
            @click="emit('select', slice.key)"
          >
            <span class="breakdown-legend-name"><i aria-hidden="true" :style="{ backgroundColor: sliceColor(index) }"></i><span :title="slice.label">{{ slice.label }}</span></span>
            <span class="breakdown-legend-values"><strong>{{ formatValue(slice.count) }}</strong><span>{{ percentageLabel(slice) }}</span></span>
          </button>
        </li>
      </ul>
    </div>
    <div v-else class="empty-state" role="status">{{ labels.empty }}</div>
  </section>
</template>

<script setup lang="ts">
import {computed, ref, useId} from 'vue'
import type {PieSlice} from './pieGeometry'

const props = withDefaults(defineProps<{
  slices: readonly PieSlice[]
  total: number
  selectedKeys: readonly string[]
  labels: { title: string; description: string; total: string; empty: string }
  formatValue?: (value: number) => string
}>(), {formatValue: (value: number) => value.toLocaleString()})
const emit = defineEmits<{ select: [key: string] }>()
const titleId = useId(), descriptionId = useId()
const hoveredKey = ref<string | null>(null), focusedKey = ref<string | null>(null)
const highlightedKey = computed(() => [hoveredKey.value, focusedKey.value, ...props.selectedKeys]
  .find(key => props.slices.some(slice => slice.key === key)))
const highlightedSlice = computed(() => props.slices.find(slice => slice.key === highlightedKey.value))
const colors = ['#3f7a5d', '#5b7c99', '#d9a441', '#8a6a9a', '#c47a6a', '#5f9a93', '#9aa35a']
function sliceColor(index: number): string { return colors[index % colors.length]! }
function percentageLabel(slice: PieSlice): string { return `${Math.round(slice.percentage * 100)}%` }
</script>

<style scoped>
.breakdown-pie { container-type: inline-size; }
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
.breakdown-legend { display: grid; grid-template-columns: minmax(0, 1fr); gap: 3px; min-width: 0; }
.breakdown-legend > li { min-width: 0; }
.breakdown-legend-button { width: 100%; display: flex; align-items: center; justify-content: space-between; gap: 12px; padding: 10px; border-radius: 6px; color: var(--muted); font-size: 12px; text-align: left; transition: background 180ms; }
.breakdown-legend-button.is-highlighted { background: var(--surface-subtle); color: var(--ink); }
.breakdown-legend-button.is-selected { box-shadow: inset 2px 0 var(--accent); }
.breakdown-legend-name { min-width: 0; display: flex; align-items: center; gap: 8px; overflow-wrap: anywhere; }
.breakdown-legend-name > span { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.breakdown-legend-button:focus-visible { outline: 2px solid var(--ink); outline-offset: 2px; }
.breakdown-legend-name i { width: 8px; height: 8px; border-radius: 2px; flex: 0 0 auto; }
.breakdown-legend-values { display: grid; gap: 1px; flex: 0 0 auto; text-align: right; font-variant-numeric: tabular-nums; }
.breakdown-legend-values strong { color: var(--ink); font-weight: 550; }
@container (max-width: 380px) {
  .breakdown-layout { grid-template-columns: minmax(0, 1fr); gap: 12px; }
  .breakdown-chart { max-width: 210px; }
  .breakdown-legend-values { display: flex; gap: 12px; }
}
@media (prefers-reduced-motion: reduce) {
  .breakdown-slice, .breakdown-legend-button { transition: none; }
  .breakdown-slice.is-highlighted { transform: none; filter: none; }
}
</style>
