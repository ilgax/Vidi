<template>
  <span class="flex shrink-0 items-center justify-center overflow-hidden rounded-md border border-slate-200 text-slate-500 dark:border-slate-700 dark:text-slate-400" :class="small ? 'h-5 w-5' : wide ? 'aspect-video w-full sm:mt-0.5 sm:w-64' : 'mt-0.5 h-12 w-12'" aria-hidden="true">
    <img v-if="url" :src="url" alt="" class="rounded-md" :class="isArtwork ? 'h-full w-full object-cover' : wide ? 'h-12 w-12 object-contain p-0.5' : 'h-full w-full object-contain p-0.5'" @error="imageFailed" />
    <svg v-else xmlns="http://www.w3.org/2000/svg" class="h-4 w-4" fill="none" viewBox="0 0 24 24" stroke="currentColor">
      <path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.6" d="M9 18V6l10-2v12" />
      <circle cx="6.5" cy="18" r="2.5" stroke-width="1.6" />
      <circle cx="16.5" cy="16" r="2.5" stroke-width="1.6" />
    </svg>
  </span>
</template>

<script setup lang="ts">
import {onBeforeUnmount, ref, watch} from 'vue'
import {acquireMediaAsset, mediaAssetContext, MEDIA_ASSET_CONTEXT_EVENT} from '../mediaAssets'

const props = defineProps<{deviceId?: string | null; artworkSha256?: string | null; appIconSha256?: string | null; small?: boolean; wide?: boolean}>()
const context = ref(mediaAssetContext())
const url = ref<string | null>(null)
const isArtwork = ref(false)
let sequence = 0
let release: (() => void) | undefined
let candidates: {hash: string; artwork: boolean}[] = []
let next = 0

function refreshContext() { context.value = mediaAssetContext() }
window.addEventListener('storage', refreshContext)
window.addEventListener(MEDIA_ASSET_CONTEXT_EVENT, refreshContext)
window.addEventListener('vidi:token-refreshed', refreshContext)

async function loadNext(version: number): Promise<void> {
  release?.()
  release = undefined
  url.value = null
  if (!props.deviceId) return
  while (next < candidates.length) {
    const candidate = candidates[next++]!
    const asset = acquireMediaAsset(props.deviceId, candidate.hash)
    release = asset.release
    const resolved = await asset.url
    if (version !== sequence) { asset.release(); return }
    if (resolved) { isArtwork.value = candidate.artwork; url.value = resolved; return }
    asset.release()
  }
}
function imageFailed() { void loadNext(sequence) }

watch(() => [props.deviceId, props.artworkSha256, props.appIconSha256, context.value], () => {
  candidates = []
  if (props.artworkSha256) candidates.push({hash: props.artworkSha256, artwork: true})
  if (props.appIconSha256) candidates.push({hash: props.appIconSha256, artwork: false})
  next = 0
  void loadNext(++sequence)
}, {immediate: true})

onBeforeUnmount(() => {
  sequence++
  release?.()
  window.removeEventListener('storage', refreshContext)
  window.removeEventListener(MEDIA_ASSET_CONTEXT_EVENT, refreshContext)
  window.removeEventListener('vidi:token-refreshed', refreshContext)
})
</script>
