<template>
  <section class="surface space-y-4" aria-labelledby="log-search-title">
    <div class="flex flex-wrap justify-between items-center gap-3"><h2 id="log-search-title" class="font-semibold">{{ c.title }}</h2><button type="button" class="btn-secondary" :disabled="!snapshot" @click="download">{{ c.export }}</button></div>
    <p class="text-sm text-slate-500">{{ c.help }}</p>
    <form class="grid gap-3 sm:grid-cols-2 lg:grid-cols-3" @submit.prevent="search(false)">
      <label>{{ c.source }}<select v-model="source" class="input block w-full mt-1" :aria-label="c.source" :disabled="live"><option v-for="service in sources" :key="service" :value="service">{{ service }}</option></select></label>
      <label>{{ c.since }}<input v-model="since" class="input block w-full mt-1" type="datetime-local" step="1" required :aria-label="c.since" :disabled="live" /></label>
      <label>{{ c.until }}<input v-model="until" class="input block w-full mt-1" type="datetime-local" step="1" required :aria-label="c.until" :disabled="live" /></label>
      <label>{{ c.severity }}<select v-model="severity" class="input block w-full mt-1" :aria-label="c.severity" :disabled="live"><option v-for="level in logSeverities" :key="level" :value="level">{{ c.levels[level] }}</option></select></label>
      <label>{{ c.request }}<input v-model="requestId" class="input block w-full mt-1" maxlength="128" :aria-label="c.request" :disabled="live" autocomplete="off" /></label>
      <label v-for="field in correlationFields" :key="field.key">{{ field.label }}<input v-model="correlation[field.key]" class="input block w-full mt-1" :maxlength="field.key === 'text' ? 200 : 128" :aria-label="field.label" :disabled="live" autocomplete="off" /></label>
      <div class="flex flex-wrap gap-2 items-end"><button v-for="minutes in [15,60,360,1440]" :key="minutes" type="button" class="btn-secondary" :disabled="live" @click="preset(minutes)">{{ minutes < 60 ? `${minutes}m` : `${minutes/60}h` }}</button></div>
      <div class="flex flex-wrap gap-2 items-end"><button class="btn-primary" :disabled="!canSearch || !valid || live">{{ c.search }}</button><button type="button" class="btn-secondary" :disabled="!live && (!canSearch || !valid)" :aria-pressed="live" @click="toggleLive">{{ live ? c.stop : c.live }}</button></div>
    </form>
    <p v-if="!valid" role="alert" class="text-sm text-rose-600 dark:text-rose-400">{{ c.invalid }}</p>
    <p v-if="live" role="status" class="text-sm">{{ c.liveHelp }}</p>
    <p v-if="matchingOperation && ['queued', 'running'].includes(matchingOperation.status)" role="status">{{ c.loading }}</p>
    <p v-else-if="matchingOperation && matchingOperation.status !== 'succeeded'" role="alert">{{ c.failed }}</p>
    <template v-if="snapshot">
      <p class="text-sm">{{ snapshot.source }} · {{ date(snapshot.since) }} – {{ date(snapshot.until) }}</p>
      <p class="text-sm text-slate-500">{{ c.scanned }}: {{ snapshot.scanned }} · {{ c.matches }}: {{ snapshot.entries.length }} · {{ c.captured }}: {{ date(snapshot.observed_at) }}</p>
      <p v-if="snapshot.truncated" role="status" class="rounded border border-amber-400 p-3 text-sm">{{ c.truncated }}</p>
      <p v-if="snapshot.failed_sources?.length" role="alert">{{ locale === 'tr' ? 'Alınamayan kaynaklar' : 'Sources unavailable' }}: {{ snapshot.failed_sources.join(', ') }}</p>
      <p v-if="!snapshot.entries.length" class="text-slate-500">{{ c.empty }}</p>
      <template v-else>
        <ol class="space-y-3" :aria-label="c.results">
          <li v-for="(row, index) in pageEntries" :key="index" class="rounded border border-slate-200 p-3 dark:border-slate-700">
            <p class="text-xs text-slate-500 break-all">{{ row.timestamp ?? c.timeUnknown }} · {{ c.levels[row.severity] }}<span v-if="row.request_id"> · {{ c.request }}: {{ row.request_id }}</span></p>
            <p class="text-xs mt-1">{{ row.service }} <span v-if="row.device_id" class="font-mono">{{ row.device_id }}</span></p><details class="mt-2"><summary class="cursor-pointer text-sm">{{ locale === 'tr' ? 'Ham günlük' : 'Raw log' }}</summary><pre class="mt-2 text-xs whitespace-pre-wrap break-all">{{ row.message }}</pre></details>
          </li>
        </ol>
        <nav class="flex items-center justify-between gap-3" :aria-label="c.pages"><button type="button" class="btn-secondary" :disabled="page === 0" @click="page--">{{ c.newer }}</button><span role="status">{{ page + 1 }} / {{ pageCount }}</span><button type="button" class="btn-secondary" :disabled="page + 1 >= pageCount" @click="page++">{{ c.older }}</button></nav>
      </template>
    </template>
    <p v-else-if="!matchingOperation" class="text-sm text-slate-500">{{ c.noCapture }}</p>
  </section>
