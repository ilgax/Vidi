<template>
  <BreakdownPie
    class="dns-breakdown-pie"
    :slices="slices"
    :total="geometry.total"
    :selected-keys="selectedKeys"
    :labels="labels"
    @select="selectSegment"
  />
</template>

<script setup lang="ts">
import {computed} from 'vue'
import BreakdownPie from './BreakdownPie.vue'
import {buildDnsPieGeometry} from './dnsBreakdownMath'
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
const geometry = computed(() => buildDnsPieGeometry(props.breakdown))
const slices = computed(() => geometry.value.items.map(slice => ({
  ...slice,
  label: props.labelForSegment(slice.item),
  tooltip: props.formatTooltip(slice.item, geometry.value.total),
})))
const selectedKeys = computed(() => geometry.value.items.filter(slice =>
  sameBreakdownSelection(props.activeSegment, slice.selection)).map(slice => slice.key))
function selectSegment(key: string) {
  const slice = geometry.value.items.find(slice => slice.key === key)
  if (slice) emit('select-segment', slice.selection)
}
</script>
