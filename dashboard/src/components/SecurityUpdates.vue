<template>
  <section class="surface space-y-4">
    <div class="flex flex-wrap items-start justify-between gap-3">
      <div><h2 class="font-semibold">{{ c.title }}</h2><p class="text-sm text-slate-500 mt-1">{{ c.help }}</p></div>
      <div class="flex flex-wrap gap-2">
        <button class="btn-secondary" :disabled="!canInspect" @click="request('security_updates')">{{ c.inspect }}</button>
        <button class="btn-secondary" :disabled="!canRefresh" @click="request('refresh_security_updates')">{{ c.refresh }}</button>
      </div>
    </div>
    <p v-if="busy" role="status">{{ c.running }}</p>
    <p v-else-if="!data" role="status">{{ operation ? c.failed : c.unavailable }}</p>
    <template v-else>
      <p v-if="!current" role="status" class="text-amber-700 dark:text-amber-300">{{ c.stale }}</p>
      <p v-if="!freshIndexes" role="status" class="text-amber-700 dark:text-amber-300">{{ c.unverified }}</p>
      <div class="grid gap-3 sm:grid-cols-3">
        <div><p class="text-xs text-slate-500">{{ c.packages }}</p><p class="font-medium">{{ data.count }}</p></div>
        <div><p class="text-xs text-slate-500">{{ c.held }}</p><p class="font-medium">{{ data.held_count }}</p></div>
        <div><p class="text-xs text-slate-500">{{ c.indexes }}</p><p class="font-medium">{{ freshIndexes ? date(data.index_refreshed_at) : c.unknown }}</p></div>
      </div>
      <p v-if="data.count === 0" class="text-sm">{{ current && freshIndexes ? c.none : c.noneUnverified }}</p>
      <div v-else class="space-y-2 max-h-96 overflow-y-auto" :aria-label="c.packages">
        <article v-for="item in data.packages" :key="item.name" class="rounded-lg border border-slate-200 dark:border-slate-800 p-3">
          <div class="flex flex-wrap gap-2 justify-between"><h3 class="font-mono text-sm break-all">{{ item.name }}</h3><span class="text-xs text-slate-500">{{ item.security ? c.security : c.dependency }}</span></div>
          <p class="text-xs text-slate-500 mt-1 break-all">{{ c.installed }}: {{ item.installed ?? c.newPackage }} · {{ c.candidate }}: {{ item.candidate }}</p>
        </article>
      </div>
      <p class="text-xs text-slate-500">{{ c.checked }}: {{ date(data.observed_at) }}. {{ c.limits }}</p>
      <button class="btn-secondary" :disabled="!canInstall || !current || !freshIndexes || data.count === 0" @click="install">{{ c.install }}</button>
    </template>
  </section>
</template>

<script setup lang="ts">
import {computed} from 'vue'
import {useI18n} from 'vue-i18n'
import type {Operation, SecurityUpdateSnapshot} from '../operations'

const props = defineProps<{operation?: Operation; now: number; online: boolean; canInspect: boolean; canRefresh: boolean; canInstall?: boolean}>()
const emit = defineEmits<{request: [action: string, arguments_: Record<string, unknown>, subject: string]}>()
const {locale} = useI18n()
const en = {
  title: 'Ubuntu security updates', help: 'Inspect available security packages or refresh their signed package indexes.',
  install: 'Review updates and reboot',
  inspect: 'Inspect packages', refresh: 'Refresh package indexes', running: 'Checking security packages…',
  unavailable: 'Inspect packages to see the available security updates. This requires the Ubuntu update tools on the managed host.',
  failed: 'The latest check did not produce a usable package inventory. Inspect again when the host is available.',
  stale: 'This package observation is no longer current. Inspect again before planning maintenance.',
  unverified: 'Package-index freshness is unverified. Refresh the indexes before relying on this list.',
  packages: 'Available packages', held: 'Installed packages on hold', indexes: 'Last verified index refresh', unknown: 'Unverified',
  none: 'No eligible security packages were found in the refreshed indexes.', noneUnverified: 'This snapshot lists no packages; current update availability is unverified.',
  security: 'Security update', dependency: 'Release dependency', installed: 'Installed', candidate: 'Available', newPackage: 'New dependency', checked: 'Inspected',
  limits: 'Package holds and exclusions are preserved. Inspection and index refresh do not install updates or restart the host.',
}
const tr: typeof en = {
  title: 'Ubuntu güvenlik güncellemeleri', help: 'Kullanılabilir güvenlik paketlerini inceleyin veya imzalı paket dizinlerini yenileyin.',
  install: 'Güncellemeleri ve yeniden başlatmayı incele',
  inspect: 'Paketleri incele', refresh: 'Paket dizinlerini yenile', running: 'Güvenlik paketleri kontrol ediliyor…',
  unavailable: 'Kullanılabilir güvenlik güncellemelerini görmek için paketleri inceleyin. Yönetilen sunucuda Ubuntu güncelleme araçları gereklidir.',
  failed: 'Son kontrolde kullanılabilir bir paket listesi alınamadı. Sunucu kullanılabilir olduğunda tekrar inceleyin.',
  stale: 'Bu paket gözlemi artık güncel değil. Bakım planlamadan önce tekrar inceleyin.',
  unverified: 'Paket dizinlerinin güncelliği doğrulanmadı. Bu listeye güvenmeden önce dizinleri yenileyin.',
  packages: 'Kullanılabilir paketler', held: 'Güncellemesi bekletilen kurulu paketler', indexes: 'Son doğrulanan dizin yenilemesi', unknown: 'Doğrulanmadı',
  none: 'Yenilenen dizinlerde uygun güvenlik paketi bulunamadı.', noneUnverified: 'Bu anlık görüntüde paket yok; güncel güncelleme durumu doğrulanmadı.',
  security: 'Güvenlik güncellemesi', dependency: 'Sürüm bağımlılığı', installed: 'Kurulu', candidate: 'Kullanılabilir', newPackage: 'Yeni bağımlılık', checked: 'İncelendi',
  limits: 'Paket bekletmeleri ve istisnaları korunur. İnceleme ve dizin yenileme güncelleme kurmaz veya sunucuyu yeniden başlatmaz.',
}
const c = computed(() => locale.value === 'tr' ? tr : en)
const busy = computed(() => ['queued', 'running'].includes(props.operation?.status ?? ''))
const data = computed<SecurityUpdateSnapshot | undefined>(() => props.operation?.status === 'succeeded' && props.operation.result.data?.available === true ? props.operation.result.data : undefined)
const current = computed(() => props.online && !!data.value && props.now - data.value.observed_at >= 0 && props.now - data.value.observed_at <= 120)
const freshIndexes = computed(() => !!data.value && data.value.index_freshness === 'fresh' && data.value.index_refreshed_at != null && props.now - data.value.index_refreshed_at >= 0 && props.now - data.value.index_refreshed_at <= 21600)
function date(value: number | null) { return value == null ? c.value.unknown : new Date(value * 1000).toLocaleString(locale.value) }
function request(action: string) {
  if ((action === 'security_updates' && !props.canInspect) || (action === 'refresh_security_updates' && !props.canRefresh)) return
  emit('request', action, {}, c.value.title)
}
function install() {
  if (!props.canInstall || !current.value || !freshIndexes.value || !data.value?.count) return
  emit('request', 'apply_security_updates', {maintenance_id: crypto.randomUUID().replaceAll('-', ''), package_fingerprint: data.value.fingerprint}, `${c.value.title} · ${data.value.count}`)
}
</script>
