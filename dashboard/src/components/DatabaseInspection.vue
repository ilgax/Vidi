<template>
  <section class="surface space-y-4">
    <h2 class="font-semibold">{{ c.title }}</h2>
    <p class="text-sm text-slate-500">{{ c.help }}</p>
    <p v-if="!data?.summary" role="status">{{ c.empty }}</p>
    <template v-else>
      <p class="text-xs text-slate-500">{{ c.observed }}: {{ date(data.summary.observed_at) }}</p>
      <p v-if="!fresh" role="status" class="text-amber-700 dark:text-amber-300">{{ c.stale }}</p>
      <p v-if="data.summary.recovering" role="alert" class="text-amber-700 dark:text-amber-300">{{ c.recovering }}</p>
      <div class="grid grid-cols-2 sm:grid-cols-4 gap-4">
        <div><p class="text-xs text-slate-500">{{ c.connections }}</p><p class="text-xl">{{ data.summary.connections }} / {{ data.summary.max_connections }}</p></div>
        <div><p class="text-xs text-slate-500">{{ c.headroom }}</p><p class="text-xl">{{ headroom }}</p></div>
        <div><p class="text-xs text-slate-500">{{ c.blocked }}</p><p class="text-xl">{{ data.summary.blocked }}</p></div>
        <div><p class="text-xs text-slate-500">{{ c.idle }}</p><p class="text-xl">{{ data.summary.idle_transactions }}</p></div>
      </div>
      <progress class="w-full h-3 accent-sky-600" :aria-label="c.connections" :value="data.summary.connections" :max="data.summary.max_connections" />
      <p class="text-xs text-slate-500">{{ c.capacityHelp }} {{ c.reserved }}: {{ data.summary.reserved }}</p>
      <details>
        <summary class="cursor-pointer">{{ c.byService }}</summary>
        <div v-for="app in data.applications" :key="app.application + app.state" class="flex flex-wrap justify-between gap-2 text-sm border-t border-slate-200 dark:border-slate-800 py-2 mt-1">
          <span>{{ app.application === 'other' ? c.other : app.application }} · {{ stateLabel(app.state) }}</span><strong>{{ app.connections }}</strong>
        </div>
      </details>
      <div class="space-y-3">
        <h3 class="font-medium">{{ c.sessions }}</h3>
        <p class="text-xs text-slate-500">{{ c.sessionsHelp }}</p>
        <p v-if="data.summary.truncated" role="status" class="text-amber-700 dark:text-amber-300">{{ c.truncated }}</p>
        <p v-if="!data.sessions.length" class="text-sm">{{ c.noSessions }}</p>
        <article v-for="session in data.sessions" :key="session.target" class="border-t border-slate-200 dark:border-slate-800 pt-3 space-y-2">
          <div class="flex flex-wrap justify-between gap-2"><strong>{{ session.application === 'other' ? c.other : session.application }} · PID {{ session.pid }}</strong><span class="text-sm">{{ stateLabel(session.state) }}</span></div>
          <p class="text-sm">{{ c.blocks }}: {{ session.blocking_count }} · {{ c.transaction }}: {{ Math.round(session.transaction_age_seconds) }}s · {{ c.query }}: {{ Math.round(session.query_age_seconds) }}s</p>
          <p v-if="session.blockers.length" class="text-xs text-slate-500">{{ c.waitsFor }}: {{ session.blockers.join(', ') }}</p>
          <div class="flex flex-wrap items-start gap-2">
            <button v-if="session.can_cancel" class="btn-secondary" :disabled="!fresh || !canCancel" @click="request('cancel_database_query', session)">{{ c.cancel }}</button>
            <details v-if="session.can_terminate" class="text-sm">
              <summary class="cursor-pointer py-2">{{ c.termination }}</summary>
              <p class="my-2 max-w-xl">{{ c.terminateHelp }}</p>
              <button class="btn-secondary" :disabled="!fresh || !canTerminate" @click="request('terminate_database_session', session)">{{ c.terminate }}</button>
            </details>
            <p v-if="!session.can_cancel && !session.can_terminate" class="text-xs text-slate-500">{{ c.protected }}</p>
          </div>
        </article>
      </div>
      <details>
        <summary class="cursor-pointer">{{ c.storage }} · {{ bytes(data.summary.database_bytes) }}</summary>
        <p class="text-xs text-slate-500 my-3">{{ c.storageHelp }}</p>
        <article v-for="table in data.tables" :key="table.name" class="border-t border-slate-200 dark:border-slate-800 py-2 text-sm space-y-1">
          <div class="flex flex-wrap justify-between gap-2"><strong class="break-all">{{ table.name }}</strong><span>{{ bytes(table.bytes) }}</span></div>
          <p>{{ c.rows }}: {{ table.live_rows.toLocaleString(locale) }} · {{ c.deadRows }}: {{ table.dead_rows.toLocaleString(locale) }}</p>
          <p class="text-xs text-slate-500">{{ c.vacuum }}: {{ date(table.last_vacuum_at) }} · {{ c.analyze }}: {{ date(table.last_analyze_at) }}</p>
        </article>
      </details>
    </template>
  </section>
