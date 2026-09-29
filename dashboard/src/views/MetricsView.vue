<template>
  <div class="space-y-6">
    <h2 class="text-xl font-semibold text-slate-900 dark:text-white tracking-tight">{{ $t('metrics.title') }}</h2>

    <div v-if="loading" class="grid grid-cols-2 md:grid-cols-3 lg:grid-cols-5 gap-4">
      <div v-for="i in 5" :key="i" class="skeleton h-24 rounded-md shadow-sm"></div>
    </div>

    <template v-else-if="data">
      <!-- DNS Plugin Metrics -->
      <section class="space-y-4">
        <h3 class="text-sm font-semibold text-slate-700 dark:text-slate-300 uppercase tracking-wide border-b border-slate-200 dark:border-slate-800 pb-2">{{ $t('metrics.dns.title') }}</h3><p v-if="!dns.available" role="status" class="text-amber-700 dark:text-amber-300">{{ locale === 'tr' ? 'DNS ölçümleri şu anda kullanılamıyor.' : 'DNS measurements are currently unavailable.' }}</p>
        <div class="grid grid-cols-2 md:grid-cols-3 lg:grid-cols-5 gap-4">
          <div class="bg-white dark:bg-slate-900 border border-slate-200 dark:border-slate-800 shadow-sm rounded-md p-5">
            <p class="text-[10px] font-semibold text-slate-500 dark:text-slate-400 uppercase tracking-wider">{{ $t('metrics.dns.cache_size') }}</p>
            <p class="mt-1.5 text-3xl font-bold text-slate-900 dark:text-white">{{ dns.cache_size?.toLocaleString() ?? '—' }}</p>
          </div>
          <div class="bg-white dark:bg-slate-900 border border-slate-200 dark:border-slate-800 shadow-sm rounded-md p-5">
            <p class="text-[10px] font-semibold text-slate-500 dark:text-slate-400 uppercase tracking-wider">{{ $t('metrics.dns.cache_hits') }}</p>
            <p class="mt-1.5 text-3xl font-bold text-emerald-600 dark:text-emerald-400">{{ dns.cache_hits?.toLocaleString() ?? '—' }}</p>
          </div>
          <div class="bg-white dark:bg-slate-900 border border-slate-200 dark:border-slate-800 shadow-sm rounded-md p-5">
            <p class="text-[10px] font-semibold text-slate-500 dark:text-slate-400 uppercase tracking-wider">{{ $t('metrics.dns.cache_misses') }}</p>
            <p class="mt-1.5 text-3xl font-bold text-amber-600 dark:text-amber-400">{{ dns.cache_misses?.toLocaleString() ?? '—' }}</p>
          </div>
          <div class="bg-white dark:bg-slate-900 border border-slate-200 dark:border-slate-800 shadow-sm rounded-md p-5">
            <p class="text-[10px] font-semibold text-slate-500 dark:text-slate-400 uppercase tracking-wider">{{ $t('metrics.dns.cache_stores') }}</p>
            <p class="mt-1.5 text-3xl font-bold text-brand-600 dark:text-blue-400">{{ dns.cache_stores?.toLocaleString() ?? '—' }}</p>
          </div>
          <div class="bg-white dark:bg-slate-900 border border-slate-200 dark:border-slate-800 shadow-sm rounded-md p-5">
            <p class="text-[10px] font-semibold text-slate-500 dark:text-slate-400 uppercase tracking-wider">{{ $t('metrics.dns.hit_rate') }}</p>
            <p class="mt-1.5 text-3xl font-bold text-slate-900 dark:text-white">{{ dns.hit_pct == null ? '—' : dns.hit_pct + '%' }}</p>
          </div>
        </div>
        <div class="flex items-center gap-2 mt-2">
          <span class="text-xs font-semibold text-slate-500 dark:text-slate-400 uppercase tracking-wider">{{ $t('metrics.dns.upstream') }}</span>
          <span class="text-xs font-medium text-slate-700 dark:text-slate-300 bg-slate-100 dark:bg-slate-800 px-2 py-1 rounded border border-slate-200 dark:border-slate-700">{{ upstream }}</span>
        </div>
      </section>

      <!-- Backend Metrics -->
      <section class="space-y-4 pt-4">
        <h3 class="text-sm font-semibold text-slate-700 dark:text-slate-300 uppercase tracking-wide border-b border-slate-200 dark:border-slate-800 pb-2">{{ $t('metrics.backend.title') }}</h3>
        <div class="grid grid-cols-2 md:grid-cols-3 lg:grid-cols-6 gap-4">
          <div class="bg-white dark:bg-slate-900 border border-slate-200 dark:border-slate-800 shadow-sm rounded-md p-4">
            <p class="text-[10px] font-semibold text-slate-500 dark:text-slate-400 uppercase tracking-wider">{{ $t('metrics.backend.total_devices') }}</p>
            <p class="mt-1.5 text-2xl font-bold text-slate-900 dark:text-white">{{ backend.total_devices.toLocaleString() }}</p>
          </div>
          <div class="bg-white dark:bg-slate-900 border border-slate-200 dark:border-slate-800 shadow-sm rounded-md p-4">
            <p class="text-[10px] font-semibold text-slate-500 dark:text-slate-400 uppercase tracking-wider">{{ $t('metrics.backend.active_devices') }}</p>
            <p class="mt-1.5 text-2xl font-bold text-emerald-600 dark:text-emerald-400">{{ backend.active_devices.toLocaleString() }}</p>
          </div>
          <div class="bg-white dark:bg-slate-900 border border-slate-200 dark:border-slate-800 shadow-sm rounded-md p-4">
            <p class="text-[10px] font-semibold text-slate-500 dark:text-slate-400 uppercase tracking-wider">{{ $t('metrics.backend.students') }}</p>
            <p class="mt-1.5 text-2xl font-bold text-brand-600 dark:text-blue-400">{{ backend.total_students.toLocaleString() }}</p>
          </div>
          <div class="bg-white dark:bg-slate-900 border border-slate-200 dark:border-slate-800 shadow-sm rounded-md p-4">
            <p class="text-[10px] font-semibold text-slate-500 dark:text-slate-400 uppercase tracking-wider">{{ $t('metrics.backend.teachers') }}</p>
            <p class="mt-1.5 text-2xl font-bold text-purple-600 dark:text-purple-400">{{ backend.total_teachers.toLocaleString() }}</p>
          </div>
          <div class="bg-white dark:bg-slate-900 border border-slate-200 dark:border-slate-800 shadow-sm rounded-md p-4">
            <p class="text-[10px] font-semibold text-slate-500 dark:text-slate-400 uppercase tracking-wider">{{ $t('incidents.system') }}</p>
            <p class="mt-1.5 text-2xl font-bold text-rose-600 dark:text-rose-400">{{ systemCount?.toLocaleString() ?? '—' }}</p>
          </div>
          <div class="bg-white dark:bg-slate-900 border border-slate-200 dark:border-slate-800 shadow-sm rounded-md p-4">
            <p class="text-[10px] font-semibold text-slate-500 dark:text-slate-400 uppercase tracking-wider">{{ $t('metrics.backend.recent_logins') }}</p>
            <p class="mt-1.5 text-2xl font-bold text-slate-900 dark:text-white">{{ backend.recent_logins.toLocaleString() }}</p>
          </div>
        </div>
      </section>
    </template>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../api'
