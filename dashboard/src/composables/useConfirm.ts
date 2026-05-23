import {ref} from 'vue'

interface ConfirmState {
  message: string
  okLabel?: string
  cancelLabel?: string
  resolve: (value: boolean) => void
}

const state = ref<ConfirmState | null>(null)

export function useConfirm() {
  function show(message: string, okLabel = 'OK', cancelLabel = 'Cancel'): Promise<boolean> {
    return new Promise((resolve) => {
      state.value = { message, okLabel, cancelLabel, resolve }
    })
  }

  return { show }
}

export function useConfirmState() {
  return state
}
