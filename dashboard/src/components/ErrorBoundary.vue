<script setup lang="ts">
import { ref, onErrorCaptured } from 'vue'

const error = ref<Error | null>(null)

onErrorCaptured((err: Error, _instance, info) => {
  error.value = err
  console.error('[ErrorBoundary]', err.message, info)
  return false // Prevent further propagation
})

function retry() {
  error.value = null
}
</script>

<template>
  <div v-if="error" class="flex flex-col items-center justify-center min-h-50 p-8 text-center">
    <div class="text-red-500 text-4xl mb-4">⚠</div>
    <h2 class="text-lg font-semibold text-gray-800 dark:text-gray-200 mb-2">
      Something went wrong
    </h2>
    <p class="text-sm text-gray-500 dark:text-gray-400 mb-4 max-w-md">
      {{ error.message }}
    </p>
    <button
      @click="retry"
      class="btn-primary text-sm"
    >
      Try Again
    </button>
  </div>
  <slot v-else />
</template>