</template>

<script setup lang="ts">
import {computed} from 'vue'
import {useI18n} from 'vue-i18n'
import type {DatabaseInspection, DatabaseSession} from '../databaseInspection'
const props = defineProps<{data?: DatabaseInspection; fresh: boolean; canCancel: boolean; canTerminate: boolean}>()
const emit = defineEmits<{request: [action: string, args: Record<string, unknown>, subject: string]}>()
const {locale} = useI18n()
const headroom = computed(() => Math.max(0, (props.data?.summary.max_connections ?? 0) - (props.data?.summary.reserved ?? 0) - (props.data?.summary.connections ?? 0)))
const en = {
  title: 'Database diagnostics', help: 'Inspect current usage and blockers, then review one targeted recovery action. No query text or student data is shown.', empty: 'Run Inspect database to load a current snapshot.',
  observed: 'Observed', stale: 'This inspection is over a minute old, belongs to an earlier host revision, or the host is offline. Inspect again before acting.', recovering: 'PostgreSQL is in recovery. Session actions are disabled.',
  connections: 'Connections', headroom: 'Unreserved free slots', blocked: 'Blocked sessions', idle: 'Idle transactions', reserved: 'Reserved slots', capacityHelp: 'Counts exclude this inspection connection. Free slots are a snapshot, not a reserved application budget. Superuser clients can consume reserved slots.',
  byService: 'Usage by service and state', other: 'Other / protected', sessions: 'Blocking and long-running sessions', sessionsHelp: 'Shows blockers, lock waits, active queries over 30 seconds, and transactions idle for over a minute. Actions recheck session identity and current blocking state.',
  truncated: 'Only the first 100 problem sessions are shown.', noSessions: 'No sessions matched these conditions in this snapshot.', blocks: 'Blocks', transaction: 'Transaction age', query: 'Query age', waitsFor: 'Waiting for PID',
  cancel: 'Review query cancellation', termination: 'Session termination…', terminateHelp: 'Termination disconnects this application session and rolls back its uncommitted work. Review this separately if cancellation cannot release the blocker.', terminate: 'Review session termination', protected: 'No supported recovery action for this session.',
  storage: 'Application database storage', storageHelp: 'Top 20 public tables. Row counts are estimates. Relation sizes include indexes but exclude Timescale child chunks; database size includes all stored relations. Missing maintenance timestamps are unknown.',
  rows: 'Estimated live rows', deadRows: 'Estimated dead rows', vacuum: 'Last vacuum', analyze: 'Last analyze', unknown: 'Unknown',
  states: {active: 'Active', idle: 'Idle', 'idle in transaction': 'Idle in transaction', 'idle in transaction (aborted)': 'Idle in aborted transaction', other: 'Other / unknown'} as Record<string, string>,
}
const tr: typeof en = {
  title: 'Veritabanı tanılaması', help: 'Geçerli kullanım ve engelleyicileri inceleyin, ardından tek bir kurtarma işlemini değerlendirin. Sorgu metni veya öğrenci verisi gösterilmez.', empty: 'Güncel durumu yüklemek için Veritabanını incele işlemini çalıştırın.',
  observed: 'Gözlem', stale: 'İnceleme bir dakikadan eski, önceki sunucu sürümüne ait veya sunucu çevrimdışı. İşlemden önce tekrar inceleyin.', recovering: 'PostgreSQL kurtarma durumunda. Oturum işlemleri devre dışı.',
  connections: 'Bağlantılar', headroom: 'Ayrılmamış boş bağlantılar', blocked: 'Engellenen oturumlar', idle: 'Boşta işlemler', reserved: 'Ayrılmış bağlantılar', capacityHelp: 'Bu inceleme bağlantısı sayılmaz. Boş bağlantılar anlık gözlemdir; uygulamaya ayrılmış bütçe değildir. Süper kullanıcılar ayrılmış bağlantıları tüketebilir.',
  byService: 'Servis ve duruma göre kullanım', other: 'Diğer / korumalı', sessions: 'Engelleyen ve uzun süren oturumlar', sessionsHelp: 'Engelleyiciler, kilit beklemeleri, 30 saniyeden uzun sorgular ve bir dakikadan uzun boşta işlemler gösterilir. İşlemler oturum kimliğini ve engelleme durumunu yeniden doğrular.',
  truncated: 'Yalnızca ilk 100 sorunlu oturum gösteriliyor.', noSessions: 'Bu gözlemde koşullara uyan oturum yok.', blocks: 'Engellediği', transaction: 'İşlem süresi', query: 'Sorgu süresi', waitsFor: 'Beklenen PID',
  cancel: 'Sorgu iptalini incele', termination: 'Oturum sonlandırma…', terminateHelp: 'Sonlandırma bu uygulama bağlantısını keser ve kaydedilmemiş işlemini geri alır. İptal engellemeyi kaldıramıyorsa bunu ayrıca değerlendirin.', terminate: 'Oturum sonlandırmayı incele', protected: 'Bu oturum için desteklenen kurtarma işlemi yok.',
  storage: 'Uygulama veritabanı depolaması', storageHelp: 'En büyük 20 public tablo. Satır sayıları tahminidir. Tablo boyutu indeksleri içerir; Timescale alt parçalarını içermez. Veritabanı boyutu tüm ilişkileri kapsar. Eksik bakım zamanları bilinmiyor kabul edilir.',
  rows: 'Tahmini canlı satırlar', deadRows: 'Tahmini ölü satırlar', vacuum: 'Son vacuum', analyze: 'Son analyze', unknown: 'Bilinmiyor',
  states: {active: 'Etkin', idle: 'Boşta', 'idle in transaction': 'İşlem içinde boşta', 'idle in transaction (aborted)': 'İptal edilmiş işlem içinde boşta', other: 'Diğer / bilinmiyor'},
}
const c = computed(() => locale.value === 'tr' ? tr : en)
function date(value: number | null) { return value == null ? c.value.unknown : new Date(value * 1000).toLocaleString(locale.value) }
function bytes(value: number) { return `${(value / 1024 ** 2).toLocaleString(locale.value, {maximumFractionDigits: 1})} MiB` }
function stateLabel(value: string) { return c.value.states[value] ?? c.value.unknown }
function request(action: string, session: DatabaseSession) {
  if (!props.fresh || !props.data || (action === 'cancel_database_query' ? !props.canCancel : !props.canTerminate)) return
  emit('request', action, {inspection_id: props.data.inspection_id, target: session.target}, `${session.application} · PID ${session.pid} · ${c.value.blocks}: ${session.blocking_count}`)
}
</script>
