<template>
  <section class="space-y-4" :aria-label="$t('access.title')">
    <div class="flex items-center justify-between gap-3">
      <h3 class="text-lg font-semibold">{{ t('access.title') }}</h3>
      <button class="btn-secondary" :disabled="loading" @click="load">{{ t('access.refresh') }}</button>
    </div>
    <p v-if="error" role="alert" class="text-rose-600">{{ error }}</p>
    <p v-if="loading && !requests.length" role="status">{{ t('incidents.loading') }}</p>
    <p v-if="!loading && !pending.length" class="text-sm text-slate-500">{{ t('access.empty') }}</p>
    <article v-for="request in pending" :key="request.id" :id="'access-' + request.id" class="surface p-5 space-y-3" :class="{ 'ring-2 ring-blue-500': request.id === selected }">
      <div class="flex flex-wrap justify-between gap-2"><h4 class="font-semibold">{{ request.student_name }} · {{ request.app_label }}</h4><time :datetime="request.created_at">{{ date(request.created_at) }}</time></div>
      <p class="text-sm text-slate-500">{{ request.device_name }} · {{ request.package_name }}</p>
      <p>{{ t('access.duration.' + request.requested_duration) }} · {{ t('access.reason.' + request.reason) }}</p>
      <p v-if="request.student_message" class="whitespace-pre-wrap break-words">{{ request.student_message }}</p>
      <div class="flex flex-wrap gap-2">
        <button v-for="duration in durations" :key="duration" class="btn-primary" :disabled="!!busy || expired(request)" @click="resolve(request, 'approve', duration)">{{ t('access.approve', { duration: t('access.duration.' + duration) }) }}</button>
        <button class="btn-secondary" :disabled="!!busy || expired(request)" @click="resolve(request, 'deny')">{{ t('access.deny') }}</button>
      </div>
    </article>
    <section class="surface p-5 space-y-3">
      <h3 class="text-lg font-semibold">{{ t('access.active') }}</h3>
      <p v-if="!active.length" class="text-sm text-slate-500">{{ t('access.no_active') }}</p>
      <div v-for="request in active" :key="request.id" :id="'access-' + request.id" class="flex flex-wrap items-center justify-between gap-3 border-b border-slate-200 dark:border-slate-700 py-3">
        <div><p class="font-semibold">{{ request.student_name }} · {{ request.app_label }}</p><p class="text-sm text-slate-500">{{ request.device_name }} · {{ t('access.remaining', { minutes: remaining(request) }) }} · {{ request.grant?.granted_by }}</p></div>
        <button class="btn-secondary" :disabled="!!busy" @click="resolve(request, 'revoke')">{{ t('access.revoke') }}</button>
      </div>
    </section>
    <section v-if="history.length" class="surface p-5 space-y-3">
      <h3 class="text-lg font-semibold">{{ t('access.history') }}</h3>
      <article v-for="request in history" :key="request.id" :id="'access-' + request.id" class="py-2" :class="{ 'ring-2 ring-blue-500 rounded p-3': request.id === selected }">
        <p>{{ request.student_name }} · {{ request.app_label }} · {{ t('access.status.' + (request.grant?.status || request.status)) }}</p>
        <p class="text-sm text-slate-500">{{ date(request.resolved_at || request.created_at) }}</p>
      </article>
    </section>
    <button v-if="hasMore" class="btn-secondary" :disabled="loading" @click="pages++; load()">{{ t('access.more') }}</button>
  </section>
</template>

