<template>
  <Transition name="modal">
    <div v-if="s" class="fixed inset-0 z-50 flex items-center justify-center bg-slate-900/50 backdrop-blur-sm" @click.self="cancel">
      <div class="bg-white dark:bg-slate-900 rounded-xl shadow-xl border border-slate-200 dark:border-slate-800 p-6 w-80 max-w-[90vw]">
        <p class="text-sm text-slate-800 dark:text-slate-200 mb-5">{{ s.message }}</p>
        <div class="flex justify-end space-x-3">
          <button
            @click="cancel"
            class="px-3 py-1.5 text-xs font-medium border border-slate-300 dark:border-slate-600 rounded-lg text-slate-600 dark:text-slate-400 hover:bg-slate-50 dark:hover:bg-slate-800 transition-colors"
          >{{ s.cancelLabel }}</button>
          <button
            @click="ok"
            class="px-3 py-1.5 text-xs font-medium bg-rose-600 text-white rounded-lg hover:bg-rose-700 transition-colors shadow-sm"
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
