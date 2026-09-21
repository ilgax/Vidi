<template>
  <section class="surface space-y-5">
    <header class="flex flex-wrap items-start justify-between gap-3">
      <div><h2 class="font-semibold">{{ c.title }}</h2><p class="mt-1 text-xs text-slate-500">{{ c.observed }}: {{ date(host.observation.observed_at) }}</p></div>
      <span class="text-xs text-slate-500">{{ c.executor }}: {{ host.observation.executor_version ?? c.unknown }}</span>
    </header>
    <p v-if="!fresh" role="status" class="text-sm text-amber-700 dark:text-amber-300">{{ c.stale }}</p>
    <div class="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
      <article v-for="card in cards" :key="card.metric" class="rounded-lg border border-slate-200 p-4 dark:border-slate-800">
        <h3 class="text-sm text-slate-500">{{ labels[card.metric] }}</h3>
        <p class="mt-2 text-2xl font-medium">{{ fresh ? percent(resourceMetric(host.observation, card.metric)?.value) : c.unknown }}</p>
        <p class="mt-2 text-xs text-slate-500">{{ fresh ? card.detail : c.staleShort }}</p>
      </article>
    </div>
    <p class="text-xs text-slate-500">{{ c.cpuHelp }} {{ fresh && host.observation.cpu ? `${c.interval}: ${host.observation.cpu.interval_seconds.toFixed(1)}s` : '' }}</p>

    <section class="space-y-3" :aria-label="c.history">
      <div class="flex flex-wrap items-end justify-between gap-3">
        <label class="text-sm">{{ c.metric }}<select v-model="metric" :aria-label="c.metric" class="input mt-1 block max-w-full"><option v-for="(label, key) in labels" :key="key" :value="key">{{ label }}</option></select></label>
        <div class="flex flex-wrap gap-2"><button class="btn-secondary" :aria-pressed="!hourly" @click="hourly = false">{{ c.day }}</button><button class="btn-secondary" :aria-pressed="hourly" @click="hourly = true">{{ c.month }}</button><button class="btn-secondary" :disabled="loading" @click="load">{{ c.refresh }}</button></div>
      </div>
      <p class="text-xs text-slate-500">{{ hourly ? c.hourly : c.detailed }} {{ c.gaps }} {{ metric.startsWith('docker_') ? c.rounded : '' }}</p>
      <p v-if="error" role="alert" class="text-sm text-amber-700 dark:text-amber-300">{{ c.failed }}</p>
      <p v-if="loading && !samples.length" role="status" class="text-sm">{{ c.loading }}</p>
      <p v-else-if="!series.points.length" role="status" class="text-sm">{{ c.noHistory }}</p>
      <figure v-else>
        <div class="flex justify-between text-xs text-slate-500"><span>{{ format(ceiling) }}</span><span>{{ c.peak }}: {{ format(peak) }}</span></div>
        <svg viewBox="0 0 800 180" class="mt-2 h-44 w-full text-sky-600 dark:text-sky-400" role="img" :aria-label="`${labels[metric]} · ${hourly ? c.month : c.day} · ${c.peak}: ${format(peak)}`" preserveAspectRatio="none">
          <path d="M0 170H800 M0 90H800 M0 10H800" class="stroke-slate-200 dark:stroke-slate-800" fill="none" />
          <polyline v-for="(segment, index) in series.segments" :key="index" :points="segment.map(point => `${x(point.at)},${y(point.value)}`).join(' ')" fill="none" stroke="currentColor" stroke-width="2" vector-effect="non-scaling-stroke" />
          <circle v-for="point in series.points" :key="point.at" :cx="x(point.at)" :cy="y(point.value)" r="1.5" fill="currentColor"><title>{{ date(point.at) }} · {{ format(point.value) }}</title></circle>
        </svg>
        <figcaption class="mt-1 flex flex-wrap justify-between gap-2 text-xs text-slate-500"><span>{{ date(start) }}</span><span>{{ date(now) }}</span></figcaption>
        <details class="mt-3 text-sm"><summary class="cursor-pointer">{{ c.values }}</summary><div class="mt-2 max-h-64 overflow-auto"><table class="w-full text-left text-xs"><thead><tr><th scope="col" class="py-2">{{ c.observed }}</th><th scope="col" class="py-2">{{ labels[metric] }}</th></tr></thead><tbody><tr v-for="point in series.points" :key="point.at" class="border-t border-slate-200 dark:border-slate-800"><td class="py-2">{{ date(point.at) }}</td><td class="py-2">{{ format(point.value) }}</td></tr></tbody></table></div></details>
      </figure>
    </section>

    <section class="space-y-3">
      <h3 class="font-medium">{{ c.docker }}</h3>
      <p class="text-xs text-slate-500">{{ c.rounded }} {{ c.observed }}: {{ date(host.observation.docker_disk?.observed_at) }}</p>
      <p v-if="!diskFresh" class="text-sm">{{ c.unknown }}</p>
      <div v-else class="grid gap-3 sm:grid-cols-2">
        <article v-for="row in host.observation.docker_disk?.rows" :key="row.category" class="rounded border border-slate-200 p-3 text-sm dark:border-slate-800">
          <div class="flex justify-between gap-2"><strong>{{ category(row.category) }}</strong><span>{{ row.size }}</span></div>
          <p class="mt-1 text-xs text-slate-500">{{ c.active }}: {{ row.active }} / {{ row.total }} · {{ c.reclaimable }}: {{ row.reclaimable }}</p>
        </article>
      </div>
      <p class="text-xs text-slate-500">{{ c.reclaimHelp }}</p>
    </section>

    <section v-if="host.role === 'production'" class="space-y-3">
      <h3 class="font-medium">{{ c.containers }}</h3><p class="text-xs text-slate-500">{{ c.containerHelp }}</p>
      <article v-for="service in services" :key="service" class="border-t border-slate-200 pt-3 dark:border-slate-800">
        <div class="flex flex-wrap justify-between gap-2"><strong>{{ service }}</strong><span v-if="!container(service)" class="text-sm text-slate-500">{{ c.unknown }}</span></div>
        <template v-if="container(service)">
          <p class="mt-1 break-all font-mono text-xs text-slate-500">{{ container(service)!.container_id.slice(0, 12) }}</p>
          <dl class="mt-3 grid gap-3 text-sm sm:grid-cols-2 lg:grid-cols-3">
            <div><dt class="text-xs text-slate-500">{{ c.restarts }}</dt><dd>{{ container(service)!.restart_count }}</dd></div>
            <div><dt class="text-xs text-slate-500">{{ c.oom }}</dt><dd :class="container(service)!.oom_killed ? 'text-amber-700 dark:text-amber-300' : ''">{{ container(service)!.oom_killed ? c.yes : c.no }}</dd></div>
            <div><dt class="text-xs text-slate-500">{{ c.memoryLimit }}</dt><dd>{{ limit(container(service)!.memory_limit_bytes) }}</dd></div>
            <div><dt class="text-xs text-slate-500">{{ c.memoryReservation }}</dt><dd>{{ limit(container(service)!.memory_reservation_bytes) }}</dd></div>
            <div><dt class="text-xs text-slate-500">{{ c.cpuLimit }}</dt><dd>{{ cpuLimit(container(service)!) }}</dd></div>
            <div><dt class="text-xs text-slate-500">{{ c.swapLimit }}</dt><dd>{{ swapLimit(container(service)!) }}</dd></div>
            <div><dt class="text-xs text-slate-500">{{ c.cpuSet }}</dt><dd class="break-all">{{ container(service)!.cpuset || c.notSet }}</dd></div>
            <div><dt class="text-xs text-slate-500">{{ c.cpuShares }}</dt><dd>{{ container(service)!.cpu_shares || c.notSet }}</dd></div>
            <div><dt class="text-xs text-slate-500">{{ c.pids }}</dt><dd>{{ (container(service)!.pids_limit ?? 0) > 0 ? container(service)!.pids_limit : c.notSet }}</dd></div>
          </dl>
        </template>
      </article>
    </section>
  </section>
