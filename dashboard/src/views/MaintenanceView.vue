<template>
  <div class="space-y-6">
    <div>
      <p class="text-xs font-semibold uppercase tracking-[0.16em] text-slate-400 dark:text-slate-500">Developer tools</p>
      <div class="mt-1 flex flex-wrap items-start justify-between gap-4">
        <div>
          <h2 class="text-xl font-semibold text-slate-900 dark:text-white">Maintenance</h2>
          <p class="mt-1 max-w-2xl text-sm text-slate-500 dark:text-slate-400">
            Pause alert generation and run isolated diagnostics without writing normal student DNS telemetry.
          </p>
        </div>
        <div class="flex items-center gap-3 rounded-xl border border-slate-200 bg-white px-4 py-3 dark:border-slate-800 dark:bg-slate-900">
          <div class="text-right">
            <div class="text-xs font-semibold text-slate-700 dark:text-slate-200">Maintenance Mode</div>
            <div class="text-[11px]" :class="maintenanceOn ? 'text-amber-600 dark:text-amber-300' : 'text-slate-400'">
              {{ maintenanceOn ? 'Monitoring alerts paused' : 'Monitoring alerts active' }}
            </div>
          </div>
          <button
            type="button"
            role="switch"
            :aria-checked="maintenanceOn"
            :disabled="maintenanceLoading"
            class="relative inline-flex h-7 w-12 shrink-0 rounded-full border p-0.5 transition-colors disabled:cursor-not-allowed disabled:opacity-50"
            :class="maintenanceOn ? 'border-amber-500 bg-amber-500' : 'border-slate-300 bg-slate-200 dark:border-slate-600 dark:bg-slate-700'"
            @click="toggleMaintenance"
          >
            <span class="block h-5 w-5 rounded-full bg-white transition-transform" :class="maintenanceOn ? 'translate-x-5' : 'translate-x-0'"></span>
          </button>
        </div>
      </div>
    </div>

    <section class="overflow-hidden rounded-2xl border border-slate-200 bg-white shadow-sm dark:border-slate-800 dark:bg-slate-900">
      <div class="flex flex-wrap items-start justify-between gap-4 border-b border-slate-200 px-5 py-5 dark:border-slate-800">
        <div>
          <div class="flex items-center gap-2">
            <h3 class="text-base font-semibold text-slate-900 dark:text-white">Apple DNS Diagnostic</h3>
            <span
              class="rounded-full px-2 py-0.5 text-[10px] font-bold uppercase tracking-wide"
              :class="diagnostic.active ? 'bg-emerald-100 text-emerald-700 dark:bg-emerald-950/50 dark:text-emerald-300' : 'bg-slate-100 text-slate-500 dark:bg-slate-800 dark:text-slate-400'"
            >{{ diagnostic.active ? 'Active' : 'Inactive' }}</span>
          </div>
          <p class="mt-1 max-w-2xl text-xs leading-5 text-slate-500 dark:text-slate-400">
            A 15-minute, maintenance-only DoH session for testing whether Apple activates a DNS Settings payload and whether <code class="font-mono">PayloadCertificateUUID</code> presents a client identity.
          </p>
        </div>
        <button v-if="diagnostic.active" type="button" class="btn-secondary" :disabled="diagnosticLoading" @click="stopDiagnostic">
          End session
        </button>
        <button v-else type="button" class="btn-primary" :disabled="!maintenanceOn || diagnosticLoading" @click="startDiagnostic">
          Start 15-minute session
        </button>
      </div>

      <div v-if="!maintenanceOn" class="border-b border-amber-200 bg-amber-50 px-5 py-3 text-xs text-amber-800 dark:border-amber-900/60 dark:bg-amber-950/30 dark:text-amber-300">
        Enable Maintenance Mode before starting Apple DNS diagnostics.
      </div>

      <div class="grid gap-4 p-5 lg:grid-cols-[1.15fr_0.85fr]">
        <div class="space-y-4">
          <div class="grid gap-3 sm:grid-cols-2">
            <button
              type="button"
              class="rounded-xl border border-slate-200 p-4 text-left transition hover:border-blue-300 hover:bg-blue-50/50 disabled:cursor-not-allowed disabled:opacity-45 dark:border-slate-700 dark:hover:border-blue-700 dark:hover:bg-blue-950/20"
              :disabled="!canDownloadProfiles || downloadLoading !== null"
              @click="downloadProfile('a')"
            >
              <div class="text-xs font-bold uppercase tracking-wide text-blue-600 dark:text-blue-400">Test A</div>
              <div class="mt-1 text-sm font-semibold text-slate-900 dark:text-white">DNS only</div>
              <p class="mt-1 text-xs leading-5 text-slate-500 dark:text-slate-400">No client identity. Proves whether the Apple DNS profile activates and reaches Vidi at all.</p>
              <div class="mt-3 text-xs font-semibold text-blue-600 dark:text-blue-400">{{ downloadLoading === 'a' ? 'Preparing…' : 'Download profile' }}</div>
            </button>

            <button
              type="button"
              class="rounded-xl border border-slate-200 p-4 text-left transition hover:border-violet-300 hover:bg-violet-50/50 disabled:cursor-not-allowed disabled:opacity-45 dark:border-slate-700 dark:hover:border-violet-700 dark:hover:bg-violet-950/20"
              :disabled="!canDownloadProfiles || downloadLoading !== null"
              @click="downloadProfile('b')"
            >
              <div class="text-xs font-bold uppercase tracking-wide text-violet-600 dark:text-violet-400">Test B</div>
              <div class="mt-1 text-sm font-semibold text-slate-900 dark:text-white">DNS + Vidi identity</div>
              <p class="mt-1 text-xs leading-5 text-slate-500 dark:text-slate-400">Embeds a fresh Vidi-CA-signed PKCS#12 identity and references it with <code class="font-mono">PayloadCertificateUUID</code>.</p>
              <div class="mt-3 text-xs font-semibold text-violet-600 dark:text-violet-400">{{ downloadLoading === 'b' ? 'Preparing…' : 'Download profile' }}</div>
            </button>
          </div>

          <div v-if="diagnostic.active && !sessionToken" class="rounded-xl border border-amber-200 bg-amber-50 px-4 py-3 text-xs leading-5 text-amber-800 dark:border-amber-900/60 dark:bg-amber-950/30 dark:text-amber-300">
            This session was created in another browser tab or before this page was reloaded. Status is still available, but the bearer token is intentionally not recoverable. End and restart the session to download fresh profiles.
          </div>

          <div class="rounded-xl bg-slate-50 p-4 dark:bg-slate-950/50">
            <div class="mb-3 flex items-center justify-between gap-3">
              <h4 class="text-xs font-bold uppercase tracking-wide text-slate-500 dark:text-slate-400">How to test</h4>
              <button type="button" class="text-xs font-semibold text-blue-600 disabled:opacity-50 dark:text-blue-400" :disabled="!diagnostic.active || diagnosticLoading" @click="refreshDiagnostic">Refresh status</button>
            </div>
            <ol class="space-y-2 text-xs leading-5 text-slate-600 dark:text-slate-300">
              <li><span class="mr-2 font-semibold text-slate-900 dark:text-white">1.</span>Install Test A manually on the Mac, iPhone, or iPad and browse normally.</li>
              <li><span class="mr-2 font-semibold text-slate-900 dark:text-white">2.</span>If Vidi receives requests, remove Test A and install Test B.</li>
              <li><span class="mr-2 font-semibold text-slate-900 dark:text-white">3.</span>Refresh status and compare certificate presence and verification.</li>
              <li><span class="mr-2 font-semibold text-slate-900 dark:text-white">4.</span>Remove the profile and end the diagnostic session when finished.</li>
            </ol>
          </div>
        </div>

        <div class="rounded-xl border border-slate-200 dark:border-slate-800">
          <div class="border-b border-slate-200 px-4 py-3 dark:border-slate-800">
            <h4 class="text-sm font-semibold text-slate-900 dark:text-white">Session observation</h4>
          </div>
          <dl class="divide-y divide-slate-100 text-xs dark:divide-slate-800">
            <div class="flex items-center justify-between gap-4 px-4 py-3">
              <dt class="text-slate-500 dark:text-slate-400">Expires</dt>
              <dd class="text-right font-medium tabular-nums text-slate-800 dark:text-slate-200">{{ diagnostic.expires_at ? formatDate(diagnostic.expires_at) : '—' }}</dd>
            </div>
            <div class="flex items-center justify-between gap-4 px-4 py-3">
              <dt class="text-slate-500 dark:text-slate-400">Last request</dt>
              <dd class="text-right font-medium tabular-nums text-slate-800 dark:text-slate-200">{{ diagnostic.last_request_at ? formatDate(diagnostic.last_request_at) : 'None yet' }}</dd>
            </div>
            <div class="flex items-center justify-between gap-4 px-4 py-3">
              <dt class="text-slate-500 dark:text-slate-400">Client certificate</dt>
              <dd class="font-semibold" :class="diagnostic.client_certificate_present ? 'text-emerald-600 dark:text-emerald-400' : 'text-slate-500 dark:text-slate-400'">
                {{ diagnostic.last_request_at ? (diagnostic.client_certificate_present ? 'Presented' : 'Not presented') : 'Waiting' }}
              </dd>
            </div>
            <div class="flex items-center justify-between gap-4 px-4 py-3">
              <dt class="text-slate-500 dark:text-slate-400">TLS verification</dt>
              <dd class="max-w-[14rem] break-all text-right font-mono text-[11px] text-slate-700 dark:text-slate-300">{{ diagnostic.client_certificate_verify || '—' }}</dd>
            </div>
            <div class="px-4 py-3">
              <dt class="mb-1 text-slate-500 dark:text-slate-400">Certificate fingerprint</dt>
              <dd class="break-all font-mono text-[11px] leading-5 text-slate-700 dark:text-slate-300">{{ diagnostic.client_certificate_fingerprint || '—' }}</dd>
            </div>
          </dl>
        </div>
      </div>
    </section>
  </div>
