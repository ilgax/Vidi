<template>
  <div>
    <h1 class="text-xl font-semibold text-gray-900 dark:text-gray-100 mb-6">Metrics</h1>

    <div v-if="loading" class="grid grid-cols-3 gap-4 p-4">
      <div v-for="i in 3" :key="i" class="skeleton h-24 rounded"></div>
    </div>

    <template v-else-if="data">
      <!-- DNS Plugin Metrics -->
      <section class="mb-8">
        <h2 class="text-lg font-medium text-gray-800 dark:text-gray-200 mb-3">DNS Plugin</h2>
        <div class="grid grid-cols-2 md:grid-cols-3 lg:grid-cols-5 gap-4">
          <div class="bg-white dark:bg-gray-800 border border-gray-200 dark:border-gray-700 rounded-lg p-4">
            <p class="text-xs text-gray-500 dark:text-gray-400 uppercase tracking-wide">Cache Size</p>
            <p class="mt-1 text-2xl font-semibold text-gray-900 dark:text-gray-100">{{ dns.cache_size }}</p>
          </div>
          <div class="bg-white dark:bg-gray-800 border border-gray-200 dark:border-gray-700 rounded-lg p-4">
            <p class="text-xs text-gray-500 dark:text-gray-400 uppercase tracking-wide">Cache Hits</p>
            <p class="mt-1 text-2xl font-semibold text-green-600 dark:text-green-400">{{ dns.cache_hits }}</p>
          </div>
          <div class="bg-white dark:bg-gray-800 border border-gray-200 dark:border-gray-700 rounded-lg p-4">
            <p class="text-xs text-gray-500 dark:text-gray-400 uppercase tracking-wide">Cache Misses</p>
            <p class="mt-1 text-2xl font-semibold text-yellow-600 dark:text-yellow-400">{{ dns.cache_misses }}</p>
          </div>
          <div class="bg-white dark:bg-gray-800 border border-gray-200 dark:border-gray-700 rounded-lg p-4">
            <p class="text-xs text-gray-500 dark:text-gray-400 uppercase tracking-wide">Cache Stores</p>
            <p class="mt-1 text-2xl font-semibold text-blue-600 dark:text-blue-400">{{ dns.cache_stores }}</p>
          </div>
          <div class="bg-white dark:bg-gray-800 border border-gray-200 dark:border-gray-700 rounded-lg p-4">
            <p class="text-xs text-gray-500 dark:text-gray-400 uppercase tracking-wide">Hit Rate</p>
            <p class="mt-1 text-2xl font-semibold text-gray-900 dark:text-gray-100">{{ dns.hit_pct }}%</p>
          </div>
        </div>
        <p class="mt-2 text-xs text-gray-400 dark:text-gray-500">Upstream: {{ upstream }}</p>
      </section>

      <!-- Backend Metrics -->
      <section>
        <h2 class="text-lg font-medium text-gray-800 dark:text-gray-200 mb-3">Backend</h2>
        <div class="grid grid-cols-2 md:grid-cols-3 lg:grid-cols-6 gap-4">
          <div class="bg-white dark:bg-gray-800 border border-gray-200 dark:border-gray-700 rounded-lg p-4">
            <p class="text-xs text-gray-500 dark:text-gray-400 uppercase tracking-wide">Total Devices</p>
            <p class="mt-1 text-2xl font-semibold text-gray-900 dark:text-gray-100">{{ backend.total_devices }}</p>
          </div>
          <div class="bg-white dark:bg-gray-800 border border-gray-200 dark:border-gray-700 rounded-lg p-4">
            <p class="text-xs text-gray-500 dark:text-gray-400 uppercase tracking-wide">Active Devices</p>
            <p class="mt-1 text-2xl font-semibold text-green-600 dark:text-green-400">{{ backend.active_devices }}</p>
          </div>
          <div class="bg-white dark:bg-gray-800 border border-gray-200 dark:border-gray-700 rounded-lg p-4">
            <p class="text-xs text-gray-500 dark:text-gray-400 uppercase tracking-wide">Students</p>
            <p class="mt-1 text-2xl font-semibold text-blue-600 dark:text-blue-400">{{ backend.total_students }}</p>
          </div>
          <div class="bg-white dark:bg-gray-800 border border-gray-200 dark:border-gray-700 rounded-lg p-4">
            <p class="text-xs text-gray-500 dark:text-gray-400 uppercase tracking-wide">Teachers</p>
            <p class="mt-1 text-2xl font-semibold text-purple-600 dark:text-purple-400">{{ backend.total_teachers }}</p>
          </div>
          <div class="bg-white dark:bg-gray-800 border border-gray-200 dark:border-gray-700 rounded-lg p-4">
            <p class="text-xs text-gray-500 dark:text-gray-400 uppercase tracking-wide">Open Alerts</p>
            <p class="mt-1 text-2xl font-semibold text-red-600 dark:text-red-400">{{ backend.open_alerts }}</p>
          </div>
          <div class="bg-white dark:bg-gray-800 border border-gray-200 dark:border-gray-700 rounded-lg p-4">
            <p class="text-xs text-gray-500 dark:text-gray-400 uppercase tracking-wide">Recent Logins (24h)</p>
            <p class="mt-1 text-2xl font-semibold text-gray-900 dark:text-gray-100">{{ backend.recent_logins }}</p>
          </div>
        </div>
      </section>
    </template>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import api from '../api'
import { useToast } from '../composables/useToast'

const toast = useToast()
const loading = ref(true)

interface DNSMetrics {
  cache_size: number
  cache_hits: number
  cache_misses: number
  cache_stores: number
  hit_pct: string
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

const dns = computed(() => data.value?.dns ?? { cache_size: 0, cache_hits: 0, cache_misses: 0, cache_stores: 0, hit_pct: '0.0' })
const backend = computed(() => data.value?.backend ?? { total_devices: 0, active_devices: 0, total_students: 0, total_teachers: 0, open_alerts: 0, recent_logins: 0 })
const upstream = computed(() => data.value?.upstream ?? '')

async function fetchMetrics() {
  loading.value = true
  try {
    const res = await api.get('/dev/metrics')
    if (res.data?.data) {
      data.value = res.data.data
    }
  } catch (e: any) {
    toast.add(e.response?.data?.detail ?? 'Failed to load metrics')
  } finally {
    loading.value = false
  }
}

onMounted(fetchMetrics)
</script>
