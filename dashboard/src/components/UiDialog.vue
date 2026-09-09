<template>
  <Teleport to="body">
    <dialog ref="dialog" :class="['ui-dialog', { 'ui-drawer': drawer }]" :aria-label="label" @cancel.prevent="emit('close')" @click="backdrop">
      <div class="ui-dialog-content"><slot /></div>
    </dialog>
  </Teleport>
</template>
<script setup lang="ts">
import { onMounted, onUnmounted, ref } from 'vue'
defineProps<{ label: string; drawer?: boolean }>()
const emit = defineEmits<{ close: [] }>()
const dialog = ref<HTMLDialogElement>()
let previous: HTMLElement | null = null, overflow = ''
function backdrop(e: MouseEvent) {
  if (e.target !== dialog.value) return
  const rect = dialog.value.getBoundingClientRect()
  if (e.clientX < rect.left || e.clientX > rect.right || e.clientY < rect.top || e.clientY > rect.bottom) emit('close')
}
onMounted(() => {
  previous = document.activeElement as HTMLElement
  overflow = document.body.style.overflow
  dialog.value?.showModal()
  document.body.style.overflow = 'hidden'
})
onUnmounted(() => {
  dialog.value?.close()
  document.body.style.overflow = overflow
  if (previous?.isConnected) previous.focus()
})
</script>
