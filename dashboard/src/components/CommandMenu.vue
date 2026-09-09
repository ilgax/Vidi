<template>
  <button class="command-trigger" :aria-label="$t('console.jump_to')" @click="open"><UiIcon name="search" /><span>{{ $t('console.jump_to') }}</span><kbd>{{ shortcut }}</kbd></button>
  <dialog ref="dialog" class="command-dialog" :aria-label="$t('console.jump_to')" @click="closeOnBackdrop">
    <form class="command-search" @submit.prevent="openFirstResult"><UiIcon name="search" /><input ref="input" v-model="query" :placeholder="$t('console.search_pages')" :aria-label="$t('console.search_pages')" autocomplete="off" /><button type="button" class="icon-button" :aria-label="$t('incidents.close')" @click="dialog?.close()"><UiIcon name="close" /></button></form>
    <div class="command-results">
      <p class="eyebrow">{{ $t('console.pages') }}</p>
      <RouterLink v-for="item in results" :key="item.path" :to="item.path" class="command-result" @click="dialog?.close()"><UiIcon :name="item.icon" /><span>{{ $t(item.label) }}</span><UiIcon name="arrow" /></RouterLink>
      <p v-if="!results.length" class="command-empty">{{ $t('console.no_pages') }}</p>
    </div>
    <div class="command-hint">{{ $t('console.keyboard_hint') }}</div>
  </dialog>
</template>

<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { useAuthStore } from '../stores/auth'
import { navigationForRole } from '../navigation'
import UiIcon from './UiIcon.vue'

const auth = useAuthStore(), { t, locale } = useI18n()
const router = useRouter()
const dialog = ref<HTMLDialogElement>(), input = ref<HTMLInputElement>(), query = ref('')
const shortcut = /Mac|iPhone|iPad/.test(navigator.platform) ? '⌘ K' : 'Ctrl K'
const results = computed(() => [...navigationForRole(auth.effectiveRole), { path: '/account', label: 'app.account', icon: 'people' }].filter(item => t(item.label).toLocaleLowerCase(locale.value).includes(query.value.trim().toLocaleLowerCase(locale.value))))
async function open() {
  query.value = ''
  dialog.value?.showModal()
  await nextTick()
  input.value?.focus()
}
function openFirstResult() {
  const first = results.value[0]
  if (!first) return
  dialog.value?.close()
  void router.push(first.path)
}
function closeOnBackdrop(event: MouseEvent) {
  if (event.target !== dialog.value) return
  const rect = dialog.value.getBoundingClientRect()
  if (event.clientX < rect.left || event.clientX > rect.right || event.clientY < rect.top || event.clientY > rect.bottom) dialog.value.close()
}
function onKeydown(event: KeyboardEvent) {
  if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === 'k') {
    // Leave an existing modal workflow in control of its keyboard focus.
    if (!dialog.value?.open && document.querySelector('dialog[open], [aria-modal="true"]')) return
    event.preventDefault()
    if (dialog.value?.open) dialog.value.close()
    else void open()
  }
}
onMounted(() => window.addEventListener('keydown', onKeydown))
onUnmounted(() => window.removeEventListener('keydown', onKeydown))
</script>
