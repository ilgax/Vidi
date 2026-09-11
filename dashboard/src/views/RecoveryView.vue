<template>
  <main class="recovery-page min-h-screen bg-slate-50 text-slate-900 dark:bg-slate-950 dark:text-slate-100">
    <div class="mx-auto max-w-6xl p-4 sm:p-8 space-y-6">
      <header class="flex flex-wrap items-center justify-between gap-4">
        <div><p class="text-sm text-slate-500">Vidi</p><h1 class="text-2xl font-semibold">{{ c.title }}</h1></div>
        <div class="flex flex-wrap items-center gap-3"><button class="btn-secondary" @click="toggleTheme">{{ locale === 'tr' ? (isDark ? 'Açık tema' : 'Koyu tema') : (isDark ? 'Light theme' : 'Dark theme') }}</button><button class="btn-secondary" @click="locale = locale === 'tr' ? 'en' : 'tr'">{{ locale === 'tr' ? 'English' : 'Türkçe' }}</button><button v-if="user" class="btn-secondary" @click="logout">{{ c.logout }}</button></div>
      </header>
      <p v-if="error" role="alert" class="rounded border border-rose-300 p-3 text-rose-700 dark:text-rose-300">{{ error }}</p>
      <p v-if="initializing" role="status">{{ c.loading }}</p>
      <form v-else-if="!user" class="surface max-w-md space-y-4" @submit.prevent="login">
        <p class="text-sm text-slate-500">{{ c.independent }}</p>
        <label class="block">{{ c.name }}<input v-model="name" class="input mt-1 w-full" autocomplete="username" required /></label>
        <label class="block">{{ c.password }}<input v-model="password" class="input mt-1 w-full" type="password" autocomplete="current-password" required /></label>
        <button class="btn-primary" :disabled="busy">{{ c.login }}</button>
      </form>
      <template v-else>
        <section class="surface flex flex-wrap gap-3 items-center justify-between">
          <div><strong>{{ user.name }}</strong><p class="text-sm text-slate-500">{{ elevated ? c.verified : c.verifyHelp }}</p></div>
          <div class="flex flex-wrap gap-2"><button class="btn-secondary" :disabled="busy" @click="passkey('register')">{{ c.addPasskey }}</button><button v-if="user.passkeys.length" class="btn-primary" :disabled="busy" @click="passkey('authenticate')">{{ c.verify }}</button></div>
        </section>
        <div class="flex flex-wrap gap-2" role="navigation" :aria-label="c.sections">
          <button v-for="section in sections" :key="section.id" class="btn-secondary" :aria-pressed="tab === section.id" @click="tab = section.id">{{ section.label }}</button>
          <button class="btn-secondary ml-auto" :disabled="busy" @click="run(refresh)">{{ c.refresh }}</button>
        </div>
        <OperationsMonitoring v-if="tab === 'monitoring'" :elevated="elevated" />
        <template v-else-if="tab !== 'access'">
          <section v-if="!hosts.length" class="surface"><p>{{ c.noHosts }}</p></section>
          <label v-else class="block max-w-md">{{ c.host }}<select v-model="hostId" :aria-label="c.host" class="input mt-1 w-full"><option v-for="host in hosts" :key="host.id" :value="host.id">{{ host.name }} · {{ host.online ? c.online : c.offline }}</option></select></label>
          <template v-if="host">
            <div v-if="!host.online" role="status" class="rounded border border-amber-400 p-3">{{ c.stale }} {{ date(host.last_seen) }}</div>
            <div v-else-if="!host.observation.observed_at || now - host.observation.observed_at > 120" role="status" class="rounded border border-amber-400 p-3">{{ c.stale }} {{ date(host.observation.observed_at ?? null) }}</div>
            <div v-if="host.observation.recovery_required" role="alert" class="rounded border border-rose-400 p-3">{{ c.recoveryRequired }}</div>
            <div v-if="tab === 'overview'" class="grid gap-4 sm:grid-cols-3">
              <section class="surface"><h2 class="text-sm text-slate-500">{{ c.release }}</h2><p class="mt-2 text-xl">{{ host.observation.release ?? c.unknown }}</p></section>
              <section class="surface"><h2 class="text-sm text-slate-500">{{ c.diskFree }}</h2><p class="mt-2 text-xl">{{ bytes(host.observation.disk?.free) }}</p></section>
              <section class="surface"><h2 class="text-sm text-slate-500">{{ c.memoryFree }}</h2><p class="mt-2 text-xl">{{ bytes(host.observation.memory?.MemAvailable) }}</p></section>
            </div>
            <section v-if="['overview', 'services'].includes(tab)" class="surface space-y-3">
              <h2 class="font-semibold">{{ c.services }}</h2>
              <p v-if="!host.observation.services?.length" class="text-slate-500">{{ c.noObservation }}</p>
              <div v-for="service in host.observation.services" :key="service.Service" class="flex flex-wrap gap-3 justify-between border-b border-slate-200 dark:border-slate-800 py-2"><strong>{{ service.Service }}</strong><span>{{ service.State }} · {{ service.Health || c.unknown }}</span></div>
              <div v-for="timer in host.observation.timers" :key="timer.name" class="border-b border-slate-200 dark:border-slate-800 py-2"><strong>{{ timer.name }}</strong><pre class="text-xs mt-1 whitespace-pre-wrap">{{ timer.available ? timer.status : c.unknown }}</pre></div>
            </section>
            <ReleaseHistory v-if="tab === 'releases' && host.role === 'production'" :releases="host.observation.releases" />
            <section class="surface space-y-4">
              <h2 class="font-semibold">{{ c.actions }}</h2>
              <div v-if="tab === 'services'" class="flex flex-wrap gap-3 items-end"><label>{{ c.service }}<select v-model="logService" class="input block mt-1"><option v-for="service in logServices" :key="service">{{ service }}</option></select></label><button class="btn-secondary" :disabled="!available('logs')" @click="requestAction('logs', {service: logService, lines: 100})">{{ c.logs }}</button></div>
              <div class="flex flex-wrap gap-2"><button v-for="action in visibleActions" :key="action.action" :class="action.disruptive ? 'btn-secondary' : 'btn-primary'" :disabled="!available(action.action)" @click="requestAction(action.action, action.action === 'repair_timer' ? {timer: selectedTimer} : {})">{{ actionTitle(action) }}</button></div>
              <label v-if="tab === 'services' && host.capabilities.includes('repair_timer')" class="block max-w-md">{{ c.timer }}<select v-model="selectedTimer" class="input block mt-1 w-full"><option v-for="timer in host.observation.timers" :key="timer.name" :value="timer.name">{{ timer.name }}</option></select></label>
              <p class="text-xs text-slate-500">{{ c.actionHelp }}</p>
            </section>
            <section v-if="tab === 'configuration' && configuration" class="surface space-y-4">
              <h2 class="font-semibold">{{ c.settings }}</h2>
              <p class="text-sm text-slate-500">{{ c.settingsHelp }}</p>
              <form class="space-y-3" @submit.prevent="applySettings">
                <label v-for="field in configuration.settings" :key="field.key" class="block">{{ field.label }}<input v-model="changes[field.key]" class="input mt-1 w-full" :placeholder="field.value ?? c.notSet" /></label>
                <button class="btn-primary" :disabled="!available('apply_configuration') || configuration.host_revision !== host.revision || !Object.values(changes).some(Boolean)">{{ c.apply }}</button>
              </form>
              <details><summary>{{ c.otherSettings }}</summary><div v-for="field in configuration.other_settings" :key="field.key" class="flex flex-wrap gap-2 justify-between py-1 text-sm"><span class="break-all">{{ field.key }}</span><span>{{ field.configured ? c.configured : c.notSet }}</span></div></details>
            </section>
            <section v-if="tab === 'backups' && backupInventory" class="surface space-y-3">
              <h2 class="font-semibold">{{ locale === 'tr' ? 'Yedek anlık görüntüleri' : 'Backup snapshots' }}</h2>
              <p class="text-sm text-slate-500">{{ locale === 'tr' ? 'Listelenen imzalar kurtarmadan önce doğrulanmalıdır. Yükleme doğrulaması ile izole geri yükleme testi ayrı sonuçlardır.' : 'Listed signatures must be verified before recovery. Upload verification and an isolated restore test are separate results.' }}</p>
              <p v-if="backupInventory.latest_upload?.completed_at">{{ locale === 'tr' ? 'Son doğrulanmış yükleme' : 'Last verified upload' }}: {{ date(backupInventory.latest_upload.completed_at) }}</p>
              <div v-for="snapshot in backupInventory.snapshots" :key="snapshot.key" class="border-t border-slate-200 dark:border-slate-700 py-3"><p class="text-xs break-all font-mono">{{ snapshot.key }}</p><p class="mt-1">{{ bytes(snapshot.bytes) }} · {{ snapshot.signature_present ? (locale === 'tr' ? 'İmza mevcut; doğrulama gerekiyor' : 'Signature present; verification required') : (locale === 'tr' ? 'İmza eksik' : 'Signature missing') }}</p></div>
            </section>
            <BackupVerification v-if="tab === 'backups' && host.role === 'verifier'" :verification="host.observation.backup_verification" :now="now" />
          </template>
          <section class="surface space-y-3">
            <div class="flex flex-wrap justify-between items-center gap-2"><h2 class="font-semibold">{{ c.history }}</h2><a href="/ops/api/diagnostic-bundle" class="text-action" download>{{ c.export }}</a></div>
            <p v-if="!operations.length" class="text-slate-500">{{ c.noOperations }}</p>
            <article v-for="operation in operations" :key="operation.id" class="border-t border-slate-200 dark:border-slate-800 pt-3 space-y-2">
              <div class="flex flex-wrap justify-between gap-2"><strong>{{ titleFor(operation.action) }} · {{ hosts.find(item => item.id === operation.host)?.name ?? operation.host }}</strong><span>{{ stateLabel(operation.status) }} · {{ date(operation.created) }}</span><button v-if="operation.status === 'queued'" class="text-action" @click="cancel(operation.id)">{{ c.cancel }}</button></div>
              <p v-if="operation.result.message" class="text-sm">{{ operation.result.message }}</p>
              <details v-if="operation.result.output || operation.result.data"><summary>{{ c.details }}</summary><pre class="max-h-96 overflow-auto whitespace-pre-wrap break-all rounded bg-slate-100 dark:bg-slate-900 p-3 text-xs">{{ operation.result.output || formatData(operation.result.data) }}</pre></details>
            </article>
          </section>
        </template>
        <template v-else>
          <section class="surface space-y-4">
            <h2 class="font-semibold">{{ c.registerHost }}</h2>
            <form class="flex flex-wrap items-end gap-3" @submit.prevent="registerHost"><label>{{ c.name }}<input v-model="newHostName" class="input block mt-1" required maxlength="80" /></label><label>{{ c.role }}<select v-model="newHostRole" class="input block mt-1"><option value="production">{{ c.production }}</option><option value="runner">{{ c.runner }}</option><option value="verifier">{{ c.verifier }}</option></select></label><button class="btn-primary" :disabled="busy || !elevated">{{ c.register }}</button></form>
            <div v-if="newIdentity" class="rounded border border-amber-400 p-3 space-y-2"><p>{{ c.identityHelp }}</p><label class="block">{{ c.host }}<input :value="newIdentity.id" readonly class="input w-full mt-1" /></label><label class="block">{{ c.credential }}<input :value="newIdentity.token" readonly type="password" class="input w-full mt-1" /></label><button class="btn-secondary" @click="copyIdentity">{{ c.copy }}</button><button class="btn-secondary" @click="newIdentity = null">{{ c.dismiss }}</button></div>
            <div v-for="registered in hosts" :key="registered.id" class="flex flex-wrap justify-between gap-2"><span>{{ registered.name }} · {{ registered.active ? c.active : c.revoked }}</span><button v-if="registered.active" class="text-action" :disabled="!elevated" @click="revokeHost(registered)">{{ c.revoke }}</button></div>
          </section>
          <section class="surface space-y-3"><h2 class="font-semibold">{{ c.passkeys }}</h2><div v-for="key in user.passkeys" :key="key.id" class="flex justify-between gap-3"><span>{{ key.name }}</span><button class="text-action" :disabled="!elevated || user.passkeys.length <= 1" @click="revokePasskey(key.id)">{{ c.revoke }}</button></div><button class="btn-secondary" :disabled="!elevated" @click="revokeSessions">{{ c.revokeSessions }}</button></section>
        </template>
      </template>
      <dialog ref="confirmation" class="rounded-lg bg-white dark:bg-slate-900 p-6 max-w-lg w-[calc(100%-2rem)] backdrop:bg-slate-950/50" @close="pending = null">
        <form method="dialog" class="space-y-4"><h2 class="text-lg font-semibold">{{ pending ? titleFor(pending.action) : '' }}</h2><p>{{ c.confirmImpact }}</p><p class="font-medium">{{ host?.name }} · {{ host?.observation.release ?? c.unknown }}</p><div class="flex justify-end gap-3"><button class="btn-secondary">{{ c.cancel }}</button><button type="button" class="btn-primary" :disabled="busy" @click="executePending">{{ c.confirm }}</button></div></form>
      </dialog>
    </div>
  </main>
