<template>
  <section class="surface space-y-4" aria-labelledby="configuration-inventory-title">
    <div class="flex flex-wrap justify-between gap-2">
      <h2 id="configuration-inventory-title" class="font-semibold">{{ c.title }}</h2>
      <span v-if="data.observed_at" class="text-xs text-slate-500">{{ new Date(data.observed_at * 1000).toLocaleString(locale) }}</span>
    </div>
    <p class="text-sm text-slate-500">{{ c.help }}</p>
    <p v-if="stale" role="status" class="text-sm text-amber-700 dark:text-amber-300">{{ c.stale }}</p>
    <p v-if="!data.catalog?.length" class="text-sm">{{ c.upgrade }}</p>
    <template v-else>
      <div class="grid gap-3 sm:grid-cols-2">
        <label class="text-sm">{{ c.search }}<input v-model="search" type="search" class="input mt-1 w-full" /></label>
        <label class="text-sm">{{ c.group }}<select v-model="group" :aria-label="c.group" class="input mt-1 w-full"><option value="">{{ c.all }}</option><option v-for="item in groups" :key="item" :value="item">{{ c.groups[item] ?? item }}</option></select></label>
      </div>
      <p aria-live="polite" class="text-xs text-slate-500">{{ filtered.length }} {{ c.entries }}</p>
      <div class="divide-y divide-slate-200 dark:divide-slate-700">
        <details v-for="field in visible" :key="field.key" class="py-3">
          <summary class="cursor-pointer text-sm">
            <span class="font-mono break-all">{{ field.key }}</span>
            <span class="ml-2 text-xs text-slate-500">{{ c.groups[field.group] ?? field.group }} · {{ fileLabel(field) }}</span>
            <span v-if="field.running.some(row => row.comparison === 'different')" class="ml-2 text-xs text-amber-700 dark:text-amber-300">{{ c.differs }}</span>
          </summary>
          <div class="mt-3 space-y-3 text-sm">
            <div class="grid gap-3 sm:grid-cols-2">
              <div><h3 class="text-xs text-slate-500">{{ c.file }}</h3><p class="font-mono break-all">{{ display(field.file) }}</p></div>
              <div><h3 class="text-xs text-slate-500">{{ c.owner }}</h3><p>{{ field.owners.join(', ') }}</p></div>
            </div>
            <p v-if="field.sensitive" class="text-xs text-slate-500">{{ c.private }}</p>
            <div><h3 class="text-xs text-slate-500">{{ c.running }}</h3>
              <ul class="space-y-1 mt-1"><li v-for="row in field.running" :key="row.service" class="flex flex-wrap gap-x-2"><strong class="font-medium">{{ row.service }}:</strong><span class="font-mono break-all">{{ display(row) }}</span><span v-if="row.comparison !== 'unknown'" class="text-xs text-slate-500">({{ c.comparisons[row.comparison] ?? row.comparison }})</span></li></ul>
            </div>
            <p class="text-xs"><span class="text-slate-500">{{ c.change }}: </span>{{ field.editable ? c.editable : (c.workflows[field.workflow] ?? field.workflow) }}</p>
            <p v-if="!field.editable && !['build', 'release', 'image', 'bootstrap', 'disaster_recovery'].includes(field.workflow)" class="text-xs text-slate-500">{{ deferredWorkflows.has(field.workflow) ? c.deferredWorkflow : c.pendingWorkflow }}</p>
            <div v-if="Object.keys(field.defaults).length" class="text-xs"><h3 class="text-slate-500">{{ c.defaults }}</h3><p v-for="(value, owner) in field.defaults" :key="owner" class="break-all">{{ owner }}: {{ value }}</p></div>
            <p v-if="Object.keys(field.overrides).length" class="text-xs text-slate-500">{{ c.overrideHelp }}</p>
            <div v-if="field.dependencies.length" class="flex flex-wrap gap-2 text-xs"><span class="text-slate-500">{{ c.dependencies }}:</span><button v-for="key in field.dependencies" :key="key" type="button" class="text-action break-all" @click="search = key; group = ''">{{ key }}</button></div>
          </div>
        </details>
      </div>
      <div v-if="filtered.length > pageSize" class="flex items-center justify-between gap-2 text-sm">
        <button type="button" class="btn-secondary" :disabled="page === 0" @click="page--">{{ c.previous }}</button><span>{{ page + 1 }} / {{ Math.ceil(filtered.length / pageSize) }}</span><button type="button" class="btn-secondary" :disabled="(page + 1) * pageSize >= filtered.length" @click="page++">{{ c.next }}</button>
      </div>
      <details v-if="data.unrecognized_count" class="text-sm"><summary class="cursor-pointer">{{ c.unrecognized }} ({{ data.unrecognized_count }})</summary><p class="mt-2 text-xs text-slate-500">{{ c.unrecognizedHelp }}</p><ul class="mt-2"><li v-for="key in data.unrecognized" :key="key" class="font-mono break-all">{{ key }}</li></ul></details>
    </template>
  </section>
  <section v-if="data.assets?.length" class="surface space-y-3" aria-labelledby="configuration-assets-title">
    <h2 id="configuration-assets-title" class="font-semibold">{{ c.assets }}</h2>
    <p class="text-sm text-slate-500">{{ c.mountHelp }}</p>
    <div class="grid gap-3 sm:grid-cols-2"><div v-for="asset in data.assets" :key="asset.name" class="rounded border border-slate-200 dark:border-slate-700 p-3 text-sm">
      <h3 class="font-medium">{{ c.assetNames[asset.name] ?? asset.name }}</h3>
      <p v-for="mount in asset.mounts" :key="mount.service" class="mt-1">{{ mount.service }}: {{ c.states[mount.status] ?? mount.status }}<span v-if="mount.status === 'mounted'"> · {{ mount.writable ? c.writable : c.readonly }}</span></p>
    </div></div>
  </section>
