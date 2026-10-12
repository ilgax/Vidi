<template>
  <main class="recovery-page min-h-screen bg-slate-50 text-slate-900 dark:bg-slate-950 dark:text-slate-100">
    <div class="mx-auto max-w-6xl p-4 sm:p-8 space-y-6">
      <header class="flex flex-wrap items-center justify-between gap-4">
        <div><p class="text-sm text-slate-500">Vidi</p><h1 class="text-2xl font-semibold">{{ c.title }}</h1></div>
        <div class="flex flex-wrap items-center gap-3"><button class="btn-secondary" @click="toggleTheme">{{ locale === 'tr' ? (isDark ? 'Açık tema' : 'Koyu tema') : (isDark ? 'Light theme' : 'Dark theme') }}</button><button class="btn-secondary" @click="locale = locale === 'tr' ? 'en' : 'tr'">{{ locale === 'tr' ? 'English' : 'Türkçe' }}</button><button v-if="user" class="btn-secondary" @click="logout">{{ c.logout }}</button></div>
      </header>
      <p v-if="error" role="alert" class="rounded border border-rose-300 p-3 text-rose-700 dark:text-rose-300">{{ error }}</p>
      <p v-if="notice" role="status" class="rounded border border-slate-300 p-3">{{ notice === 'missing' ? c.noRequestReceipt : `${titleFor(notice.action)}: ${stateLabel(notice.status)}` }}</p>
      <p v-if="initializing" role="status">{{ c.loading }}</p>
      <form v-else-if="!user" class="surface max-w-md space-y-4" @submit.prevent="login">
        <p class="text-sm text-slate-500">{{ c.independent }}</p>
        <label class="block">{{ c.name }}<input v-model="name" class="input mt-1 w-full" autocomplete="username" required /></label>
        <label v-if="!recoveryMode" class="block">{{ c.password }}<input v-model="password" class="input mt-1 w-full" type="password" autocomplete="current-password" required /></label>
        <label v-else class="block">{{ c.recoveryCode }}<input v-model="recoveryCode" class="input mt-1 w-full" type="password" autocomplete="off" maxlength="100" required /></label>
        <button class="btn-primary" :disabled="busy">{{ c.login }}</button>
        <button type="button" class="btn-secondary" @click="recoveryMode = !recoveryMode">{{ recoveryMode ? c.usePassword : c.useRecoveryCode }}</button>
      </form>
      <template v-else>
        <p v-if="!user.recovery_codes?.ready || user.recovery_session" class="rounded border border-amber-400 p-3">{{ user.recovery_session ? c.recoverySession : c.recoverySetup }} <button class="text-action" @click="tab = 'access'">{{ c.access }}</button></p>
        <section class="surface flex flex-wrap gap-3 items-center justify-between">
          <div><strong>{{ user.name }}</strong><p class="text-sm text-slate-500">{{ elevated ? c.verified : c.verifyHelp }}</p></div>
          <div class="flex flex-wrap gap-2"><button class="btn-secondary" :disabled="busy" @click="passkey('register')">{{ c.addPasskey }}</button><button v-if="user.passkeys.length" class="btn-primary" :disabled="busy" @click="passkey('authenticate')">{{ c.verify }}</button></div>
        </section>
        <section v-if="unresolvedRequests.length || journalUnavailable" class="surface space-y-3 border border-amber-400" aria-live="polite">
          <h2 class="font-semibold">{{ c.unconfirmedRequests }}</h2><p class="text-sm">{{ journalUnavailable ? c.persistenceFailed : c.unconfirmedHelp }}</p>
          <article v-for="request in unresolvedRequests" :key="request.key" class="space-y-2 border-t border-slate-200 dark:border-slate-700 pt-3">
            <p class="font-medium">{{ titleFor(request.action) }} · {{ hosts.find(item => item.id === request.host)?.name ?? request.host }}</p>
            <p v-if="request.review?.release" class="text-sm">{{ c.reviewedRelease }}: {{ request.review.release }}</p>
            <details><summary>{{ c.details }}</summary><pre class="text-xs whitespace-pre-wrap break-all">{{ formatData(request.arguments) }}</pre></details>
            <div class="flex flex-wrap gap-2"><button class="btn-secondary" :disabled="busy" @click="checkRequest(request)">{{ c.checkRequest }}</button><button class="btn-secondary" :disabled="busy || !retryAvailable(request)" @click="retryRequest(request)">{{ c.retryRequest }}</button><button class="btn-secondary" :disabled="busy" @click="withdrawRequest(request)">{{ c.withdrawRequest }}</button></div>
          </article>
        </section>
        <div class="flex flex-wrap gap-2" role="navigation" :aria-label="c.sections">
          <button v-for="section in sections" :key="section.id" class="btn-secondary" :aria-pressed="tab === section.id" @click="tab = section.id">{{ section.label }}</button>
          <button class="btn-secondary ml-auto" :disabled="busy" @click="run(refresh)">{{ c.refresh }}</button>
        </div>
        <OperationsMonitoring v-if="tab === 'monitoring'" :elevated="elevated" />
        <template v-else-if="tab !== 'access'">
          <OperationsInputs v-if="tab === 'configuration'" manager :now="now" />
          <section v-if="!hosts.length" class="surface"><p>{{ c.noHosts }}</p></section>
          <label v-else class="block max-w-md">{{ c.host }}<select v-model="hostId" :aria-label="c.host" class="input mt-1 w-full"><option v-for="host in hosts" :key="host.id" :value="host.id">{{ host.name }} · {{ host.online ? c.online : c.offline }}</option></select></label>
          <template v-if="host">
            <OperationsTimers v-if="['services', 'backups'].includes(tab)" :host="host" :enabled="available('repair_timer')" :now="now" @repair="requestAction('repair_timer', $event)" />
            <div v-if="!host.online" role="status" class="rounded border border-amber-400 p-3">{{ c.stale }} {{ date(host.last_seen) }}</div>
            <div v-else-if="!host.observation.observed_at || now - host.observation.observed_at < 0 || now - host.observation.observed_at > 120" role="status" class="rounded border border-amber-400 p-3">{{ c.stale }} {{ date(host.observation.observed_at ?? null) }}</div>
            <div v-if="host.observation.recovery_required" role="alert" class="rounded border border-rose-400 p-3">{{ c.recoveryRequired }}</div>
            <p class="text-sm" v-if="managerRelease">
              {{ locale === 'tr' ? 'Yönetici / beklenen sürüm' : 'Manager / expected release' }}: {{ managerRelease.release }} ·
              {{ locale === 'tr' ? 'Yürütücü' : 'Executor' }}: {{ host.observation.operations_release?.release ?? '—' }}
              <strong v-if="host.observation.operations_release?.commit !== managerRelease.commit || host.observation.operations_release?.release !== managerRelease.release" role="status">
                {{ locale === 'tr' ? 'Sürüm uyuşmazlığı — kontrol gerekli' : 'Release mismatch — attention required' }}
              </strong>
            </p>
            <div v-if="tab === 'overview'" class="grid gap-4 sm:grid-cols-3">
              <section class="surface"><h2 class="text-sm text-slate-500">{{ c.release }}</h2><p class="mt-2 text-xl">{{ host.observation.release ?? c.unknown }}</p></section>
              <section class="surface"><h2 class="text-sm text-slate-500">{{ c.diskFree }}</h2><p class="mt-2 text-xl">{{ bytes(host.observation.disk?.free) }}</p></section>
              <section class="surface"><h2 class="text-sm text-slate-500">{{ c.memoryFree }}</h2><p class="mt-2 text-xl">{{ bytes(host.observation.memory?.MemAvailable) }}</p></section>
            </div>
            <section v-if="['overview', 'services'].includes(tab)" class="surface space-y-3">
              <h2 class="font-semibold">{{ c.services }}</h2>
              <p v-if="!host.observation.services?.length" class="text-slate-500">{{ c.noObservation }}</p>
              <div v-for="service in host.observation.services" :key="service.Service" class="flex flex-wrap gap-3 justify-between border-b border-slate-200 dark:border-slate-800 py-2"><strong>{{ service.Service }}</strong><span>{{ service.State }} · {{ service.Health || c.unknown }}</span></div>
            </section>
            <ReleaseHistory v-if="tab === 'releases' && host.role === 'production'" :releases="host.observation.releases" />
            <OperationsResources v-if="tab === 'resources'" :key="host.id" :host="host" :now="now" />
            <OperationsLogs v-if="tab === 'logs' && host.capabilities.includes('search_logs')" :key="host.id" :host="host" :can-search="available('search_logs')" :operation="logsOperation" @request="requestAction" />
            <HostMaintenance v-if="tab === 'maintenance' && host.role === 'production'" :data="maintenanceState" :fresh="host.online && now - (host.observation.observed_at ?? 0) >= 0 && now - (host.observation.observed_at ?? 0) <= 120" :can-reboot="available('reboot_host')" :can-restart="available('restart_database')" :can-recover="available('resume_host_maintenance')" :operation="maintenanceOperation" @request="requestAction" />
            <MaintenanceSchedule v-if="tab === 'maintenance' && host.role === 'production'" :key="host.id" :host-id="host.id" :host-name="host.name" :elevated="elevated" :recovery-ready="user.recovery_codes.ready" />
            <SecurityUpdates v-if="tab === 'maintenance' && host.role === 'production'" :operation="securityOperation" :now="now" :online="host.online" :can-inspect="available('security_updates')" :can-refresh="available('refresh_security_updates')" :can-install="available('apply_security_updates') && (!maintenanceState?.current || maintenanceState.current.stage === 'ready') && maintenanceState?.current?.package_cleanup !== 'unavailable' && !maintenanceState?.receipt_unavailable" @request="requestAction" />
            <section class="surface space-y-4">
              <h2 class="font-semibold">{{ c.actions }}</h2>
              <div v-if="tab === 'services' && !host.capabilities.includes('search_logs')" class="flex flex-wrap gap-3 items-end"><label>{{ c.service }}<select v-model="logService" class="input block mt-1"><option v-for="service in logServices" :key="service">{{ service }}</option></select></label><button class="btn-secondary" :disabled="!available('logs')" @click="requestAction('logs', {service: logService, lines: 100})">{{ c.logs }}</button></div>
              <div class="flex flex-wrap gap-2"><button v-for="action in visibleActions" :key="action.action" :class="action.disruptive ? 'btn-secondary' : 'btn-primary'" :disabled="!available(action.action)" @click="requestAction(action.action, {})">{{ actionTitle(action) }}</button></div>
              <p class="text-xs text-slate-500">{{ c.actionHelp }}</p>
            </section>
            <PoolBudget v-if="tab === 'configuration' && host.capabilities.includes('pool_budget')" :key="host.id" :operation="poolOperation" :now="now" :online="host.online" :revision="host.revision" :can-inspect="available('pool_budget')" :can-apply="available('apply_pool_budget')" @request="requestAction" />
            <OperationsInputs v-if="tab === 'configuration'" :key="'inputs-' + host.id" :operation="inputsOperation" :now="now" :online="host.online" :can-inspect="available('operations_configuration')" @inspect="requestAction('operations_configuration', {})" />
            <section v-if="tab === 'configuration' && configuration" class="surface space-y-4">
              <h2 class="font-semibold">{{ c.settings }}</h2>
              <p class="text-sm text-slate-500">{{ c.settingsHelp }}</p>
              <details><summary class="cursor-pointer text-sm">{{ c.editableSettings }} ({{ editableSettings.length }})</summary>
                <form class="grid gap-3 sm:grid-cols-2 mt-3" @submit.prevent="applySettings">
                  <label v-for="field in editableSettings" :key="field.key" class="block text-sm">
                    {{ configurationFieldLabel(field.key, locale) }}<span class="block text-xs text-slate-500 break-all">{{ field.key }}</span>
                    <select v-if="field.type === 'boolean'" v-model="changes[field.key]" class="input mt-1 w-full"><option value="">{{ c.unchanged }} ({{ field.value ?? c.notSet }})</option><option value="true">{{ c.booleanTrue }}</option><option value="false">{{ c.booleanFalse }}</option></select>
                    <input v-else v-model="changes[field.key]" class="input mt-1 w-full" :inputmode="field.type === 'integer' ? 'numeric' : field.type === 'decimal' ? 'decimal' : 'text'" :placeholder="field.value ?? c.notSet" :aria-describedby="configurationFieldHelp(field.key, locale) ? `runtime-help-${field.key}` : undefined" />
                    <span v-if="configurationFieldHelp(field.key, locale)" :id="`runtime-help-${field.key}`" class="block mt-1 text-xs text-slate-500">{{ configurationFieldHelp(field.key, locale) }}</span>
                  </label>
                  <div class="sm:col-span-2"><button class="btn-primary" :disabled="!available('apply_configuration') || configuration.host_revision !== host.revision || !Object.values(changes).some(Boolean)">{{ c.apply }}</button></div>
                </form>
              </details>
            </section>
            <ConfigurationInventory v-if="tab === 'configuration' && configuration" :data="configuration" :stale="!host.online || configuration.host_revision !== host.revision" />
            <DatabaseInspection v-if="tab === 'database' && host.role === 'production'" :data="databaseInspection" :fresh="freshDatabaseInspection(databaseInspection, host.revision, host.online, now)" :can-cancel="available('cancel_database_query')" :can-terminate="available('terminate_database_session')" @request="requestAction" />
            <DatabasePolicies v-if="tab === 'database' && host.role === 'production' && host.capabilities.includes('database_policies')" :operation="databasePolicyOperation" :now="now" :revision="host.revision" :online="host.online" :can-inspect="available('database_policies')" :can-repair="available('repair_database_policy')" @request="requestAction" />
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
          <RecoveryCredentials :user="user" :elevated="elevated" @changed="reloadUser" @signed-out="user = null" />
          <section class="surface space-y-4">
            <h2 class="font-semibold">{{ c.registerHost }}</h2>
            <form class="flex flex-wrap items-end gap-3" @submit.prevent="registerHost"><label>{{ c.name }}<input v-model="newHostName" class="input block mt-1" required maxlength="80" /></label><label>{{ c.role }}<select v-model="newHostRole" class="input block mt-1"><option value="production">{{ c.production }}</option><option value="verifier">{{ c.verifier }}</option></select></label><button class="btn-primary" :disabled="busy || !elevated">{{ c.register }}</button></form>
            <div v-if="newIdentity" class="rounded border border-amber-400 p-3 space-y-2"><p>{{ c.identityHelp }}</p><label class="block">{{ c.host }}<input :value="newIdentity.id" readonly class="input w-full mt-1" /></label><label class="block">{{ c.credential }}<input :value="newIdentity.token" readonly type="password" class="input w-full mt-1" /></label><button class="btn-secondary" @click="copyIdentity">{{ c.copy }}</button><button class="btn-secondary" @click="newIdentity = null">{{ c.dismiss }}</button></div>
            <div v-for="registered in hosts" :key="registered.id" class="flex flex-wrap justify-between gap-2"><span>{{ registered.name }} · {{ registered.active ? c.active : c.revoked }}</span><button v-if="registered.active" class="text-action" :disabled="!elevated" @click="revokeHost(registered)">{{ c.revoke }}</button></div>
          </section>
          <section class="surface space-y-3"><h2 class="font-semibold">{{ c.passkeys }}</h2><div v-for="key in user.passkeys" :key="key.id" class="flex justify-between gap-3"><span>{{ key.name }}</span><button class="text-action" :disabled="!elevated || user.passkeys.length <= 1" @click="revokePasskey(key.id)">{{ c.revoke }}</button></div><button class="btn-secondary" :disabled="!elevated" @click="revokeSessions">{{ c.revokeSessions }}</button></section>
        </template>
      </template>
      <dialog ref="confirmation" aria-labelledby="operation-review-title" class="m-auto rounded-lg bg-white dark:bg-slate-900 p-6 max-w-lg max-h-[calc(100dvh-2rem)] overflow-y-auto w-[calc(100%-2rem)] backdrop:bg-slate-950/50" @close="pending = null">
        <form method="dialog" class="space-y-4">
          <h2 id="operation-review-title" class="text-lg font-semibold">{{ pending ? titleFor(pending.action) : '' }}</h2>
          <p>{{ confirmationImpact }}</p>
          <p v-if="pending?.review?.subject" class="font-medium">{{ pending.review.subject }}</p>
          <p class="font-medium">{{ pending?.review?.hostName ?? pending?.host }} · {{ pending?.review?.release ?? c.unknown }}</p>
          <section v-if="pending?.action === 'apply_pool_budget' && reviewedPoolBudget" class="space-y-2" :aria-label="c.poolBudgetReview">
            <h3 class="font-semibold">{{ c.poolBudgetReview }}</h3>
            <p v-for="row in reviewedPoolBudget.proposed.rows" :key="row.key" class="text-sm">{{ configurationFieldLabel(row.key, locale) }}: {{ reviewedPoolBudget.configured.rows.find(item => item.key === row.key)?.value ?? c.unknown }} → {{ row.value }} ({{ row.service }} × {{ row.replicas }})</p>
          </section>
          <section v-if="pending?.action === 'apply_security_updates'" class="space-y-2" :aria-label="c.securityPackageReview">
            <h3 class="font-semibold">{{ c.securityPackageReview }}</h3>
            <div class="max-h-64 overflow-y-auto space-y-2">
              <div v-for="item in reviewedSecurityPackages" :key="item.name" class="rounded border border-slate-200 dark:border-slate-800 p-2">
                <p class="font-mono text-sm break-all">{{ item.name }}</p>
                <p class="text-xs break-all">{{ item.installed ?? c.securityNewDependency }} → {{ item.candidate }}</p>
              </div>
            </div>
          </section>
          <pre v-else-if="pending && !['apply_pool_budget', 'restart_database', 'reboot_host', 'resume_host_maintenance'].includes(pending.action) && Object.keys(pending.arguments).length" class="text-xs whitespace-pre-wrap break-all">{{ formatData(pending.arguments) }}</pre>
          <div class="flex justify-end gap-3"><button class="btn-secondary">{{ c.cancel }}</button><button type="button" class="btn-primary" :disabled="busy" @click="executePending">{{ c.confirm }}</button></div>
        </form>
      </dialog>
    </div>
  </main>
