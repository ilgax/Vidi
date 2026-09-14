<template>
  <dl class="grid sm:grid-cols-2 gap-2 text-sm">
    <template v-for="(value, key) in evidence" :key="key">
      <dt class="text-slate-500 break-words">{{ String(key).replaceAll('_', ' ') }}</dt>
      <dd class="break-all min-w-0">
        <details v-if="value !== null && typeof value === 'object'">
          <summary class="cursor-pointer">{{ tr ? 'Ham kanıt' : 'Raw evidence' }}</summary>
          <pre class="text-xs whitespace-pre-wrap mt-2">{{ JSON.stringify(value, null, 2) }}</pre>
        </details>
        <span v-else>{{ value ?? (tr ? 'Kayıtlı değer yok' : 'No recorded value') }}</span>
      </dd>
    </template>
  </dl>
</template>
<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
defineProps<{ evidence: Record<string, unknown> }>()
const { locale } = useI18n()
const tr = computed(() => locale.value === 'tr')
</script>