</template>

<script setup lang="ts">
import {computed, onMounted, onUnmounted, ref, watch} from 'vue'
import {useI18n} from 'vue-i18n'
import type {Operation, OperationsHost} from '../operations'
import {exportLogCapture, logLocalTime, logSeverities, sameLogQuery, validLogQuery, type LogCapture, type LogQuery, type LogSeverity} from '../operationsLogs'
const props = defineProps<{host: OperationsHost; canSearch: boolean; operation?: Operation}>()
const emit = defineEmits<{request: [action: string, args: Record<string, unknown> ]}>()
const {locale} = useI18n()
const sources = computed(() => props.host.role === 'production' ? ['all', 'core', 'dns', 'relay', 'mdm', 'admin', 'proxy', 'operations', 'postgres', 'vidi-backup.timer', 'vidi-backup-request.timer', 'vidi-backup-watchdog.timer'] : ['vidi-backup-verify.timer'])
const source = ref(sources.value[0]!), since = ref(logLocalTime(Date.now() - 1800000)), until = ref(logLocalTime(Date.now())), severity = ref<LogSeverity>('all'), requestId = ref(''), page = ref(0), live = ref(false)
let liveUntil = 0, interval: ReturnType<typeof setInterval>
const correlation = ref({device_id:'',message_id:'',command_uuid:'',text:''})
const correlationFields = computed(() => [
  {key:'device_id' as const,label:locale.value==='tr'?'Cihaz UUID':'Device UUID'},
  {key:'message_id' as const,label:'Message ID'}, {key:'command_uuid' as const,label:'Command UUID'},
  {key:'text' as const,label:locale.value==='tr'?'Metin ara':'Text search'},
])
const query = computed<LogQuery>(() => ({service: source.value, since: Math.floor(new Date(since.value).getTime() / 1000), until: Math.floor(new Date(until.value).getTime() / 1000), severity: severity.value, request_id: requestId.value.trim(), ...Object.fromEntries(Object.entries(correlation.value).filter(([,value])=>value).map(([key,value])=>[key,value.trim()]))}))
function preset(minutes:number){since.value=logLocalTime(Date.now()-minutes*60000);until.value=logLocalTime(Date.now())}
const initial = new URLSearchParams(window.location.search)
if (initial.get('service') && sources.value.includes(initial.get('service')!)) source.value=initial.get('service')!
for(const key of ['since','until'] as const){const value=Number(initial.get(key));if(value>0&&Number.isFinite(value)){if(key==='since')since.value=logLocalTime(value*1000);else until.value=logLocalTime(value*1000)}}
requestId.value=initial.get('request_id') || ''
for(const key of ['device_id','message_id','command_uuid','text'] as const)correlation.value[key]=initial.get(key)||''
if(logSeverities.includes(initial.get('severity') as LogSeverity))severity.value=initial.get('severity') as LogSeverity
const valid = computed(() => validLogQuery(query.value))
const matchingOperation = computed(() => props.operation?.host === props.host.id && sameLogQuery(props.operation.arguments, query.value) ? props.operation : undefined)
const snapshot = computed<LogCapture | undefined>(() => matchingOperation.value?.status === 'succeeded' && matchingOperation.value.result.data?.format === 1 ? matchingOperation.value.result.data : undefined)
const pageCount = computed(() => Math.max(1, Math.ceil((snapshot.value?.entries.length ?? 0) / 50)))
const pageEntries = computed(() => [...(snapshot.value?.entries ?? [])].reverse().slice(page.value * 50, (page.value + 1) * 50))
const c = computed(() => locale.value === 'tr' ? {
  title: 'Günlük arama', help: 'Seçilen aralıktaki en yeni 500 satıra kadar arar. Zamanlar yerel saatinizdedir; aralık en fazla 24 saat olabilir. Kimlik bilgileri filtrelemeden önce gizlenir.', source: 'Kaynak', since: 'Başlangıç', until: 'Bitiş', severity: 'Düzey', request: 'İstek kimliği', search: 'Günlükleri ara', export: 'Gizlenmiş günlükleri indir', live: 'Canlı izlemeyi başlat', stop: 'Canlı izlemeyi durdur', liveHelp: 'Son 30 dakika, görünür sekmede 30 saniyede bir yenilenir. Canlı izleme 10 dakika sonra durur.', invalid: 'En fazla 24 saatlik geçerli bir aralık ve tam istek kimliği girin.', loading: 'Günlükler alınıyor…', failed: 'Günlük alma tamamlanmadı. İşlem geçmişindeki sonucu inceleyin.', scanned: 'Taranan satır', matches: 'Eşleşme', captured: 'Alınma zamanı', truncated: 'Bu yakalama sınıra ulaştı veya büyük satırlar atlandı. Daha fazla kayıt aramak için zaman aralığını daraltın.', empty: 'Bu sınırlı yakalamada eşleşen satır yok.', results: 'Günlük sonuçları, yeniden eskiye', timeUnknown: 'Zaman gizli veya alınamıyor', pages: 'Günlük sonuç sayfaları', newer: 'Daha yeni', older: 'Daha eski', noCapture: 'Bu filtreler için bir arama çalıştırın.', levels: {all: 'Tümü', debug: 'Hata ayıklama', info: 'Bilgi', warning: 'Uyarı', error: 'Hata', critical: 'Kritik', unknown: 'Bilinmiyor'},
} : {
  title: 'Log search', help: 'Searches up to 500 recent lines in the selected range. Times use your local time zone; each range can cover up to 24 hours. Credentials are redacted before filtering.', source: 'Source', since: 'From', until: 'To', severity: 'Severity', request: 'Request ID', search: 'Search logs', export: 'Export redacted logs', live: 'Start live tail', stop: 'Stop live tail', liveHelp: 'Follows the last 30 minutes every 30 seconds while this tab is visible. Live tail stops after 10 minutes.', invalid: 'Enter a valid range of up to 24 hours and a complete request ID.', loading: 'Capturing logs…', failed: 'Log capture did not complete. Review the result in operation history.', scanned: 'Lines scanned', matches: 'Matches', captured: 'Captured', truncated: 'This capture reached a limit or omitted oversized lines. Narrow the time range to search for more records.', empty: 'No matching lines in this bounded capture.', results: 'Log results, newest first', timeUnknown: 'Time redacted or unavailable', pages: 'Log result pages', newer: 'Newer', older: 'Older', noCapture: 'Run a search for these filters.', levels: {all: 'All', debug: 'Debug', info: 'Info', warning: 'Warning', error: 'Error', critical: 'Critical', unknown: 'Unknown'},
})
function date(value: number) { return new Date(value * 1000).toLocaleString(locale.value) }
function search(rolling: boolean) {
  if (!props.canSearch || !props.host.online) return
  if (rolling) { since.value = logLocalTime(Date.now() - 1800000); until.value = logLocalTime(Date.now()) }
  if (!valid.value) return
  emit('request', 'search_logs', {...query.value})
}
function toggleLive() { if (live.value) { live.value = false; return }; liveUntil = Date.now() + 600000; live.value = true; search(true) }
function download() {
  if (!snapshot.value) return
  const url = URL.createObjectURL(new Blob([exportLogCapture(snapshot.value)], {type: 'text/plain;charset=utf-8'}))
  const link = document.createElement('a'); link.href = url; link.download = `vidi-logs-${snapshot.value.source}.txt`; link.click(); setTimeout(() => URL.revokeObjectURL(url), 1000)
}
watch(() => props.operation?.id, () => { page.value = 0 })
watch(() => props.operation?.status, status => { if (status === 'failed' || status === 'unknown') live.value = false })
watch(() => props.host.online, online => { if (!online) live.value = false })
watch(() => props.host.id, () => { live.value = false; page.value = 0; source.value = sources.value[0]!; requestId.value = ''; severity.value = 'all' })
onMounted(() => { interval = setInterval(() => { if (!live.value) return; if (Date.now() >= liveUntil) { live.value = false; return }; if (document.visibilityState === 'visible') search(true) }, 30000) })
onUnmounted(() => { clearInterval(interval); live.value = false })
</script>
