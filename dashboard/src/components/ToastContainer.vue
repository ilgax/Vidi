<template>
  <div class="fixed bottom-5 right-5 z-50 flex flex-col-reverse gap-2 max-w-sm">
    <TransitionGroup name="toast">
      <div
        v-for="t in toasts"
        :key="t.id"
        class="px-4 py-3 rounded-lg shadow-lg text-sm cursor-pointer"
        :class="{
          'bg-red-600 text-white': t.type === 'error',
          'bg-green-600 text-white': t.type === 'success',
          'bg-gray-800 dark:bg-gray-200 text-white dark:text-gray-900': t.type === 'info',
        }"
        @click="remove(t.id)"
      >
        {{ t.message }}
      </div>
    </TransitionGroup>
  </div>
</template>

<script setup lang="ts">
import { useToast } from '../composables/useToast'
const { toasts, remove } = useToast()
</script>

<style scoped>
.toast-enter-active,
.toast-leave-active {
  transition: all 0.3s ease;
}
.toast-enter-from {
  opacity: 0;
  transform: translateX(40px);
}
.toast-leave-to {
  opacity: 0;
  transform: translateX(40px);
}
</style>
