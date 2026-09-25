<template>
  <section class="rounded-lg bg-slate-100 p-4 dark:bg-slate-800 space-y-2">
    <h3 class="font-semibold">{{ incident.details?.host_name }}</h3>
    <p class="text-sm">{{ $t('incidents.runner_missing.explanation') }}</p>
  </section>
</template>

<script setup lang="ts">
import type { Incident } from '../incidents'
defineProps<{ incident: Incident }>()
</script>
