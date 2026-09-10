<template>
  <span class="domain-icon" aria-hidden="true">
    <img v-if="icon && !failed" :src="icon" alt="" width="24" height="24" loading="lazy" @error="failed = true" />
    <UiIcon v-else name="globe" />
  </span>
</template>

<script setup lang="ts">
import {ref, watch} from 'vue'
import UiIcon from './UiIcon.vue'
import {acquireDomainIcon} from '../domainIcons'
const props = defineProps<{domain: string}>()
const failed = ref(false)
const icon = ref<string | null>(null)
watch(() => props.domain, async (domain, _, onCleanup) => {
  failed.value = false
  icon.value = null
  let active = true
  const request = acquireDomainIcon(domain)
  onCleanup(() => { active = false; request.release() })
  const url = await request.url
  if (active) icon.value = url
}, {immediate: true})
</script>

<style scoped>
.domain-icon { display: inline-flex; align-items: center; justify-content: center; width: 24px; height: 24px; flex: 0 0 24px; }
.domain-icon img { width: 24px; height: 24px; object-fit: contain; border-radius: 5px; }
.domain-icon :deep(svg) { width: 20px; height: 20px; color: var(--muted); }
</style>
