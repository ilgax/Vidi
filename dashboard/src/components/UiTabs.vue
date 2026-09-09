<template>
  <div class="section-tabs" role="tablist" :aria-label="label" @keydown="navigate">
    <button v-for="tab in tabs" :id="`${id}-${tab.id}`" :key="tab.id" type="button" role="tab" :aria-selected="modelValue === tab.id" :aria-controls="`${id}-panel`" :tabindex="modelValue === tab.id ? 0 : -1" @click="emit('update:modelValue', tab.id)">{{ tab.label }}</button>
  </div>
</template>
<script setup lang="ts">
const props = defineProps<{ id: string; label: string; modelValue: string; tabs: { id: string; label: string }[] }>()
const emit = defineEmits<{ 'update:modelValue': [id: string] }>()
function navigate(event: KeyboardEvent) {
  if (!['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(event.key)) return
  event.preventDefault()
  const index = props.tabs.findIndex(tab => tab.id === props.modelValue)
  const next = event.key === 'Home' ? 0 : event.key === 'End' ? props.tabs.length - 1 : (index + (event.key === 'ArrowRight' ? 1 : -1) + props.tabs.length) % props.tabs.length
  emit('update:modelValue', props.tabs[next]!.id)
  ;(event.currentTarget as HTMLElement).querySelectorAll<HTMLButtonElement>('button')[next]?.focus()
}
</script>
