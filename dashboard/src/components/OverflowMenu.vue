<template>
  <span class="overflow-control">
    <button ref="trigger" type="button" class="icon-button" :aria-label="label" aria-haspopup="menu" :aria-expanded="opened" :aria-controls="menuId" @click.stop="toggle" @keydown.down.prevent="show()" @keydown.up.prevent="show(true)" @keydown.esc="onTriggerEscape"><UiIcon name="more" /></button>
    <Teleport :to="portalTarget">
      <div v-if="opened" :id="menuId" ref="menu" role="menu" :aria-label="label" class="overflow-menu" :style="position" @keydown="onKeydown" @click.stop>
        <button v-for="item in items" :key="item.id" type="button" role="menuitem" tabindex="-1" :disabled="item.disabled" :class="{ destructive: item.destructive }" @click="choose(item.id)">{{ item.label }}</button>
      </div>
    </Teleport>
  </span>
</template>
<script setup lang="ts">
import { nextTick, onUnmounted, ref, useId } from 'vue'
import UiIcon from './UiIcon.vue'
defineProps<{ label: string; items: { id: string; label: string; destructive?: boolean; disabled?: boolean }[] }>()
const emit = defineEmits<{ select: [id: string] }>()
const trigger = ref<HTMLButtonElement>(), menu = ref<HTMLElement>(), opened = ref(false)
const menuId = useId(), portalTarget = ref<HTMLElement | string>('body')
const position = ref({ left: '0px', top: '0px' })
function close(restore = true) {
  opened.value = false
  if (restore) trigger.value?.focus({ preventScroll: true })
  document.removeEventListener('pointerdown', outside)
  window.removeEventListener('resize', dismiss)
  window.removeEventListener('scroll', onScroll, true)
}
function dismiss() { close(false) }
function onScroll(e: Event) { if (!menu.value?.contains(e.target as Node)) dismiss() }
function outside(e: Event) { if (!menu.value?.contains(e.target as Node) && !trigger.value?.contains(e.target as Node)) close(false) }
function buttons() { return Array.from(menu.value?.querySelectorAll<HTMLButtonElement>('button:not(:disabled)') ?? []) }
async function show(last = false) {
  // Keep menus inside a native dialog's top layer when opened from a modal.
  portalTarget.value = trigger.value?.closest('dialog') ?? 'body'
  opened.value = true
  await nextTick()
  if (!opened.value || !trigger.value || !menu.value) return
  const rect = trigger.value!.getBoundingClientRect(), height = menu.value!.offsetHeight
  position.value = { left: `${Math.max(8, Math.min(rect.right - 208, window.innerWidth - 216))}px`, top: `${Math.max(8, rect.bottom + height + 8 < window.innerHeight ? rect.bottom + 5 : rect.top - height - 5)}px` }
  const nodes = buttons(); (last ? nodes.at(-1) : nodes[0])?.focus({ preventScroll: true })
  document.addEventListener('pointerdown', outside)
  window.addEventListener('resize', dismiss)
  window.addEventListener('scroll', onScroll, true)
}
function toggle() { if (opened.value) close(); else void show() }
function onTriggerEscape(event: KeyboardEvent) {
  if (!opened.value) return
  event.preventDefault(); event.stopPropagation(); close()
}
function choose(id: string) { close(); emit('select', id) }
function onKeydown(e: KeyboardEvent) {
  if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); close(); return }
  if (e.key === 'Tab') { close(); return }
  const nodes = buttons(), index = nodes.indexOf(document.activeElement as HTMLButtonElement)
  if (['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(e.key)) {
    e.preventDefault()
    const target = e.key === 'Home' ? 0 : e.key === 'End' ? nodes.length - 1 : (index + (e.key === 'ArrowDown' ? 1 : -1) + nodes.length) % nodes.length
    nodes[target]?.focus()
  }
}
onUnmounted(() => close(false))
</script>
