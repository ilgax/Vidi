<template>
  <span
    v-if="count"
    class="ml-2 rounded-full bg-rose-100 text-rose-700 dark:bg-rose-900/40 dark:text-rose-300 px-2 py-0.5 text-xs"
    :aria-label="`${count}`"
    >{{ count }}</span
  >
</template>
<script setup lang="ts">
import {computed} from 'vue'
import {useIncidentCounts} from '../composables/useIncidentCounts'
const props = defineProps<{audience: 'teacher' | 'dev'}>()
const {counts} = useIncidentCounts()
const count = computed(() => counts.value?.[props.audience] ?? 0)
</script>