</template>

<script setup lang="ts">
import {computed, onMounted, onUnmounted, ref, watch} from 'vue'
import {useI18n} from 'vue-i18n'
import {startAuthentication, startRegistration} from '@simplewebauthn/browser'
import {operationsApi as api, canRequest, operationsError, type Capability, type Operation, type OperationsHost} from '../operations'
import {operationsCopy} from '../operationsCopy'
import OperationsMonitoring from '../components/OperationsMonitoring.vue'
import BackupVerification from '../components/BackupVerification.vue'
import ReleaseHistory from '../components/ReleaseHistory.vue'
import {useTheme} from '../composables/useTheme'
const {isDark, toggle: toggleTheme} = useTheme()
const {locale} = useI18n()
const c = computed(() => operationsCopy(locale.value))
const user = ref<{id: string; name: string; verified_until: number; passkeys: {id: string; name: string}[]} | null>(null)
const now = ref(Date.now() / 1000), elevated = computed(() => !!user.value && user.value.verified_until > now.value)
const name = ref('dev'), password = ref(''), error = ref(''), busy = ref(false), initializing = ref(true)
const hosts = ref<OperationsHost[]>([]), operations = ref<Operation[]>([]), catalog = ref<Record<string, Capability[]>>({})
const hostId = ref(''), tab = ref('overview'), logService = ref('core'), selectedTimer = ref('vidi-backup.timer')
const changes = ref<Record<string, string>>({})
const newHostName = ref(''), newHostRole = ref('production'), newIdentity = ref<{id: string; token: string} | null>(null)
const confirmation = ref<HTMLDialogElement>(), pending = ref<{host: string; action: string; arguments: Record<string, unknown>; revision: string; key: string} | null>(null)
const host = computed(() => hosts.value.find(value => value.id === hostId.value))
const sections = computed(() => ['overview', 'services', 'releases', 'configuration', 'backups', 'history', 'monitoring', 'access'].map(id => ({id, label: id === 'monitoring' ? (locale.value === 'tr' ? 'İzleme' : 'Monitoring') : (c.value as any)[id]})))
const logServices = computed(() => host.value?.role === 'production' ? ['admin', 'core', 'dns', 'mdm', 'proxy', 'postgres'] : host.value?.observation.timers?.map(timer => timer.name) ?? [])
const visibleActions = computed(() => {
  const actions: Record<string, string[]> = {overview: ['diagnostics', 'database'], services: ['reconcile', 'reload_proxy', 'repair_timer', 'runner_maintenance', 'sync_certificates', 'renew_certificates'], releases: ['diagnostics', 'reconcile'], configuration: ['configuration', 'restore_configuration'], backups: ['backup_inventory', 'backup', 'verify_backup']}
  return (catalog.value[host.value?.role ?? ''] ?? []).filter(action => actions[tab.value]?.includes(action.action) && host.value?.capabilities.includes(action.action))
})
const configuration = computed(() => operations.value.find(operation => operation.host === hostId.value && operation.action === 'configuration' && operation.status === 'succeeded')?.result.data)
const backupInventory = computed(() => operations.value.find(operation => operation.host === hostId.value && operation.action === 'backup_inventory' && operation.status === 'succeeded')?.result.data)
watch(hostId, () => { changes.value = {}; logService.value = logServices.value[0] ?? 'core'; selectedTimer.value = host.value?.observation.timers?.[0]?.name ?? 'vidi-backup.timer' })
function available(action: string) { return !busy.value && canRequest(host.value, action, operations.value) && (!catalog.value[host.value?.role ?? '']?.find(item => item.action === action)?.disruptive || elevated.value) }
function date(value: number | null) { return value ? new Date(value * 1000).toLocaleString(locale.value) : c.value.unknown }
function bytes(value: number | undefined) { return value == null ? c.value.unknown : `${(value / 1024 ** 3).toFixed(1)} GB` }
function formatData(value: unknown) { return JSON.stringify(value, null, 2) }
function titleFor(action: string) { return c.value.actionTitles[action] ?? action }
function actionTitle(action: Capability) { return c.value.actionTitles[action.action] ?? action.title }
function stateLabel(status: string) { return c.value.states[status] ?? status }
async function run(callback: () => Promise<void>) { busy.value = true; error.value = ''; try { await callback() } catch (e) { error.value = operationsError(e, c.value.failed) } finally { busy.value = false } }
async function refresh() { const {data} = await api.get('/overview'); hosts.value = data.hosts; operations.value = data.operations; catalog.value = data.catalog; if (!hostId.value) hostId.value = hosts.value[0]?.id ?? ''; now.value = Date.now() / 1000 }
async function login() { await run(async () => { await api.post('/login', {name: name.value, password: password.value}); password.value = ''; user.value = (await api.get('/me')).data; await refresh() }) }
async function logout() { await run(async () => { await api.post('/logout'); user.value = null; hosts.value = []; operations.value = []; newIdentity.value = null }) }
async function passkey(kind: 'register' | 'authenticate') { await run(async () => { const {data} = await api.post(`/passkeys/${kind}/begin`); const credential = kind === 'register' ? await startRegistration(data.options) : await startAuthentication(data.options); await api.post('/passkeys/finish', {id: data.id, credential}); user.value = (await api.get('/me')).data; now.value = Date.now() / 1000 }) }
async function requestAction(action: string, args: Record<string, unknown>) {
  if (!host.value || !available(action)) return
  pending.value = {host: host.value.id, action, arguments: args, revision: host.value.revision, key: crypto.randomUUID()}
  if (catalog.value[host.value.role]?.find(item => item.action === action)?.disruptive) confirmation.value?.showModal()
  else await executePending()
}
async function executePending() {
  const request = pending.value
  if (!request) return
  await run(async () => { await api.post('/operations', {host: request.host, action: request.action, arguments: request.arguments, request_key: request.key, expected_revision: request.revision}); confirmation.value?.close(); pending.value = null; await refresh() })
}
async function applySettings() { if (configuration.value?.host_revision !== host.value?.revision) return; const selected = Object.fromEntries(Object.entries(changes.value).filter(([, value]) => value !== '')); await requestAction('apply_configuration', {changes: selected}) }
async function cancel(id: string) { await run(async () => { await api.post(`/operations/${id}/cancel`); await refresh() }) }
async function registerHost() { await run(async () => { newIdentity.value = (await api.post('/host-registration', {name: newHostName.value, role: newHostRole.value})).data; newHostName.value = ''; await refresh() }) }
async function copyIdentity() { await run(async () => { await navigator.clipboard.writeText(JSON.stringify(newIdentity.value)) }) }
async function revokeHost(value: OperationsHost) { if (window.confirm(`${c.value.revoke} ${value.name}?`)) await run(async () => { await api.delete(`/host-registration/${value.id}`); await refresh() }) }
async function revokePasskey(id: string) { if (window.confirm(c.value.revoke + '?')) await run(async () => { await api.delete(`/passkeys/${id}`); user.value = (await api.get('/me')).data }) }
async function revokeSessions() { if (window.confirm(c.value.revokeSessions + '?')) await run(async () => { await api.post('/sessions/revoke'); user.value = null }) }
let polling: ReturnType<typeof setInterval> | undefined
onMounted(async () => {
  try { user.value = (await api.get('/me')).data; await refresh() } catch (e: any) { if (e.response?.status !== 403) error.value = c.value.failed } finally { initializing.value = false }
  polling = setInterval(() => { now.value = Date.now() / 1000; if (user.value && !busy.value && document.visibilityState === 'visible') void refresh().catch(() => { error.value = c.value.stale }) }, 10000)
})
onUnmounted(() => { clearInterval(polling); newIdentity.value = null })
</script>

<style scoped>
.recovery-page :deep(.surface) { padding: 20px; }
.recovery-page :deep(.text-slate-500) { color: var(--muted); }
</style>
