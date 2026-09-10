<template>
  <BreakdownPie
    class="screen-time-pie"
    :slices="slices"
    :total="total"
    :selected-keys="selectedId ? [selectedId] : []"
    :labels="labels"
    :format-value="formatDuration"
    @select="emit('select', $event)"
  />
</template>

<script setup lang="ts">
import {computed} from 'vue'
import BreakdownPie from './BreakdownPie.vue'
import {withPiePaths} from './pieGeometry'
import type {ScreenTimeChartItem} from './screenTimeChartMath'

const props = defineProps<{
  items: readonly ScreenTimeChartItem[]
  selectedId: string | null
  labels: {title: string; description: string; total: string; empty: string}
  formatDuration: (value: number) => string
}>()
const emit = defineEmits<{select: [id: string]}>()
const total = computed(() => props.items.reduce((sum, item) => sum + item.durationMs, 0))
const slices = computed(() => withPiePaths(props.items.map(item => ({
  key: item.id,
  label: item.label,
  count: item.durationMs,
  percentage: item.percentage / 100,
  tooltip: `${item.label}: ${props.formatDuration(item.durationMs)} (${Math.round(item.percentage)}%)`,
}))))
</script>