</template>

<script setup lang="ts">
import {computed, onMounted, onUnmounted, ref} from 'vue'
import api from '../api'
import {useToast} from '../composables/useToast'
import {useConfirm} from '../composables/useConfirm'

interface DiagnosticStatus {
  active: boolean
  started_at?: string
  expires_at?: string
  last_request_at?: string
  client_certificate_present: boolean
  client_certificate_verify?: string
  client_certificate_fingerprint?: string
  token?: string
}

const toast = useToast()
const confirm = useConfirm()
const maintenanceOn = ref(false)
const maintenanceLoading = ref(false)
const diagnosticLoading = ref(false)
const downloadLoading = ref<'a' | 'b' | null>(null)
const sessionToken = ref<string | null>(null)
const diagnostic = ref<DiagnosticStatus>({active: false, client_certificate_present: false})
let refreshTimer: ReturnType<typeof setInterval> | null = null

const canDownloadProfiles = computed(() => maintenanceOn.value && diagnostic.value.active && !!sessionToken.value)

function unwrap<T>(response: any): T {
  return (response?.data?.data ?? response?.data) as T
}

async function loadMaintenance() {
  const response = await api.get('/teacher/maintenance')
  maintenanceOn.value = Boolean(unwrap<{enabled: boolean}>(response).enabled)
}

