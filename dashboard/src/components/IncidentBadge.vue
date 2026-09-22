<template>
  <span
    v-if="count || error"
    class="ml-2 rounded-full bg-rose-100 text-rose-700 dark:bg-rose-900/40 dark:text-rose-300 px-2 py-0.5 text-xs"
    :aria-label="error ? $t('app.not_available') : `${count}`"
    >{{ count ?? '?' }}<span v-if="error && count !== null" aria-hidden="true"> · ?</span></span
  >
</template>
<script setup lang="ts">
import {computed} from 'vue'
import {useIncidentCounts} from '../composables/useIncidentCounts'
const props = defineProps<{audience: 'teacher' | 'dev'}>()
const {counts, error} = useIncidentCounts()
const count = computed(() => counts.value?.[props.audience] ?? null)
</script>