</template>

<script setup lang="ts">
import {computed, ref, watch} from 'vue'
import {useI18n} from 'vue-i18n'
import type {ConfigurationInventory, ConfigurationRow, ConfigurationValue} from '../configurationInventory'
const props = defineProps<{data: ConfigurationInventory; stale: boolean}>()
const {locale} = useI18n()
const search = ref(''), group = ref(''), page = ref(0), pageSize = 20
const deferredWorkflows = new Set(['firebase_replace', 'r2_replace', 'provider_replace', 'paired_rotation', 'database_rotation', 'jwt_rotation', 'compliance_rotation', 'backup_key_rotation', 'tls_renewal', 'apns_activation', 'ca_recovery', 'origin_change'])
const groups = computed(() => [...new Set(props.data.catalog?.map(row => row.group) ?? [])].sort())
const filtered = computed(() => (props.data.catalog ?? []).filter(row => (!group.value || row.group === group.value) && `${row.key} ${row.owners.join(' ')}`.toLowerCase().includes(search.value.trim().toLowerCase())))
const visible = computed(() => filtered.value.slice(page.value * pageSize, (page.value + 1) * pageSize))
watch([search, group, () => props.data], () => { page.value = 0 })
function display(value: ConfigurationValue) { return value.value ?? c.value.states[value.status] ?? value.status }
function fileLabel(row: ConfigurationRow) { return `${c.value.file}: ${c.value.states[row.file.status] ?? row.file.status}` }
const en = {
  title: 'Configuration inventory', help: 'File settings and running container environments are separate observations. Container values do not prove what an application has loaded or whether a provider accepts its access.',
  stale: 'This inspection no longer matches the current host revision or the host is offline. Refresh configuration before making changes.', upgrade: 'Refresh configuration with an updated executor to load the typed inventory.',
  search: 'Find a setting or service', group: 'Area', all: 'All areas', entries: 'settings', file: 'Runtime file', owner: 'Used by', running: 'Running container environment',
  private: 'Secret values cannot be read back. Presence does not establish validity or agreement between services.',
  change: 'Change workflow', editable: 'Edit above; validated deployment and health checks with service interruption.', pendingWorkflow: 'This dedicated change workflow is not yet available in this build.', deferredWorkflow: 'Credential and certificate management are excluded from this iteration.',
  defaults: 'Defaults in this catalog revision; not verified running values', overrideHelp: 'The shipped Compose definition supplies fixed, derived or fallback values for this setting. Its rule alone does not establish the current effective value.',
  dependencies: 'Related settings', differs: 'File and container differ', previous: 'Previous', next: 'Next',
  unrecognized: 'Uncatalogued file entries', unrecognizedHelp: 'Values are withheld. Review these entries before relying on a complete inventory.',
  assets: 'Mounted certificates and service accounts', mountHelp: 'Mount presence and access are observed from Docker. File contents, certificate expiry, key matching and provider validity are not checked here.', readonly: 'read only', writable: 'writable',
  groups: {database: 'Database', access: 'Access', network: 'Network', school: 'Time zone', android: 'Android integrity', firebase: 'Firebase', telemetry: 'Error reporting', apple: 'Apple MDM', certificates: 'Certificates', backups: 'Backups', release: 'Release pipeline', runners: 'Runners', cloudinary: 'Cloudinary'} as Record<string, string>,
  states: {set: 'Set', present: 'Present; value withheld', absent: 'Not set', empty: 'Empty', unresolved: 'Unresolved expression or multiline value', duplicate: 'Duplicate definitions', invalid: 'Invalid; value withheld', unavailable: 'Unavailable', stopped: 'Container stopped', not_runtime: 'Build or deployment input', running: 'Running', mounted: 'Mounted'} as Record<string, string>,
  comparisons: {same: 'matches file', different: 'differs from file', override: 'differs; Compose rule applies'} as Record<string, string>,
  workflows: {deployment: 'Stage and deploy', capacity: 'Validate total database capacity', database_identity: 'Database identity migration', database_rotation: 'Rotate database access across all consumers', jwt_rotation: 'Rotate signing keys while retaining required old keys', bootstrap: 'Initial account seed; change the account password in its account settings', origin_change: 'Migrate domains, passkeys and enrolled clients', management_origin: 'Configure the independent management origin', paired_rotation: 'Rotate all paired consumers', network_change: 'Validate network dependencies and deploy', compose: 'Managed by the release Compose definition', image: 'Build and publish a reviewed image', provider_replace: 'Validate replacement provider access and deploy', firebase_replace: 'Validate and replace the service account privately', build: 'Public build inputs; update the existing release pipeline', apns_activation: 'Apple-issued renewal and coordinated topic activation', compliance_rotation: 'Add a version while retaining required compliance keys', ca_recovery: 'Recover existing CA identity; no automatic regeneration', tls_renewal: 'Validate, renew and synchronize TLS', r2_replace: 'Validate storage access and preserve backup compatibility', backup_key_rotation: 'Rotate backup keys with restore verification', disaster_recovery: 'Verified recovery procedure and backup required', release: 'Maintained by the existing release pipeline'} as Record<string, string>,
  assetNames: {firebase_account: 'Firebase service account', device_ca_public: 'Device CA certificate', device_ca_private: 'Device CA private key', profile_signer: 'MDM profile signer', proxy_tls: 'Proxy TLS store', acme_store: 'ACME certificate store', backup_signing_private: 'Backup signing key', backup_signing_public: 'Backup verification key'} as Record<string, string>,
}
const tr: typeof en = {
  title: 'Yapılandırma envanteri', help: 'Dosya ayarları ve çalışan konteyner ortamları ayrı gözlemlerdir. Konteyner değerleri, uygulamanın yüklediği ayarları veya sağlayıcının erişimi kabul ettiğini kanıtlamaz.',
  stale: 'Bu inceleme güncel sunucu sürümüyle eşleşmiyor veya sunucu çevrimdışı. Değişiklikten önce yapılandırmayı yenileyin.', upgrade: 'Türlü envanteri yüklemek için güncel yürütücüyle yapılandırmayı yenileyin.',
  search: 'Ayar veya servis ara', group: 'Alan', all: 'Tüm alanlar', entries: 'ayar', file: 'Çalışma dosyası', owner: 'Kullanan servisler', running: 'Çalışan konteyner ortamı',
  private: 'Gizli değerler geri okunamaz. Varlıkları, geçerliliklerini veya servisler arası eşleşmeyi kanıtlamaz.',
  change: 'Değişiklik işlemi', editable: 'Yukarıdan düzenleyin; servis kesintisiyle doğrulanan dağıtım ve sağlık kontrolleri uygulanır.', pendingWorkflow: 'Bu özel değişiklik işlemi bu sürümde henüz kullanılamıyor.', deferredWorkflow: 'Kimlik bilgisi ve sertifika yönetimi bu aşamanın kapsamı dışında.',
  defaults: 'Bu envanter sürümündeki varsayılanlar; çalışan değerler doğrulanmadı', overrideHelp: 'Dağıtılan Compose tanımı bu ayar için sabit, türetilmiş veya yedek değerler sağlar. Bu kural tek başına etkin değeri kanıtlamaz.',
  dependencies: 'İlgili ayarlar', differs: 'Dosya ve konteyner farklı', previous: 'Önceki', next: 'Sonraki',
  unrecognized: 'Envanter dışı dosya girdileri', unrecognizedHelp: 'Değerler gösterilmez. Envanteri eksiksiz kabul etmeden önce bu girdileri inceleyin.',
  assets: 'Bağlanan sertifikalar ve servis hesapları', mountHelp: 'Bağlantı varlığı ve erişimi Docker üzerinden gözlemlenir. Dosya içeriği, sertifika süresi, anahtar eşleşmesi ve sağlayıcı geçerliliği burada kontrol edilmez.', readonly: 'salt okunur', writable: 'yazılabilir',
  groups: {database: 'Veritabanı', access: 'Erişim', network: 'Ağ', school: 'Saat dilimi', android: 'Android bütünlüğü', firebase: 'Firebase', telemetry: 'Hata raporlama', apple: 'Apple MDM', certificates: 'Sertifikalar', backups: 'Yedekler', release: 'Sürüm hattı', runners: 'Çalıştırıcılar', cloudinary: 'Cloudinary'},
  states: {set: 'Ayarlı', present: 'Var; değer gizli', absent: 'Ayarlanmamış', empty: 'Boş', unresolved: 'Çözümlenmemiş ifade veya çok satırlı değer', duplicate: 'Yinelenen tanımlar', invalid: 'Geçersiz; değer gizli', unavailable: 'Kullanılamıyor', stopped: 'Konteyner durmuş', not_runtime: 'Derleme veya dağıtım girdisi', running: 'Çalışıyor', mounted: 'Bağlı'},
  comparisons: {same: 'dosyayla eşleşiyor', different: 'dosyadan farklı', override: 'farklı; Compose kuralı uygulanır'},
  workflows: {deployment: 'Hazırla ve dağıt', capacity: 'Toplam veritabanı kapasitesini doğrula', database_identity: 'Veritabanı kimliği geçişi', database_rotation: 'Tüm kullanan servislerde veritabanı erişimini yenile', jwt_rotation: 'Gerekli eski anahtarları koruyarak imzalama anahtarlarını yenile', bootstrap: 'İlk hesap kurulumu; parolayı hesap ayarlarından değiştirin', origin_change: 'Alan adları, geçiş anahtarları ve kayıtlı istemcileri taşı', management_origin: 'Bağımsız yönetim adresini yapılandır', paired_rotation: 'Tüm eşleşen servislerde anahtarları yenile', network_change: 'Ağ bağımlılıklarını doğrula ve dağıt', compose: 'Sürümün Compose tanımıyla yönetilir', image: 'İncelenmiş imajı derle ve yayımla', provider_replace: 'Yeni sağlayıcı erişimini doğrula ve dağıt', firebase_replace: 'Servis hesabını doğrula ve gizli olarak değiştir', build: 'Açık derleme girdileri; mevcut sürüm hattını güncelleyin', apns_activation: 'Apple yenilemesi ve eşgüdümlü konu etkinleştirmesi', compliance_rotation: 'Gerekli uyumluluk anahtarlarını koruyarak sürüm ekle', ca_recovery: 'Mevcut CA kimliğini kurtar; otomatik yeniden üretim yok', tls_renewal: 'TLS doğrulama, yenileme ve eşitleme', r2_replace: 'Depolama erişimini doğrula, yedek uyumluluğunu koru', backup_key_rotation: 'Geri yükleme doğrulamasıyla yedek anahtarlarını yenile', disaster_recovery: 'Doğrulanmış kurtarma işlemi ve yedek gerekir', release: 'Mevcut sürüm hattıyla yönetilir'},
  assetNames: {firebase_account: 'Firebase servis hesabı', device_ca_public: 'Cihaz CA sertifikası', device_ca_private: 'Cihaz CA özel anahtarı', profile_signer: 'MDM profil imzalayıcı', proxy_tls: 'Proxy TLS deposu', acme_store: 'ACME sertifika deposu', backup_signing_private: 'Yedek imzalama anahtarı', backup_signing_public: 'Yedek doğrulama anahtarı'},
}
const c = computed(() => locale.value === 'tr' ? tr : en)
</script>
