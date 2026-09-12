<template>
  <section class="surface space-y-4" :aria-labelledby="id">
    <div class="flex flex-wrap justify-between gap-3">
      <h2 :id="id" class="font-semibold">{{ manager ? c.manager : c.host }}</h2>
      <button class="btn-secondary" :disabled="busy || (!manager && !canInspect)" @click="inspect">{{ manager ? c.refresh : c.inspect }}</button>
    </div>
    <p class="text-sm text-slate-500">{{ c.help }}</p>
    <p v-if="error" role="alert" class="text-rose-700 dark:text-rose-300">{{ c.failed }}</p>
    <p v-if="!data" role="status" class="text-sm">{{ c.unavailable }}</p>
    <template v-else>
      <p class="text-xs text-slate-500">{{ c.observed }}: {{ new Date(data.observed_at * 1000).toLocaleString(locale) }}</p>
      <p v-if="stale" class="text-sm text-amber-700 dark:text-amber-300" role="status">{{ c.stale }}</p>
      <p v-if="data.scope === 'verifier'" class="text-sm">{{ c.verifierHelp }}</p>
      <label class="block text-sm">{{ c.search }}<input v-model="search" type="search" class="input mt-1 w-full" /></label>
      <p v-if="!filtered.length" class="text-sm">{{ c.empty }}</p>
      <div class="divide-y divide-slate-200 dark:divide-slate-700">
        <details v-for="row in filtered" :key="row.owner + row.key" class="py-3">
          <summary class="cursor-pointer text-sm"><span class="font-mono break-all">{{ row.key }}</span><span class="ml-2 text-xs text-slate-500">{{ label(c.owners, row.owner) }}</span><span v-if="row.comparison === 'different'" class="ml-2 text-xs text-amber-700 dark:text-amber-300">{{ c.changed }}</span></summary>
          <div class="mt-3 space-y-2 text-sm">
            <p class="text-xs text-slate-500">{{ label(c.sources, row.source) }} · {{ label(c.kinds, row.type) }}</p>
            <div class="grid gap-3 sm:grid-cols-2">
              <div><h3 class="text-xs text-slate-500">{{ c.saved }}</h3><p class="font-mono break-all">{{ value(row.saved) }}</p></div>
              <div><h3 class="text-xs text-slate-500">{{ c.loaded }}</h3><p class="font-mono break-all">{{ value(row.loaded) }}</p></div>
            </div>
            <p v-if="row.sensitive" class="text-xs text-slate-500">{{ c.secret }}</p>
            <p class="text-xs">{{ c.workflow }}: {{ label(c.workflows, row.workflow) }}</p>
            <p class="text-xs">{{ c.applies }}: {{ label(c.restarts, row.restart) }}</p>
            <p v-if="row.dependencies.length" class="text-xs break-all">{{ c.related }}: {{ row.dependencies.join(', ') }}</p>
          </div>
        </details>
      </div>
      <div class="space-y-2 text-sm">
        <p v-for="source in data.sources" :key="source.name">{{ label(c.sources, source.name) }}: {{ value(source) }}<span v-if="source.permissions"> · {{ label(c.permissions, source.permissions) }}</span></p>
        <p v-for="asset in data.assets" :key="asset.name">{{ label(c.assets, asset.name) }}: {{ value(asset) }}<span v-if="asset.permissions"> · {{ label(c.permissions, asset.permissions) }}</span></p>
        <p v-if="data.unrecognized_count" role="status">{{ c.unknown }}: {{ data.unrecognized_count }}</p>
      </div>
      <p class="text-xs text-slate-500">{{ c.files }}</p>
    </template>
  </section>
</template>

