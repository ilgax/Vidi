import {ref} from 'vue'

interface ConfirmState {
  requiredText?: string
  inputLabel?: string
  message: string
  okLabel?: string
  cancelLabel?: string
  resolve: (value: boolean) => void
}

const state = ref<ConfirmState | null>(null)

export function useConfirm() {
  function show(message: string, okLabel = 'OK', cancelLabel = 'Cancel', typed?: { requiredText: string; inputLabel: string }): Promise<boolean> {
    return new Promise((resolve) => {
      state.value?.resolve(false)
      state.value = { message, okLabel, cancelLabel, resolve, ...typed }
    })
  }

  return { show }
}

export function useConfirmState() {
  return state
}
