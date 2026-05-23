<template>
  <Transition name="modal">
    <div v-if="s" class="fixed inset-0 z-50 flex items-center justify-center bg-black/40" @click.self="cancel">
      <div class="bg-white dark:bg-gray-800 rounded-lg shadow-xl border border-gray-200 dark:border-gray-700 p-6 w-80 max-w-[90vw]">
        <p class="text-sm text-gray-800 dark:text-gray-200 mb-4">{{ s.message }}</p>
        <div class="flex justify-end space-x-3">
          <button
            @click="cancel"
            class="px-3 py-1.5 text-xs font-medium border border-gray-200 dark:border-gray-600 rounded text-gray-600 dark:text-gray-400 hover:bg-gray-50 dark:hover:bg-gray-700"
          >{{ s.cancelLabel }}</button>
          <button
            @click="ok"
            class="px-3 py-1.5 text-xs font-medium bg-red-600 text-white rounded hover:bg-red-700"
          >{{ s.okLabel }}</button>
        </div>
      </div>
    </div>
  </Transition>
</template>

<script setup lang="ts">
import { useConfirmState } from '../composables/useConfirm'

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
