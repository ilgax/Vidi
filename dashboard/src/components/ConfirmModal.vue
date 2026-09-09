<template>
  <UiDialog v-if="s" :label="s.message" @close="cancel">
    <p class="text-sm text-slate-800 dark:text-slate-200 mb-5">{{ s.message }}</p>
    <div class="flex justify-end space-x-3">
      <button @click="cancel" class="btn-secondary">{{ s.cancelLabel }}</button>
      <button @click="ok" class="btn-danger">{{ s.okLabel }}</button>
    </div>
  </UiDialog>
</template>

<script setup lang="ts">
import { useConfirmState } from '../composables/useConfirm'
import UiDialog from './UiDialog.vue'

const s = useConfirmState()

function ok() {
  const resolve = s.value?.resolve
  s.value = null
  resolve?.(true)
}

function cancel() {
  const resolve = s.value?.resolve
  s.value = null
  resolve?.(false)
}
</script>
