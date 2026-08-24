<template>
  <div class="space-y-6">
    <div>
      <p class="text-xs font-semibold uppercase tracking-[0.16em] text-slate-400 dark:text-slate-500">{{ mt('developer_tools') }}</p>
      <div class="mt-1 flex flex-wrap items-start justify-between gap-4">
        <div>
          <h2 class="text-xl font-semibold text-slate-900 dark:text-white">{{ mt('title') }}</h2>
          <p class="mt-1 max-w-2xl text-sm text-slate-500 dark:text-slate-400">{{ mt('description') }}</p>
        </div>
        <div class="flex items-center gap-3 rounded-xl border border-slate-200 bg-white px-4 py-3 dark:border-slate-800 dark:bg-slate-900">
          <div class="text-right">
            <div class="text-xs font-semibold text-slate-700 dark:text-slate-200">{{ mt('mode.title') }}</div>
            <div class="text-[11px]" :class="maintenanceOn ? 'text-amber-600 dark:text-amber-300' : 'text-slate-400'">
              {{ maintenanceOn ? mt('mode.paused') : mt('mode.active') }}
            </div>
          </div>
          <button
            type="button"
            role="switch"
            :aria-checked="maintenanceOn"
            :aria-label="$t('home.maintenance.title')"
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
            <h3 class="text-base font-semibold text-slate-900 dark:text-white">{{ mt('diagnostic.title') }}</h3>
            <span
              class="rounded-full px-2 py-0.5 text-[10px] font-bold uppercase tracking-wide"
              :class="diagnostic.active ? 'bg-emerald-100 text-emerald-700 dark:bg-emerald-950/50 dark:text-emerald-300' : 'bg-slate-100 text-slate-500 dark:bg-slate-800 dark:text-slate-400'"
            >{{ diagnostic.active ? mt('diagnostic.active') : mt('diagnostic.inactive') }}</span>
          </div>
          <p class="mt-1 max-w-2xl text-xs leading-5 text-slate-500 dark:text-slate-400">
            {{ mt('diagnostic.description_prefix') }} <code class="font-mono">{{ mt('payload_key') }}</code> {{ mt('diagnostic.description_suffix') }}
          </p>
        </div>
        <button v-if="diagnostic.active" type="button" class="btn-secondary" :disabled="diagnosticLoading" @click="stopDiagnostic">
          {{ mt('diagnostic.end') }}
        </button>
        <button v-else type="button" class="btn-primary" :disabled="!maintenanceOn || diagnosticLoading" @click="startDiagnostic">
          {{ mt('diagnostic.start') }}
        </button>
      </div>

      <div v-if="!maintenanceOn" class="border-b border-amber-200 bg-amber-50 px-5 py-3 text-xs text-amber-800 dark:border-amber-900/60 dark:bg-amber-950/30 dark:text-amber-300">
        {{ mt('diagnostic.enable_first') }}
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
              <div class="text-xs font-bold uppercase tracking-wide text-blue-600 dark:text-blue-400">{{ mt('test_a.label') }}</div>
              <div class="mt-1 text-sm font-semibold text-slate-900 dark:text-white">{{ mt('test_a.title') }}</div>
              <p class="mt-1 text-xs leading-5 text-slate-500 dark:text-slate-400">{{ mt('test_a.description') }}</p>
              <div class="mt-3 text-xs font-semibold text-blue-600 dark:text-blue-400">{{ downloadLoading === 'a' ? mt('preparing') : mt('download_profile') }}</div>
            </button>

            <button
              type="button"
              class="rounded-xl border border-slate-200 p-4 text-left transition hover:border-violet-300 hover:bg-violet-50/50 disabled:cursor-not-allowed disabled:opacity-45 dark:border-slate-700 dark:hover:border-violet-700 dark:hover:bg-violet-950/20"
              :disabled="!canDownloadProfiles || downloadLoading !== null"
              @click="downloadProfile('b')"
            >
              <div class="text-xs font-bold uppercase tracking-wide text-violet-600 dark:text-violet-400">{{ mt('test_b.label') }}</div>
              <div class="mt-1 text-sm font-semibold text-slate-900 dark:text-white">{{ mt('test_b.title') }}</div>
              <p class="mt-1 text-xs leading-5 text-slate-500 dark:text-slate-400">
                {{ mt('test_b.description_prefix') }} <code class="font-mono">{{ mt('payload_key') }}</code>.
              </p>
              <div class="mt-3 text-xs font-semibold text-violet-600 dark:text-violet-400">{{ downloadLoading === 'b' ? mt('preparing') : mt('download_profile') }}</div>
            </button>
          </div>

          <div v-if="diagnostic.active && !sessionToken" class="rounded-xl border border-amber-200 bg-amber-50 px-4 py-3 text-xs leading-5 text-amber-800 dark:border-amber-900/60 dark:bg-amber-950/30 dark:text-amber-300">
            {{ mt('token_unavailable') }}
          </div>

          <div class="rounded-xl bg-slate-50 p-4 dark:bg-slate-950/50">
            <div class="mb-3 flex items-center justify-between gap-3">
              <h4 class="text-xs font-bold uppercase tracking-wide text-slate-500 dark:text-slate-400">{{ mt('how_to_test') }}</h4>
              <button type="button" class="text-xs font-semibold text-blue-600 disabled:opacity-50 dark:text-blue-400" :disabled="!diagnostic.active || diagnosticLoading" @click="refreshDiagnostic(false)">{{ mt('refresh_status') }}</button>
            </div>
            <ol class="space-y-2 text-xs leading-5 text-slate-600 dark:text-slate-300">
              <li><span class="mr-2 font-semibold text-slate-900 dark:text-white">1.</span>{{ mt('steps.one') }}</li>
              <li><span class="mr-2 font-semibold text-slate-900 dark:text-white">2.</span>{{ mt('steps.two') }}</li>
              <li><span class="mr-2 font-semibold text-slate-900 dark:text-white">3.</span>{{ mt('steps.three') }}</li>
              <li><span class="mr-2 font-semibold text-slate-900 dark:text-white">4.</span>{{ mt('steps.four') }}</li>
            </ol>
          </div>
        </div>

        <div class="rounded-xl border border-slate-200 dark:border-slate-800">
          <div class="border-b border-slate-200 px-4 py-3 dark:border-slate-800">
            <h4 class="text-sm font-semibold text-slate-900 dark:text-white">{{ mt('observation.title') }}</h4>
          </div>
          <dl class="divide-y divide-slate-100 text-xs dark:divide-slate-800">
            <div class="flex items-center justify-between gap-4 px-4 py-3">
              <dt class="text-slate-500 dark:text-slate-400">{{ mt('observation.expires') }}</dt>
              <dd class="text-right font-medium tabular-nums text-slate-800 dark:text-slate-200">{{ diagnostic.expires_at ? formatDate(diagnostic.expires_at) : '—' }}</dd>
            </div>
            <div class="flex items-center justify-between gap-4 px-4 py-3">
              <dt class="text-slate-500 dark:text-slate-400">{{ mt('observation.last_request') }}</dt>
              <dd class="text-right font-medium tabular-nums text-slate-800 dark:text-slate-200">{{ diagnostic.last_request_at ? formatDate(diagnostic.last_request_at) : mt('observation.none_yet') }}</dd>
            </div>
            <div class="flex items-center justify-between gap-4 px-4 py-3">
              <dt class="text-slate-500 dark:text-slate-400">{{ mt('observation.client_certificate') }}</dt>
              <dd class="font-semibold" :class="diagnostic.client_certificate_present ? 'text-emerald-600 dark:text-emerald-400' : 'text-slate-500 dark:text-slate-400'">
                {{ diagnostic.last_request_at ? (diagnostic.client_certificate_present ? mt('observation.presented') : mt('observation.not_presented')) : mt('observation.waiting') }}
              </dd>
            </div>
            <div class="flex items-center justify-between gap-4 px-4 py-3">
              <dt class="text-slate-500 dark:text-slate-400">{{ mt('observation.tls_verification') }}</dt>
              <dd class="max-w-[14rem] break-all text-right font-mono text-[11px] text-slate-700 dark:text-slate-300">{{ diagnostic.client_certificate_verify || '—' }}</dd>
            </div>
            <div class="px-4 py-3">
              <dt class="mb-1 text-slate-500 dark:text-slate-400">{{ mt('observation.fingerprint') }}</dt>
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
import {useI18n} from 'vue-i18n'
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