</template>

<script setup lang="ts">
import {computed, onMounted, onUnmounted, ref, watch} from 'vue'
import {useI18n} from 'vue-i18n'
import {startAuthentication, startRegistration} from '@simplewebauthn/browser'
import {operationsApi as api, canRequest, operationsError, readOnlyOperations, type Capability, type Operation, type OperationsHost, type OperationsUser, type SecurityUpdateSnapshot} from '../operations'
import {operationsCopy} from '../operationsCopy'
import {forgetRequest, requestBody, savedRequests, saveRequest, type SavedOperationRequest} from '../operationRequests'
import OperationsMonitoring from '../components/OperationsMonitoring.vue'
import OperationsResources from '../components/OperationsResources.vue'
import OperationsLogs from '../components/OperationsLogs.vue'
import OperationsTimers from '../components/OperationsTimers.vue'
import BackupVerification from '../components/BackupVerification.vue'
import ReleaseHistory from '../components/ReleaseHistory.vue'
import RecoveryCredentials from '../components/RecoveryCredentials.vue'
import ConfigurationInventory from '../components/ConfigurationInventory.vue'
import OperationsInputs from '../components/OperationsInputs.vue'
import PoolBudget from '../components/PoolBudget.vue'
import {poolKeys, type PoolBudgetSnapshot} from '../poolBudget'
import DatabaseInspection from '../components/DatabaseInspection.vue'
import DatabasePolicies from '../components/DatabasePolicies.vue'
import HostMaintenance from '../components/HostMaintenance.vue'
import MaintenanceSchedule from '../components/MaintenanceSchedule.vue'
import SecurityUpdates from '../components/SecurityUpdates.vue'
import {freshDatabaseInspection, type DatabaseInspection as DatabaseSnapshot} from '../databaseInspection'
import {configurationFieldHelp, configurationFieldLabel} from '../configurationInventory'
import {useTheme} from '../composables/useTheme'
const {isDark, toggle: toggleTheme} = useTheme()
const {locale} = useI18n()
const c = computed(() => operationsCopy(locale.value))
const user = ref<OperationsUser | null>(null)
const now = ref(Date.now() / 1000), elevated = computed(() => !!user.value && user.value.verified_until > now.value)
const name = ref('dev'), password = ref(''), error = ref(''), busy = ref(false), initializing = ref(true)
const recoveryMode = ref(false), recoveryCode = ref('')
const notice = ref<'missing' | {action: string; status: string} | null>(null), unresolvedRequests = ref<SavedOperationRequest[]>([]), journalUnavailable = ref(false)
const hosts = ref<OperationsHost[]>([]), operations = ref<Operation[]>([]), catalog = ref<Record<string, Capability[]>>({})
const managerRelease = ref<{release: string; commit: string} | null>(null)
const hostId = ref(''), tab = ref((new URLSearchParams(window.location.search).get('section') || 'overview').replace(/^recovery$/, 'overview')), logService = ref('core')
const changes = ref<Record<string, string>>({})
const newHostName = ref(''), newHostRole = ref('production'), newIdentity = ref<{id: string; token: string} | null>(null)
const confirmation = ref<HTMLDialogElement>(), pending = ref<SavedOperationRequest | null>(null)
const reviewedSecurityPackages = ref<SecurityUpdateSnapshot['packages']>([])
const reviewedPoolBudget = ref<PoolBudgetSnapshot>()
const host = computed(() => hosts.value.find(value => value.id === hostId.value))
const sections = computed(() => ['overview', 'logs', 'services', 'maintenance', 'configuration', 'backups', 'resources', 'database', 'releases', 'history', 'monitoring', 'access'].map(id => ({id, label: id === 'logs' ? (locale.value === 'tr' ? 'Günlükler' : 'Logs') : id === 'resources' ? (locale.value === 'tr' ? 'Kaynaklar' : 'Resources') : id === 'monitoring' ? (locale.value === 'tr' ? 'İzleme' : 'Monitoring') : (c.value as any)[id]})))
const logServices = computed(() => host.value?.role === 'production' ? ['admin', 'core', 'dns', 'mdm', 'proxy', 'postgres', 'relay'] : host.value?.observation.timers?.map(timer => timer.name) ?? [])
const visibleActions = computed(() => {
  const actions: Record<string, string[]> = {overview: ['diagnostics'], resources: ['diagnostics'], services: ['reconcile', 'reload_proxy'], database: ['database'], maintenance: ['diagnostics'], releases: ['diagnostics', 'reconcile'], configuration: ['configuration', 'restore_configuration'], backups: ['backup_inventory', 'backup', 'verify_backup']}
  return (catalog.value[host.value?.role ?? ''] ?? []).filter(action => actions[tab.value]?.includes(action.action) && host.value?.capabilities.includes(action.action))
})
const configuration = computed(() => operations.value.find(operation => operation.host === hostId.value && operation.action === 'configuration' && operation.status === 'succeeded')?.result.data)
const editableSettings = computed(() => configuration.value?.settings.filter((field: {key: string}) => !host.value?.capabilities.includes('pool_budget') || !(poolKeys as readonly string[]).includes(field.key)) ?? [])
const poolOperation = computed(() => operations.value.find(operation => operation.host === hostId.value && ['pool_budget', 'apply_pool_budget'].includes(operation.action)))
const inputsOperation = computed(() => operations.value.find(operation => operation.host === hostId.value && operation.action === 'operations_configuration'))
const databaseInspection = computed<DatabaseSnapshot | undefined>(() => {
  const latest = operations.value.find(operation => operation.host === hostId.value && operation.action === 'database')
  return latest?.status === 'succeeded' ? latest.result.data : undefined
})
const maintenanceOperation = computed(() => operations.value.find(operation => operation.host === hostId.value && ['restart_database', 'reboot_host', 'apply_security_updates', 'resume_host_maintenance'].includes(operation.action)))
const securityOperation = computed(() => operations.value.find(operation => operation.host === hostId.value && ['security_updates', 'refresh_security_updates'].includes(operation.action)))
const logsOperation = computed(() => operations.value.find(operation => operation.host === hostId.value && operation.action === 'search_logs'))
const databasePolicyOperation = computed(() => operations.value.find(operation => operation.host === hostId.value && ['database_policies', 'repair_database_policy'].includes(operation.action)))
const maintenanceState = computed(() => {
  const observed = host.value?.observation.host_maintenance
  const progress = maintenanceOperation.value?.result.data?.host_maintenance
  return progress?.current?.updated > (observed?.current?.updated ?? 0) ? progress : observed
})
const confirmationImpact = computed(() => pending.value?.action === 'apply_pool_budget' ? c.value.poolBudgetImpact : pending.value?.action === 'repair_database_policy' ? c.value.databasePolicyImpact : pending.value?.action === 'repair_timer' ? c.value.timerRepairImpact : pending.value?.action === 'cancel_database_query' ? c.value.cancelDatabaseImpact : pending.value?.action === 'terminate_database_session' ? c.value.terminateDatabaseImpact : pending.value?.action === 'restart_database' ? c.value.databaseRestartImpact : pending.value?.action === 'reboot_host' ? c.value.rebootImpact : pending.value?.action === 'apply_security_updates' ? c.value.securityUpdatesImpact : pending.value?.action === 'resume_host_maintenance' ? maintenanceState.value?.current?.id === pending.value.arguments.maintenance_id && maintenanceState.value.current.stage === 'ready' ? c.value.maintenanceReadyImpact : c.value.maintenanceRecoveryImpact : c.value.confirmImpact)
const backupInventory = computed(() => operations.value.find(operation => operation.host === hostId.value && operation.action === 'backup_inventory' && operation.status === 'succeeded')?.result.data)
watch(hostId, () => { changes.value = {}; logService.value = logServices.value[0] ?? 'core' })
watch(() => user.value?.id, loadRequests)
function loadRequests() {
  try { unresolvedRequests.value = user.value ? savedRequests(localStorage, user.value.id) : []; journalUnavailable.value = false }
  catch { journalUnavailable.value = true }
}
function available(action: string) { return !busy.value && !journalUnavailable.value && !unresolvedRequests.value.length && (readOnlyOperations.includes(action) || (!!user.value?.recovery_codes?.ready && !user.value?.recovery_session)) && canRequest(host.value, action, operations.value) && (!catalog.value[host.value?.role ?? '']?.find(item => item.action === action)?.disruptive || elevated.value) }
function date(value: number | null) { return value ? new Date(value * 1000).toLocaleString(locale.value) : c.value.unknown }
function bytes(value: number | undefined) { return value == null ? c.value.unknown : `${(value / 1024 ** 3).toFixed(1)} GB` }
function formatData(value: unknown) { return JSON.stringify(value, null, 2) }
function titleFor(action: string) {
  if (action === 'operations_configuration') return locale.value === 'tr' ? 'İşletim girdilerini incele' : 'Inspect Operations inputs'
  return action === 'search_logs' ? (locale.value === 'tr' ? 'Günlükleri ara' : 'Search logs') : c.value.actionTitles[action] ?? action
}
function actionTitle(action: Capability) { return c.value.actionTitles[action.action] ?? action.title }
function stateLabel(status: string) { return c.value.states[status] ?? status }
async function run(callback: () => Promise<void>) { busy.value = true; error.value = ''; try { await callback() } catch (e) { error.value = operationsError(e, c.value.failed) } finally { busy.value = false } }
async function refresh() { const {data} = await api.get('/overview'); managerRelease.value = data.manager_operations_release; hosts.value = data.hosts; operations.value = data.operations; catalog.value = data.catalog; if (!hostId.value) hostId.value = hosts.value[0]?.id ?? ''; now.value = Date.now() / 1000 }
async function login() { const passwordSignIn = !recoveryMode.value; await run(async () => { if (recoveryMode.value) await api.post('/recovery/sign-in', {name: name.value, code: recoveryCode.value}); else await api.post('/login', {name: name.value, password: password.value}); password.value = ''; recoveryCode.value = ''; user.value = (await api.get('/me')).data; if (user.value?.recovery_session) tab.value = 'access'; await refresh() }); if (passwordSignIn && user.value?.passkeys.length && !user.value.recovery_session && !elevated.value) await passkey('authenticate') }
async function reloadUser() { await run(async () => { user.value = (await api.get('/me')).data; now.value = Date.now() / 1000 }) }
async function logout() { await run(async () => { await api.post('/logout'); user.value = null; hosts.value = []; operations.value = []; newIdentity.value = null }) }
async function passkey(kind: 'register' | 'authenticate') { await run(async () => { const {data} = await api.post(`/passkeys/${kind}/begin`); const credential = kind === 'register' ? await startRegistration(data.options) : await startAuthentication(data.options); await api.post('/passkeys/finish', {id: data.id, credential}); user.value = (await api.get('/me')).data; now.value = Date.now() / 1000 }) }
async function requestAction(action: string, args: Record<string, unknown>, subject?: string) {
  if (!host.value || !available(action)) return
  loadRequests()
  if (journalUnavailable.value || unresolvedRequests.value.length) return
  const releases = host.value.observation.releases
  const release = action === 'reconcile' && ['interrupted', 'recovery_required'].includes(releases?.state ?? '') ? releases?.latest?.release : host.value.observation.release
  if (action === 'apply_security_updates') {
    const snapshot = securityOperation.value?.result.data as SecurityUpdateSnapshot | undefined
    if (!snapshot?.available || snapshot.fingerprint !== args.package_fingerprint) return
    reviewedSecurityPackages.value = snapshot.packages.map(item => ({...item}))
  }
  if (action === 'apply_pool_budget') {
    const snapshot = poolOperation.value?.result.data as PoolBudgetSnapshot | undefined
    if (snapshot?.format !== 1 || snapshot.inspection_id !== args.inspection_id) return
    reviewedPoolBudget.value = JSON.parse(JSON.stringify(snapshot)) as PoolBudgetSnapshot
  }
  pending.value = {host: host.value.id, action, arguments: structuredClone(args), revision: host.value.revision, key: crypto.randomUUID(), review: {hostName: host.value.name, release: release ?? null, ...(subject ? {subject} : {})}}
  if (catalog.value[host.value.role]?.find(item => item.action === action)?.disruptive) confirmation.value?.showModal()
  else await executePending()
}
async function executePending() {
  const request = pending.value
  const operator = user.value?.id
  if (!request || !operator || busy.value) return
  await run(async () => {
    // Persist the exact reviewed body before sending. A lost response or closed
    // tab must retain the same key and revision for a later retry.
    try { saveRequest(localStorage, operator, request); loadRequests() }
    catch { journalUnavailable.value = true; throw {response: {data: {detail: c.value.persistenceFailed}}} }
    await api.post('/operations', requestBody(request))
    forgetRequest(localStorage, operator, request); loadRequests()
    confirmation.value?.close(); pending.value = null; await refresh()
  })
}
function retryAvailable(request: SavedOperationRequest) {
  const target = hosts.value.find(item => item.id === request.host)
  const action = catalog.value[target?.role ?? '']?.find(item => item.action === request.action)
  return !!action && (!action.disruptive || elevated.value)
}
async function retryRequest(request: SavedOperationRequest) {
  if (!retryAvailable(request)) return
  pending.value = request
  await executePending()
}
async function checkRequest(request: SavedOperationRequest) {
  const operator = user.value?.id
  if (!operator) return
  await run(async () => {
    const {data} = await api.get(`/requests/${encodeURIComponent(request.key)}`)
    if (!data.operation) { notice.value = 'missing'; return }
    forgetRequest(localStorage, operator, request); loadRequests()
    notice.value = {action: request.action, status: data.operation.status}
    await refresh()
  })
}
async function withdrawRequest(request: SavedOperationRequest) {
  const operator = user.value?.id
  if (!operator) return
  await run(async () => {
    const {data} = await api.post('/requests/withdraw', requestBody(request))
    forgetRequest(localStorage, operator, request); loadRequests()
    notice.value = {action: request.action, status: data.status}
    await refresh()
  })
}
async function applySettings() { if (configuration.value?.host_revision !== host.value?.revision) return; const selected = Object.fromEntries(Object.entries(changes.value).filter(([key, value]) => value !== '' && editableSettings.value.some((field: {key: string}) => field.key === key))); await requestAction('apply_configuration', {changes: selected}) }
async function cancel(id: string) { await run(async () => { await api.post(`/operations/${id}/cancel`); await refresh() }) }
async function registerHost() { await run(async () => { newIdentity.value = (await api.post('/host-registration', {name: newHostName.value, role: newHostRole.value})).data; newHostName.value = ''; await refresh() }) }
async function copyIdentity() { await run(async () => { await navigator.clipboard.writeText(JSON.stringify(newIdentity.value)) }) }
async function revokeHost(value: OperationsHost) { if (window.confirm(`${c.value.revoke} ${value.name}?`)) await run(async () => { await api.delete(`/host-registration/${value.id}`); await refresh() }) }
async function revokePasskey(id: string) { if (window.confirm(c.value.revoke + '?')) await run(async () => { await api.delete(`/passkeys/${id}`); user.value = (await api.get('/me')).data }) }
async function revokeSessions() { if (window.confirm(c.value.revokeSessions + '?')) await run(async () => { await api.post('/sessions/revoke'); user.value = null }) }
let polling: ReturnType<typeof setInterval> | undefined
onMounted(async () => {
  window.addEventListener('storage', loadRequests)
  try { user.value = (await api.get('/me')).data; await refresh() } catch (e: any) { if (e.response?.status !== 403) error.value = c.value.failed } finally { initializing.value = false }
  polling = setInterval(() => { now.value = Date.now() / 1000; if (user.value && !busy.value && document.visibilityState === 'visible') void refresh().catch(() => { error.value = c.value.stale }) }, 10000)
})
onUnmounted(() => { clearInterval(polling); window.removeEventListener('storage', loadRequests); newIdentity.value = null })
</script>

<style scoped>
.recovery-page :deep(.surface) { padding: 20px; }
.recovery-page :deep(.text-slate-500) { color: var(--muted); }
</style>
