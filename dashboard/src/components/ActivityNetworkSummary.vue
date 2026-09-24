<template>
  <section class="card space-y-4">
    <h2 class="compact-heading">{{ t('activity.network_summary') }}</h2>
    <p v-if="error" role="alert">{{ t('activity.error') }}</p>
    <template v-else>
      <div v-if="dns" class="grid grid-cols-2 gap-3 text-sm">
        <p>
          {{ t('device_detail.stats.total') }}:
          <strong>{{ dns.total.toLocaleString() }}</strong>
        </p>
        <p>
          {{ t('device_detail.stats.blocked') }}:
          <strong>{{ dns.blocked.toLocaleString() }}</strong>
        </p>
      </div>
      <div v-if="dns?.top_domains?.length" class="overflow-auto">
        <table class="w-full text-sm">
          <caption class="text-left text-xs text-slate-500">
            {{
              t('device_detail.stats.top_domains')
            }}
          </caption>
          <thead>
            <tr>
              <th class="text-left">{{ t('device_detail.stats.domain') }}</th>
              <th>{{ t('device_detail.stats.queries') }}</th>
              <th>{{ t('device_detail.stats.blocked') }}</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="row in dns.top_domains" :key="row.domain">
              <td class="break-all py-2">{{ row.domain }}</td>
              <td class="text-center">{{ row.count }}</td>
              <td class="text-center">{{ row.blocked_count }}</td>
            </tr>
          </tbody>
        </table>
      </div>
      <template v-if="relay">
        <p class="text-sm">
          {{
            t('activity.transfer', {
              upload: bytes(relay.totals.uploaded),
              download: bytes(relay.totals.downloaded),
            })
          }}
        </p>
        <svg
          v-if="relay.series.length"
          viewBox="0 0 720 100"
          class="h-28 w-full text-sky-600"
          role="img"
          :aria-label="$t('activity.traffic_chart')"
        >
          <rect
            v-for="(point, index) in relay.series"
            :key="point.start"
            :x="(index * 720) / relay.series.length"
            :y="100 - (point.bytes / maxBytes) * 100"
            :width="Math.max(1, 720 / relay.series.length - 1)"
            :height="(point.bytes / maxBytes) * 100"
            fill="currentColor"
          >
            <title>
              {{ new Date(point.start).toLocaleString() }}:
              {{ bytes(point.bytes) }}
            </title>
          </rect>
        </svg>
        <p class="text-xs text-slate-500">
          {{ t('activity.top_destinations') }}
        </p>
        <ul class="divide-y divide-slate-100 text-sm dark:divide-slate-800">
          <li
            v-for="row in relay.destinations"
            :key="row.name"
            class="flex flex-wrap justify-between gap-2 py-2"
          >
            <span class="break-all">{{ row.name }}</span
            ><span class="text-xs text-slate-500"
              >{{
                t('activity.transfer', {
                  upload: bytes(row.uploaded),
                  download: bytes(row.downloaded),
                })
              }}
              ·
              {{
                t('activity.connections', {
                  count: row.connections,
                  blocked: row.blocked,
                })
              }}</span
            >
          </li>
        </ul>
      </template>
    </template>
  </section>
</template>
<script setup lang="ts">
import { computed, ref, onMounted, onUnmounted } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../api'
const props = defineProps<{ scope: Record<string, string | undefined> }>(),
  { t } = useI18n()
const dns = ref<{
  total: number
  blocked: number
  top_domains: { domain: string; count: number; blocked_count: number }[]
} | null>(null)
const relay = ref<{
  totals: { uploaded: number; downloaded: number }
  series: { start: string; bytes: number }[]
  destinations: {
    name: string
    uploaded: number
    downloaded: number
    connections: number
    blocked: number
  }[]
} | null>(null)
const error = ref(false),
  maxBytes = computed(() =>
    Math.max(1, ...(relay.value?.series.map((s) => s.bytes) ?? [])),
  )
const bytes = (n: number) =>
  n < 1024
    ? `${n} B`
    : n < 1048576
      ? `${(n / 1024).toFixed(1)} KB`
      : `${(n / 1048576).toFixed(1)} MB`
let disposed = false
onMounted(async () => {
  try {
    const [d, r] = await Promise.all([
      api.get('/teacher/dns-stats', { params: props.scope }),
      api.get('/teacher/activity/network-summary', { params: props.scope }),
    ])
    if (!disposed) {
      if (
        !d.data.data ||
        !Array.isArray(d.data.data.top_domains) ||
        !r.data.data?.totals ||
        !Array.isArray(r.data.data.series) ||
        !Array.isArray(r.data.data.destinations)
      )
        throw new Error('Invalid network summary')
      dns.value = d.data.data
      relay.value = r.data.data
    }
  } catch {
    if (!disposed) error.value = true
  }
})
onUnmounted(() => {
  disposed = true
})
</script>