const {t: mt} = useI18n({
  useScope: 'local',
  inheritLocale: true,
  fallbackLocale: 'en',
  messages: {
    en: {
      developer_tools: 'Developer tools',
      title: 'Maintenance',
      description: 'Pause alert generation and run isolated diagnostics without writing normal student DNS telemetry.',
      payload_key: 'PayloadCertificateUUID',
      mode: {
        title: 'Maintenance Mode',
        paused: 'Monitoring alerts paused',
        active: 'Monitoring alerts active',
      },
      diagnostic: {
        title: 'Apple DNS Diagnostic',
        active: 'Active',
        inactive: 'Inactive',
        description_prefix: 'A 15-minute, maintenance-only DoH session for testing whether Apple activates a DNS Settings payload and whether',
        description_suffix: 'presents a client identity.',
        end: 'End session',
        start: 'Start 15-minute session',
        enable_first: 'Enable Maintenance Mode before starting Apple DNS diagnostics.',
      },
      test_a: {
        label: 'Test A',
        title: 'DNS only',
        description: 'No client identity. Proves whether the Apple DNS profile activates and reaches Vidi at all.',
      },
      test_b: {
        label: 'Test B',
        title: 'DNS + Vidi identity',
        description_prefix: 'Embeds a fresh Vidi-CA-signed PKCS#12 identity and references it with',
      },
      preparing: 'Preparing…',
      download_profile: 'Download profile',
      token_unavailable: 'This session was created in another browser tab or before this page was reloaded. Status is still available, but the bearer token is intentionally not recoverable. End and restart the session to download fresh profiles.',
      how_to_test: 'How to test',
      refresh_status: 'Refresh status',
      steps: {
        one: 'Install Test A manually on the Mac, iPhone, or iPad and browse normally.',
        two: 'If Vidi receives requests, remove Test A and install Test B.',
        three: 'Refresh status and compare certificate presence and verification.',
        four: 'Remove the profile and end the diagnostic session when finished.',
      },
      observation: {
        title: 'Session observation',
        expires: 'Expires',
        last_request: 'Last request',
        none_yet: 'None yet',
        client_certificate: 'Client certificate',
        presented: 'Presented',
        not_presented: 'Not presented',
        waiting: 'Waiting',
        tls_verification: 'TLS verification',
        fingerprint: 'Certificate fingerprint',
      },
      confirm: {
        disable_mode: 'Disable Maintenance Mode? This also ends the active Apple DNS diagnostic session.',
        end_session: 'End the Apple DNS diagnostic session? Installed diagnostic profiles will stop resolving through Vidi.',
      },
      success: {
        started: 'Apple DNS diagnostic session started for 15 minutes.',
      },
      errors: {
        maintenance: 'Failed to change Maintenance Mode.',
        status: 'Failed to load Apple DNS diagnostic status.',
        start: 'Failed to start Apple DNS diagnostics.',
        stop: 'Failed to end Apple DNS diagnostics.',
        download: 'Failed to download Test {test} profile.',
        load: 'Failed to load maintenance status.',
      },
    },
    tr: {
      developer_tools: 'Geliştirici araçları',
      title: 'Bakım',
      description: 'Normal öğrenci DNS telemetrisi yazmadan uyarı üretimini duraklatın ve yalıtılmış tanılama çalıştırın.',
      payload_key: 'PayloadCertificateUUID',
      mode: {
        title: 'Bakım Modu',
        paused: 'İzleme uyarıları duraklatıldı',
        active: 'İzleme uyarıları etkin',
      },
      diagnostic: {
        title: 'Apple DNS Tanılama',
        active: 'Etkin',
        inactive: 'Etkin değil',
        description_prefix: 'Apple aygıtının DNS Ayarları yükünü etkinleştirip etkinleştirmediğini ve',
        description_suffix: 'ile istemci kimliği sunup sunmadığını test eden, yalnızca bakım modunda çalışan 15 dakikalık DoH oturumu.',
        end: 'Oturumu bitir',
        start: '15 dakikalık oturum başlat',
        enable_first: 'Apple DNS tanılamasını başlatmadan önce Bakım Modunu etkinleştirin.',
      },
      test_a: {
        label: 'Test A',
        title: 'Yalnızca DNS',
        description: 'İstemci kimliği içermez. Apple DNS profilinin etkinleşip Vidi’ye ulaşıp ulaşmadığını gösterir.',
      },
      test_b: {
        label: 'Test B',
        title: 'DNS + Vidi kimliği',
        description_prefix: 'Vidi CA tarafından imzalanmış yeni bir PKCS#12 kimliği ekler ve bunu şu alanla ilişkilendirir:',
      },
      preparing: 'Hazırlanıyor…',
      download_profile: 'Profili indir',
      token_unavailable: 'Bu oturum başka bir tarayıcı sekmesinde oluşturuldu veya bu sayfa daha sonra yenilendi. Durum hâlâ görüntülenebilir ancak taşıyıcı belirteç kasıtlı olarak geri getirilemez. Yeni profiller indirmek için oturumu bitirip yeniden başlatın.',
      how_to_test: 'Nasıl test edilir',
      refresh_status: 'Durumu yenile',
      steps: {
        one: 'Test A’yı Mac, iPhone veya iPad’e elle yükleyin ve normal şekilde gezinin.',
        two: 'Vidi istek alırsa Test A’yı kaldırın ve Test B’yi yükleyin.',
        three: 'Durumu yenileyin ve sertifika sunumu ile doğrulama sonucunu karşılaştırın.',
        four: 'İşiniz bittiğinde profili kaldırın ve tanılama oturumunu bitirin.',
      },
      observation: {
        title: 'Oturum gözlemi',
        expires: 'Bitiş zamanı',
        last_request: 'Son istek',
        none_yet: 'Henüz yok',
        client_certificate: 'İstemci sertifikası',
        presented: 'Sunuldu',
        not_presented: 'Sunulmadı',
        waiting: 'Bekleniyor',
        tls_verification: 'TLS doğrulaması',
        fingerprint: 'Sertifika parmak izi',
      },
      confirm: {
        disable_mode: 'Bakım Modu kapatılsın mı? Etkin Apple DNS tanılama oturumu da sonlandırılacak.',
        end_session: 'Apple DNS tanılama oturumu sonlandırılsın mı? Yüklü tanılama profilleri Vidi üzerinden çözümlemeyi durduracak.',
      },
      success: {
        started: 'Apple DNS tanılama oturumu 15 dakika için başlatıldı.',
      },
      errors: {
        maintenance: 'Bakım Modu değiştirilemedi.',
        status: 'Apple DNS tanılama durumu yüklenemedi.',
        start: 'Apple DNS tanılaması başlatılamadı.',
        stop: 'Apple DNS tanılaması sonlandırılamadı.',
        download: 'Test {test} profili indirilemedi.',
        load: 'Bakım durumu yüklenemedi.',
      },
    },
  },
})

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
    const ok = await confirm.show(mt('confirm.disable_mode'))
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
    toast.add(mt('errors.maintenance'))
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
    if (!silent) toast.add(mt('errors.status'))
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
    toast.add(mt('success.started'))
  } catch {
    toast.add(mt('errors.start'))
  } finally {
    diagnosticLoading.value = false
  }
}

async function stopDiagnostic() {
  if (!(await confirm.show(mt('confirm.end_session')))) return
  diagnosticLoading.value = true
  try {
    const response = await api.post('/teacher/maintenance', {action: 'ios_dns_stop'})
    diagnostic.value = unwrap<DiagnosticStatus>(response)
    sessionToken.value = null
  } catch {
    toast.add(mt('errors.stop'))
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
    toast.add(mt('errors.download', {test: kind.toUpperCase()}))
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
    toast.add(mt('errors.load'))
  }
  refreshTimer = setInterval(() => void refreshDiagnostic(true), 5000)
})

onUnmounted(() => {
  if (refreshTimer) clearInterval(refreshTimer)
})
</script>