<script setup lang="ts">
import { computed, nextTick, onUnmounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import api from '../api'
import {currentResourceKey, useScopedRefreshResource} from '../composables/useRefreshResource'
import {responseTimeAnchor, useServerBoundaryClock} from '../composables/useServerBoundaryClock'
import {useWsStore} from '../stores/ws'
import type { AccessRequest, AccessDuration } from './accessRequests'
import { activeAccess, pendingAccess } from './accessRequests'

const { t } = useI18n()
const route = useRoute()
const selected = computed(() => typeof route.query.request === 'string' ? route.query.request : '')
const requests = ref<AccessRequest[]>([])

const pages = ref(1)
const hasMore = ref(false)
const mutationError = ref('')
const busy = ref('')

const durations: AccessDuration[] = ['10m', '30m', '1h', 'day']
const pending = computed(() => requests.value.filter(r => pendingAccess(r, now.value)))
const active = computed(() => requests.value.filter(r => activeAccess(r, now.value)))
const history = computed(() => requests.value.filter(r => !pendingAccess(r, now.value) && !activeAccess(r, now.value)))
const expired = (r: AccessRequest) => Date.parse(r.expires_at) <= now.value
const date = (iso: string) => new Date(iso).toLocaleString()
const remaining = (r: AccessRequest) => Math.max(0, Math.ceil((Date.parse(r.grant!.expires_at) - now.value) / 60000))
let disposed = false
let focused = ''
function rows(value: unknown): AccessRequest[] {
  if (!Array.isArray(value) || value.some(r => !r || typeof r.id !== 'string' || typeof r.status !== 'string' || !Number.isFinite(Date.parse(r.expires_at)))) throw new Error('Invalid access history')
  return value
}
const resource = useScopedRefreshResource(() => currentResourceKey('access-requests', undefined, JSON.stringify({pages: pages.value, selected: selected.value})), key => {
  const scope = JSON.parse(key.filters!) as {pages: number; selected: string}
  return {async read(signal) {
    const response = await api.get('/teacher/access-requests', {signal})
    let items = rows(response.data.data), lastPage = items
    for (let page = 1; page < scope.pages; page++) {
      if (document.hidden) throw new Error('Read deferred while hidden')
      const next = await api.get('/teacher/access-requests', {signal, params: {offset: page * 200}})
      lastPage = rows(next.data.data); items = [...items, ...lastPage]
    }
    const more = lastPage.length === 200
    if (scope.selected && !items.some(r => r.id === scope.selected)) {
      if (document.hidden) throw new Error('Read deferred while hidden')
      const detail = await api.get('/teacher/access-requests', {signal, params: {request: scope.selected}})
      items = [...rows(detail.data.data), ...items]
    }
    return {items: [...new Map(items.map(r => [r.id, r])).values()], more, ...responseTimeAnchor(response)}
  }, passiveMs: 30_000}
})
const loading = resource.loading
const error = computed(() => mutationError.value || (resource.error.value ? t('access.error') : resource.snapshot.value && selected.value && !requests.value.some(r => r.id === selected.value) ? t('access.unavailable') : ''))
const anchor = computed(() => resource.snapshot.value)
const clock = useServerBoundaryClock(anchor, () => anchor.value ? requests.value.flatMap(r => [Date.parse(r.expires_at), ...(r.grant ? [Date.parse(r.grant.expires_at), Math.floor((anchor.value!.serverTime + performance.now() - anchor.value!.receivedAt) / 60000 + 1) * 60000] : [])]) : [])
const now = clock.now
watch(resource.snapshot, async value => {
  requests.value = value?.items ?? []; hasMore.value = value?.more ?? false
  if (value && selected.value && focused !== selected.value) {
    await nextTick()
    if (!disposed) document.getElementById('access-' + selected.value)?.scrollIntoView?.({block: 'center'})
    focused = selected.value
  }
}, {immediate: true})
async function load() {await resource.readNow(true)}
async function resolve(request: AccessRequest, action: 'approve' | 'deny' | 'revoke', duration?: AccessDuration) {
  busy.value = request.id
  resource.fenceRead() // Ignore reads begun before this mutation.
  try {
    const response = await api.post<{ data: AccessRequest }>(`/teacher/access-requests/${request.id}`, { action, requested_duration: duration })
    const data = response.data.data
    if (!disposed) requests.value = requests.value.map(r => r.id === data.id ? data : r)
    if (!disposed) mutationError.value = ''
  } catch { if (!disposed) mutationError.value = t('access.error') }
  finally { if (!disposed) {busy.value = ''; resource.fenceRead()} }
}
const ws = useWsStore()
const refresh = () => resource.refresh()
ws.on('incident_updated', refresh); ws.on('reconcile', refresh); ws.on('resync_required', refresh)
onUnmounted(() => {disposed = true; ws.off('incident_updated', refresh); ws.off('reconcile', refresh); ws.off('resync_required', refresh)})
</script>