</template>

<script setup lang="ts">
import {computed, onUnmounted, ref, watch} from 'vue'
import {useI18n} from 'vue-i18n'
import {operationsApi as api, type OperationsHost} from '../operations'
import {freshResource, resourceMetric, resourceSeries, type ContainerResources, type ResourceSample} from '../resourceUsage'
const props = defineProps<{host: OperationsHost; now: number}>()
const {locale} = useI18n()
const en = {
  title: 'Host resources', observed: 'Observed', executor: 'Executor version', unknown: 'Unavailable',
  stale: 'Live resource measurements are unavailable. Retained history is shown at its original time.', staleShort: 'No current measurement',
  cpu: 'CPU busy', memory: 'Memory used', diskUsed: 'Disk used', inodes: 'Inodes used', swap: 'Swap used', iowait: 'CPU I/O wait', steal: 'CPU stolen time',
  cpuHelp: 'CPU busy excludes idle, I/O wait and stolen time. The first reading needs a second measurement.', interval: 'Measurement interval',
  available: 'Available', cores: 'CPU cores', noSwap: 'No swap configured', history: 'Resource history', metric: 'Metric', day: '24 hours', month: '30 days', refresh: 'Refresh history',
  hourly: 'Hourly peaks from retained measurements.', detailed: 'Detailed measurements from the last 24 hours.', gaps: 'Gaps mean no measurement; they are not zero usage.',
  rounded: 'Docker sizes are rounded estimates.', failed: 'History could not be refreshed. Previously loaded readings retain their original times.', loading: 'Loading history…', noHistory: 'No measurements for this metric in the selected period.', peak: 'Peak', values: 'View measurement table',
  docker: 'Docker storage', images: 'Images', dockerContainers: 'Container files', volumes: 'Local volumes', cache: 'Build cache', active: 'Active objects', reclaimable: 'Reported reclaimable',
  reclaimHelp: 'Reclaimable space is Docker’s estimate, not approval to delete retained images, backups or volumes.',
  containers: 'Container limits and failure evidence', containerHelp: 'Counts apply to the shown container identity and reset on replacement. OOM records Docker’s current state, not a complete failure history. Limits are configured values, not live container usage.',
  restarts: 'Restart count', oom: 'OOM recorded', yes: 'Yes', no: 'No', memoryLimit: 'Memory limit', memoryReservation: 'Memory reservation', cpuLimit: 'CPU quota (cores)', swapLimit: 'Memory + swap limit', cpuSet: 'Allowed CPU set', cpuShares: 'CPU scheduling weight', pids: 'Process limit', notSet: 'Not set', unlimited: 'Unlimited swap',
}
const tr: typeof en = {
  title: 'Sunucu kaynakları', observed: 'Ölçüm zamanı', executor: 'Yürütücü sürümü', unknown: 'Kullanılamıyor',
  stale: 'Güncel kaynak ölçümleri kullanılamıyor. Saklanan geçmiş, asıl ölçüm zamanıyla gösterilir.', staleShort: 'Güncel ölçüm yok',
  cpu: 'CPU kullanımı', memory: 'Bellek kullanımı', diskUsed: 'Disk kullanımı', inodes: 'Inode kullanımı', swap: 'Takas kullanımı', iowait: 'CPU G/Ç beklemesi', steal: 'CPU çalınan süre',
  cpuHelp: 'CPU kullanımı boşta geçen, G/Ç bekleme ve çalınan süreyi içermez. İlk okuma için ikinci ölçüm gerekir.', interval: 'Ölçüm aralığı',
  available: 'Kullanılabilir', cores: 'CPU çekirdeği', noSwap: 'Takas yapılandırılmamış', history: 'Kaynak geçmişi', metric: 'Ölçüm', day: '24 saat', month: '30 gün', refresh: 'Geçmişi yenile',
  hourly: 'Saklanan ölçümlerin saatlik en yüksek değerleri.', detailed: 'Son 24 saatin ayrıntılı ölçümleri.', gaps: 'Boşluklar ölçüm olmadığını gösterir; sıfır kullanım değildir.',
  rounded: 'Docker boyutları yuvarlanmış tahminlerdir.', failed: 'Geçmiş yenilenemedi. Önceki okumalar asıl ölçüm zamanlarını korur.', loading: 'Geçmiş yükleniyor…', noHistory: 'Seçilen dönemde bu kaynak için ölçüm yok.', peak: 'En yüksek', values: 'Ölçüm tablosunu göster',
  docker: 'Docker depolama', images: 'İmajlar', dockerContainers: 'Kapsayıcı dosyaları', volumes: 'Yerel birimler', cache: 'Derleme önbelleği', active: 'Etkin nesneler', reclaimable: 'Geri kazanılabilir tahmini alan',
  reclaimHelp: 'Geri kazanılabilir alan Docker tahminidir; saklanan imaj, yedek veya birimleri silme onayı değildir.',
  containers: 'Kapsayıcı sınırları ve hata kanıtları', containerHelp: 'Sayaçlar gösterilen kapsayıcıya aittir ve kapsayıcı değiştiğinde sıfırlanır. OOM, tam hata geçmişini değil Docker’ın mevcut kaydını gösterir. Sınırlar anlık kullanım değil, yapılandırılmış değerlerdir.',
  restarts: 'Yeniden başlatma sayısı', oom: 'OOM kaydı', yes: 'Evet', no: 'Hayır', memoryLimit: 'Bellek sınırı', memoryReservation: 'Bellek rezervasyonu', cpuLimit: 'CPU kotası (çekirdek)', swapLimit: 'Bellek + takas sınırı', cpuSet: 'İzin verilen CPU kümesi', cpuShares: 'CPU zamanlama ağırlığı', pids: 'İşlem sınırı', notSet: 'Ayarlanmamış', unlimited: 'Sınırsız takas',
}
const c = computed(() => locale.value === 'tr' ? tr : en)
const labels = computed<Record<string, string>>(() => ({cpu_busy_percent: c.value.cpu, memory_used_percent: c.value.memory, disk_used_percent: c.value.diskUsed, inodes_used_percent: c.value.inodes, swap_used_percent: c.value.swap, cpu_iowait_percent: c.value.iowait, cpu_steal_percent: c.value.steal, docker_images_bytes: c.value.images, docker_containers_bytes: c.value.dockerContainers, docker_volumes_bytes: c.value.volumes, docker_build_cache_bytes: c.value.cache}))
const services = ['admin', 'core', 'dns', 'mdm', 'proxy', 'postgres', 'relay']
const fresh = computed(() => props.host.online && freshResource(props.host.observation.observed_at, props.now))
const diskFresh = computed(() => props.host.online && freshResource(props.host.observation.docker_disk?.observed_at, props.now, 360))
const cards = computed(() => [
  {metric: 'cpu_busy_percent', detail: `${c.value.cores}: ${props.host.observation.cpu?.cores ?? c.value.unknown}`},
  {metric: 'memory_used_percent', detail: `${c.value.available}: ${bytes(props.host.observation.memory?.MemAvailable)}`},
  {metric: 'disk_used_percent', detail: `${c.value.available}: ${bytes(props.host.observation.disk?.free)}`},
  {metric: 'swap_used_percent', detail: props.host.observation.memory?.SwapTotal === 0 ? c.value.noSwap : `${c.value.available}: ${bytes(props.host.observation.memory?.SwapFree)}`},
])
const metric = ref('cpu_busy_percent'), hourly = ref(false), samples = ref<ResourceSample[]>([]), loading = ref(false), error = ref(false)
const start = computed(() => props.now - (hourly.value ? 30 : 1) * 86400)
const series = computed(() => resourceSeries(samples.value, metric.value, hourly.value, start.value, props.now))
const peak = computed(() => Math.max(0, ...series.value.points.map(point => point.value)))
const ceiling = computed(() => metric.value.endsWith('_percent') ? 100 : Math.max(1, peak.value))
function x(at: number) { return 800 * (at - start.value) / (props.now - start.value) }
function y(value: number) { return 170 - 160 * value / ceiling.value }
function percent(value?: number | null) { return value == null || !Number.isFinite(value) ? c.value.unknown : `${value.toFixed(1)}%` }
function bytes(value?: number) { if (value == null || !Number.isFinite(value) || value < 0) return c.value.unknown; const power = value ? Math.min(4, Math.floor(Math.log(value) / Math.log(1024))) : 0; return `${(value / 1024 ** power).toFixed(1)} ${['B', 'KiB', 'MiB', 'GiB', 'TiB'][power]}` }
function format(value: number) { return metric.value.endsWith('_percent') ? percent(value) : bytes(value) }
function date(at?: number) { return typeof at === 'number' && Number.isFinite(at) ? new Date(at * 1000).toLocaleString(locale.value) : c.value.unknown }
function category(name: string) { return ({Images: c.value.images, Containers: c.value.dockerContainers, 'Local Volumes': c.value.volumes, 'Build Cache': c.value.cache} as Record<string, string>)[name] ?? c.value.unknown }
function container(service: string) { return fresh.value ? props.host.observation.container_resources?.find(item => item.service === service) : undefined }
function limit(value: number) { return value > 0 ? bytes(value) : c.value.notSet }
function cpuLimit(value: ContainerResources) { return value.nano_cpus > 0 ? (value.nano_cpus / 1e9).toLocaleString(locale.value) : value.cpu_period > 0 && value.cpu_quota > 0 ? (value.cpu_quota / value.cpu_period).toLocaleString(locale.value) : c.value.notSet }
function swapLimit(value: ContainerResources) { return value.memory_swap_limit_bytes === -1 ? c.value.unlimited : limit(value.memory_swap_limit_bytes) }
let request = 0, controller: AbortController | undefined
async function load() {
  const current = ++request
  controller?.abort(); controller = new AbortController(); loading.value = true; error.value = false
  try { const {data} = await api.get(`/resources/${encodeURIComponent(props.host.id)}`, {params: {hourly: hourly.value}, signal: controller.signal}); if (current === request) samples.value = data.samples }
  catch { if (current === request) error.value = true }
  finally { if (current === request) loading.value = false }
}
watch([() => props.host.id, hourly], () => { samples.value = []; void load() }, {immediate: true})
watch(() => Math.floor(props.now / 30), () => { if (document.visibilityState === 'visible' && !loading.value) void load() })
onUnmounted(() => { ++request; controller?.abort() })
</script>
