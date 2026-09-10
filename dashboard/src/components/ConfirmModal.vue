<template>
  <UiDialog v-if="s" :label="s.message" @close="cancel">
    <p class="text-sm text-slate-800 dark:text-slate-200 mb-5">{{ s.message }}</p>
    <label v-if="s.requiredText !== undefined" class="block text-sm mb-5">
      {{ s.inputLabel }}
      <input v-model="typedText" class="input mt-2 w-full" type="text" autocomplete="off" />
    </label>
    <div class="flex justify-end space-x-3">
      <button @click="cancel" class="btn-secondary">{{ s.cancelLabel }}</button>
      <button @click="ok" :disabled="!canConfirm" class="btn-danger">{{ s.okLabel }}</button>
    </div>
  </UiDialog>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useConfirmState } from '../composables/useConfirm'
import UiDialog from './UiDialog.vue'

const s = useConfirmState()
const typedText = ref('')
watch(s, () => { typedText.value = '' }, { flush: 'sync' })
const canConfirm = computed(() => s.value?.requiredText === undefined || typedText.value === s.value.requiredText)

function ok() {
  if (!canConfirm.value) return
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
