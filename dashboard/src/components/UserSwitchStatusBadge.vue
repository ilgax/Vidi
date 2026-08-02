<template>
  <span
    class="inline-flex items-center gap-1.5 rounded-md border px-2 py-0.5 text-xs font-medium"
    :class="toneClass"
    role="status"
    :aria-label="ariaLabel"
    :title="ariaLabel"
  >
    <span class="h-1.5 w-1.5 rounded-full" :class="dotClass" aria-hidden="true"></span>
    {{ label }}
  </span>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { userSwitchUiState, type UserSwitchHistory } from '../userSwitches'

const props = withDefaults(defineProps<{
  summary: UserSwitchHistory | null | undefined
  loading?: boolean
}>(), {
  loading: false,
})

const { t } = useI18n()
const uiState = computed(() => userSwitchUiState(props.summary))
const label = computed(() => props.loading ? t('user_switch.loading_short') : t(`user_switch.states.${uiState.value}`))
const ariaLabel = computed(() => t('user_switch.status_aria', { status: label.value }))

const toneClass = computed(() => {
  if (props.loading) return 'border-blue-200 bg-blue-50 text-blue-700 dark:border-blue-800/60 dark:bg-blue-950/30 dark:text-blue-300'
  if (uiState.value === 'active') return 'border-rose-200 bg-rose-50 text-rose-700 dark:border-rose-800/60 dark:bg-rose-950/30 dark:text-rose-300'
  if (uiState.value === 'returned') return 'border-emerald-200 bg-emerald-50 text-emerald-700 dark:border-emerald-800/60 dark:bg-emerald-950/30 dark:text-emerald-300'
  return 'border-slate-200 bg-slate-50 text-slate-600 dark:border-slate-700 dark:bg-slate-800/60 dark:text-slate-300'
})

const dotClass = computed(() => {
  if (props.loading) return 'bg-blue-500'
  if (uiState.value === 'active') return 'bg-rose-500'
  if (uiState.value === 'returned') return 'bg-emerald-500'
  return 'bg-slate-400'
})
</script>