async function toggleMaintenance() {
  const next = !maintenanceOn.value
  if (!next && diagnostic.value.active) {
    const ok = await confirm.show('Disable Maintenance Mode? This also ends the active Apple DNS diagnostic session.')
    if (!ok) return
  }
  maintenanceLoading.value = true
  try {
    const response = await api.post('/teacher/maintenance', {enabled: next})
    maintenanceOn.value = Boolean(unwrap<{enabled: boolean}>(response).enabled)
    if (!maintenanceOn.value) {
      diagnostic.value = {active: false, client_certificate_present: false}
      sessionToken.value = null
    }
  } catch {
    toast.add('Failed to change Maintenance Mode.')
  } finally {
    maintenanceLoading.value = false
  }
}

async function refreshDiagnostic(silent = false) {
  if (!maintenanceOn.value) {
    diagnostic.value = {active: false, client_certificate_present: false}
    return
  }
  diagnosticLoading.value = true
  try {
    const response = await api.post('/teacher/maintenance', {action: 'ios_dns_status'})
    diagnostic.value = unwrap<DiagnosticStatus>(response)
    if (!diagnostic.value.active) sessionToken.value = null
  } catch {
    if (!silent) toast.add('Failed to load Apple DNS diagnostic status.')
  } finally {
    diagnosticLoading.value = false
  }
}

async function startDiagnostic() {
  diagnosticLoading.value = true
  try {
    const response = await api.post('/teacher/maintenance', {action: 'ios_dns_start'})
    const status = unwrap<DiagnosticStatus>(response)
    diagnostic.value = status
    sessionToken.value = status.token ?? null
    toast.add('Apple DNS diagnostic session started for 15 minutes.')
  } catch {
    toast.add('Failed to start Apple DNS diagnostics.')
  } finally {
    diagnosticLoading.value = false
  }
}

async function stopDiagnostic() {
  if (!(await confirm.show('End the Apple DNS diagnostic session? Installed diagnostic profiles will stop resolving through Vidi.'))) return
  diagnosticLoading.value = true
  try {
    const response = await api.post('/teacher/maintenance', {action: 'ios_dns_stop'})
    diagnostic.value = unwrap<DiagnosticStatus>(response)
    sessionToken.value = null
  } catch {
    toast.add('Failed to end Apple DNS diagnostics.')
  } finally {
    diagnosticLoading.value = false
  }
}

async function downloadProfile(kind: 'a' | 'b') {
  if (!sessionToken.value) return
  downloadLoading.value = kind
  try {
    const response = await api.post(
      '/teacher/maintenance',
      {action: kind === 'a' ? 'ios_dns_profile_a' : 'ios_dns_profile_b', token: sessionToken.value},
      {responseType: 'blob'},
    )
    const blob = response.data instanceof Blob ? response.data : new Blob([response.data], {type: 'application/x-apple-aspen-config'})
    const url = URL.createObjectURL(blob)
    const anchor = document.createElement('a')
    anchor.href = url
    anchor.download = kind === 'a' ? 'vidi-dns-diagnostic-a.mobileconfig' : 'vidi-dns-diagnostic-b.mobileconfig'
    document.body.appendChild(anchor)
    anchor.click()
    anchor.remove()
    URL.revokeObjectURL(url)
  } catch {
    toast.add(`Failed to download Test ${kind.toUpperCase()} profile.`)
  } finally {
    downloadLoading.value = null
  }
}

function formatDate(value: string): string {
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? '—' : date.toLocaleString()
}

onMounted(async () => {
  try {
    await loadMaintenance()
    await refreshDiagnostic(true)
  } catch {
    toast.add('Failed to load maintenance status.')
  }
  refreshTimer = setInterval(() => void refreshDiagnostic(true), 5000)
})

onUnmounted(() => {
  if (refreshTimer) clearInterval(refreshTimer)
})
</script>