<script setup lang="ts">
import {computed, onMounted, ref, useId} from 'vue'
import {useI18n} from 'vue-i18n'
import {operationsApi, type Operation} from '../operations'
import type {InputValue, ManagementInventory} from '../managementConfiguration'
const props = defineProps<{manager?: boolean; operation?: Operation; now: number; online?: boolean; canInspect?: boolean}>()
const emit = defineEmits<{inspect: []}>()
const {locale} = useI18n(), id = useId()
const loaded = ref<ManagementInventory>(), busy = ref(false), error = ref(false), search = ref(''), receivedAt = ref(0)
const data = computed(() => props.manager ? loaded.value : props.operation?.status === 'succeeded' && props.operation.result.data?.format === 1 ? props.operation.result.data as ManagementInventory : undefined)
const currentTime = computed(() => props.manager ? Math.max(props.now, receivedAt.value) : props.now)
const stale = computed(() => !!data.value && ((!props.manager && !props.online) || currentTime.value - data.value.observed_at < 0 || currentTime.value - data.value.observed_at > 120))
const filtered = computed(() => (data.value?.inputs ?? []).filter(row => `${row.key} ${row.owner}`.toLowerCase().includes(search.value.trim().toLowerCase())))
function label(labels: Record<string, string>, key: string) {return labels[key] ?? key}
function value(input: InputValue) {return input.value ?? label(c.value.states, input.status)}
async function inspect() {
  if (!props.manager) {if (props.canInspect) emit('inspect'); return}
  busy.value = true; error.value = false
  try {loaded.value = (await operationsApi.get<ManagementInventory>('/configuration')).data; receivedAt.value = Date.now() / 1000}
  catch {loaded.value = undefined; error.value = true}
  finally {busy.value = false}
}
onMounted(() => {if (props.manager) void inspect()})
const en = {
  manager: 'Management service inputs', host: 'Executor and verifier inputs', refresh: 'Refresh manager inputs', inspect: 'Inspect Operations inputs',
  help: 'Saved inputs and settings loaded by the current process are separate observations. Credentials and filesystem paths are withheld.',
  failed: 'Input inspection failed. Refresh to obtain current evidence.', unavailable: 'No successful input inspection is available.', stale: 'This inspection is old or the host is offline. Refresh the inputs.',
  observed: 'Observed', search: 'Find an Operations input', empty: 'No matching inputs.', saved: 'Saved value', loaded: 'Loaded by the current process', changed: 'Saved and loaded values differ',
  verifierHelp: 'Verifier file values describe the standard installation. They do not prove which overrides or credentials a verification job used. Check its restore receipt separately.',
  secret: 'Presence does not establish that a credential is valid or matches its counterpart.', workflow: 'Change workflow', applies: 'Takes effect', related: 'Related inputs', unknown: 'Uncatalogued entries; values withheld',
  files: 'File presence and permissions do not establish valid key contents or a recoverable backup. Custom verifier paths remain unverified.',
  owners: {manager: 'Management service', executor: 'Host executor', verifier: 'Backup verifier', verifier_service: 'Verifier service'} as Record<string,string>,
  sources: {manager_file: 'Standard management configuration file', manager_store: 'Management settings store', executor_file: 'Executor startup file', standard_verifier_file: 'Standard verifier configuration file', verifier_service: 'Verifier lifecycle inputs', verifier_image: 'Verifier image inputs'} as Record<string,string>,
  kinds: {origin: 'Exact origin', path: 'Private path', identifier: 'Identifier', protected: 'Secret', role: 'Host role', integer: 'Count', url: 'Public URL', boolean: 'Boolean', hostname: 'Host name'} as Record<string,string>,
  states: {set: 'Set', present: 'Present; value withheld', absent: 'Not set', empty: 'Empty', unobserved: 'Unverified', unavailable: 'Unavailable', invalid: 'Invalid; value withheld', unsupported: 'Unsupported file type', duplicate: 'Duplicate definitions', unresolved: 'Unresolved value'} as Record<string,string>,
  workflows: {origin_migration: 'Origin and passkey migration; separate reviewed setup', management_recovery: 'Management backup and recovery procedure', versioned_upgrade: 'Versioned installation or upgrade', host_registration: 'Access: host registration and initial provisioning', provider_managed: 'Provider-managed setup', deferred: 'Credential replacement is outside this iteration', monitoring: 'Monitoring settings'} as Record<string,string>,
  restarts: {manager: 'After management service restart', executor: 'After executor restart', next_verification: 'On the next verification job', none: 'Read from the management store'} as Record<string,string>,
  assets: {management_encryption_key: 'Management encryption key', backup_decryption_identity: 'Standard backup decryption identity', backup_signature_public_key: 'Standard backup signature public key'} as Record<string,string>,
  permissions: {restricted: 'Owner access only', shared: 'Group or other access present', unverified: 'Permissions unverified'} as Record<string,string>,
}
const tr: typeof en = {
  manager: 'Yönetim servisi girdileri', host: 'Yürütücü ve doğrulayıcı girdileri', refresh: 'Yönetim girdilerini yenile', inspect: 'İşletim girdilerini incele',
  help: 'Kaydedilen girdiler ve geçerli işlemin yüklediği ayarlar ayrı gözlemlerdir. Kimlik bilgileri ve dosya sistemi yolları gizlenir.',
  failed: 'Girdi incelemesi başarısız. Güncel kanıt için yenileyin.', unavailable: 'Başarılı bir girdi incelemesi yok.', stale: 'İnceleme eski veya sunucu çevrimdışı. Girdileri yenileyin.',
  observed: 'Gözlem', search: 'İşletim girdisi bul', empty: 'Eşleşen girdi yok.', saved: 'Kaydedilen değer', loaded: 'Geçerli işlemin yüklediği değer', changed: 'Kaydedilen ve yüklenen değerler farklı',
  verifierHelp: 'Doğrulayıcı dosyasındaki değerler standart kurulumu gösterir. Doğrulama görevinin hangi geçersiz kılmaları veya kimlik bilgilerini kullandığını kanıtlamaz. Geri yükleme sonucunu ayrıca kontrol edin.',
  secret: 'Bir kimlik bilgisinin varlığı, geçerli olduğunu veya karşı tarafla eşleştiğini kanıtlamaz.', workflow: 'Değiştirme yöntemi', applies: 'Etkinleşme', related: 'İlgili girdiler', unknown: 'Katalog dışı girdiler; değerler gizli',
  files: 'Dosyanın varlığı ve izinleri, anahtar içeriğinin geçerliliğini veya yedeğin kurtarılabilirliğini kanıtlamaz. Özel doğrulayıcı yolları doğrulanmamış kalır.',
  owners: {manager: 'Yönetim servisi', executor: 'Sunucu yürütücüsü', verifier: 'Yedek doğrulayıcı', verifier_service: 'Doğrulayıcı servisi'},
  sources: {manager_file: 'Standart yönetim yapılandırma dosyası', manager_store: 'Yönetim ayar deposu', executor_file: 'Yürütücü başlangıç dosyası', standard_verifier_file: 'Standart doğrulayıcı yapılandırma dosyası', verifier_service: 'Doğrulayıcı yaşam döngüsü girdileri', verifier_image: 'Doğrulayıcı imaj girdileri'},
  kinds: {origin: 'Tam köken', path: 'Gizli yol', identifier: 'Tanımlayıcı', protected: 'Gizli bilgi', role: 'Sunucu rolü', integer: 'Sayı', url: 'Genel URL', boolean: 'Mantıksal değer', hostname: 'Sunucu adı'},
  states: {set: 'Ayarlı', present: 'Mevcut; değer gizli', absent: 'Ayarlanmamış', empty: 'Boş', unobserved: 'Doğrulanmadı', unavailable: 'Kullanılamıyor', invalid: 'Geçersiz; değer gizli', unsupported: 'Desteklenmeyen dosya türü', duplicate: 'Yinelenen tanımlar', unresolved: 'Çözümlenemeyen değer'},
  workflows: {origin_migration: 'Köken ve geçiş anahtarı taşıma; ayrı incelenen kurulum', management_recovery: 'Yönetim yedekleme ve kurtarma işlemi', versioned_upgrade: 'Sürümlü kurulum veya yükseltme', host_registration: 'Erişim: sunucu kaydı ve ilk kurulum', provider_managed: 'Sağlayıcı tarafından yönetilen kurulum', deferred: 'Kimlik bilgisi değiştirme bu kapsamda değil', monitoring: 'İzleme ayarları'},
  restarts: {manager: 'Yönetim servisi yeniden başlatıldığında', executor: 'Yürütücü yeniden başlatıldığında', next_verification: 'Sonraki doğrulama görevinde', none: 'Yönetim deposundan okunur'},
  assets: {management_encryption_key: 'Yönetim şifreleme anahtarı', backup_decryption_identity: 'Standart yedek çözme kimliği', backup_signature_public_key: 'Standart yedek imza açık anahtarı'},
  permissions: {restricted: 'Yalnızca sahip erişimi', shared: 'Grup veya diğer erişimi var', unverified: 'İzinler doğrulanmadı'},
}
const c = computed(() => locale.value === 'tr' ? tr : en)
</script>
