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
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import api from '../api'
import type { AccessRequest, AccessDuration } from './accessRequests'
import { activeAccess, pendingAccess } from './accessRequests'

const { t } = useI18n()
const route = useRoute()
const selected = computed(() => typeof route.query.request === 'string' ? route.query.request : '')
const requests = ref<AccessRequest[]>([])
const loading = ref(false)
const pages = ref(1)
const hasMore = ref(false)
const error = ref('')
const busy = ref('')
const now = ref(Date.now())
const durations: AccessDuration[] = ['10m', '30m', '1h', 'day']
const pending = computed(() => requests.value.filter(r => pendingAccess(r, now.value)))
const active = computed(() => requests.value.filter(r => activeAccess(r, now.value)))
const history = computed(() => requests.value.filter(r => !pendingAccess(r, now.value) && !activeAccess(r, now.value)))
const expired = (r: AccessRequest) => Date.parse(r.expires_at) <= now.value
const date = (iso: string) => new Date(iso).toLocaleString()
const remaining = (r: AccessRequest) => Math.max(0, Math.ceil((Date.parse(r.grant!.expires_at) - now.value) / 60000))
let generation = 0
let disposed = false
let focused = ''
async function load() {
  const current = ++generation
  loading.value = true
  try {
    const response = await api.get<{ data: AccessRequest[] }>('/teacher/access-requests')
    let items = response.data.data
    let lastPage = items
    for (let page = 1; page < pages.value; page++) {
      const next = await api.get<{ data: AccessRequest[] }>('/teacher/access-requests', { params: { offset: page * 200 } })
      lastPage = next.data.data
      items = [...items, ...lastPage]
    }
    const more = lastPage.length === 200
    if (selected.value && !items.some(r => r.id === selected.value)) {
      const detail = await api.get<{ data: AccessRequest[] }>('/teacher/access-requests', { params: { request: selected.value } })
      items = [...detail.data.data, ...items]
    }
    if (current !== generation || disposed) return
    requests.value = [...new Map(items.map(r => [r.id, r])).values()]
    hasMore.value = more
    error.value = selected.value && !items.some(r => r.id === selected.value) ? t('access.unavailable') : ''
    if (selected.value && focused !== selected.value) {
      await nextTick()
      document.getElementById('access-' + selected.value)?.scrollIntoView?.({ block: 'center' })
      focused = selected.value
    }
  } catch { if (current === generation && !disposed) error.value = t('access.error') }
  finally { if (current === generation && !disposed) loading.value = false }
}
async function resolve(request: AccessRequest, action: 'approve' | 'deny' | 'revoke', duration?: AccessDuration) {
  busy.value = request.id
  ++generation // Ignore reads begun before this mutation.
  try {
    const response = await api.post<{ data: AccessRequest }>(`/teacher/access-requests/${request.id}`, { action, requested_duration: duration })
    const data = response.data.data
    if (!disposed) requests.value = requests.value.map(r => r.id === data.id ? data : r)
    error.value = ''
  } catch { error.value = t('access.error') }
  finally { busy.value = ''; if (!disposed) await load() }
}
let refresh: ReturnType<typeof setInterval>
onMounted(() => { void load(); refresh = setInterval(() => { now.value = Date.now(); if (!busy.value && !loading.value) void load() }, 5000) })
watch(selected, () => { void load() })
onUnmounted(() => { disposed = true; ++generation; clearInterval(refresh) })
</script>