import { useToast } from '../composables/useToast'

const toast = useToast()
const { t, locale } = useI18n()
const loading = ref(true)
const systemCount = ref<number|null>(null)

interface DNSMetrics {
  available: boolean
  cache_size: number | null
  cache_hits: number | null
  cache_misses: number | null
  cache_stores: number | null
  hit_pct: string | null
}

interface BackendMetrics {
  total_devices: number
  active_devices: number
  total_students: number
  total_teachers: number
  open_alerts: number
  recent_logins: number
}

interface MetricsData {
  dns: DNSMetrics
  backend: BackendMetrics
  upstream: string
}

const data = ref<MetricsData | null>(null)

const dns = computed(() => data.value?.dns ?? { available: false, cache_size: null, cache_hits: null, cache_misses: null, cache_stores: null, hit_pct: null })
const backend = computed(() => data.value?.backend ?? { total_devices: 0, active_devices: 0, total_students: 0, total_teachers: 0, open_alerts: 0, recent_logins: 0 })
const upstream = computed(() => data.value?.upstream ?? '')

async function fetchMetrics() {
  loading.value = true
  try {
    const [res, counts] = await Promise.all([api.get('/dev/metrics'), api.get('/teacher/incidents/counts')])
    systemCount.value = counts.data.data.dev
    if (res.data?.data) {
      data.value = res.data.data
    }
  } catch (e: any) {
    toast.add(t('metrics.script.err_load'))
  } finally {
    loading.value = false
  }
}

onMounted(fetchMetrics)
</script>
