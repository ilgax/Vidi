<template>
  <section class="surface space-y-4" aria-labelledby="pool-budget-title">
    <h2 id="pool-budget-title" class="font-semibold">{{ c.title }}</h2>
    <p class="text-sm text-slate-500">{{ c.help }}</p>
    <button class="btn-secondary" :disabled="!canInspect" @click="inspect">{{ c.inspect }}</button>
    <p v-if="!data" class="text-sm" role="status">{{ c.unavailable }}</p>
    <template v-else>
      <p v-if="!fresh" class="text-sm text-amber-700 dark:text-amber-300" role="status">{{ c.stale }}</p>
      <div class="grid gap-3 sm:grid-cols-3 text-sm">
        <div><span class="text-slate-500">{{ c.configured }}</span><p class="font-semibold">{{ data.configured.total ?? c.unknown }}</p></div>
        <div><span class="text-slate-500">{{ c.proposed }}</span><p class="font-semibold">{{ data.proposed.total ?? c.unknown }} + {{ data.headroom }} {{ c.reserve }}</p></div>
        <div><span class="text-slate-500">{{ c.usable }}</span><p class="font-semibold">{{ data.usable }} · {{ data.live.used }} {{ c.used }}</p></div>
      </div>
      <p class="text-sm">{{ c.running }}: {{ data.running.total ?? c.unknown }}</p>
      <p class="text-xs text-slate-500">{{ c.evidence }} {{ c.ceiling }}: {{ data.live.maximum }} · {{ c.protected }}: {{ data.live.reserved }}</p>
      <p class="font-medium" :class="!data.safe ? 'text-amber-700 dark:text-amber-300' : ''">{{ data.safe ? c.fits : c.blocked }}</p>
      <form class="grid gap-3 sm:grid-cols-2" @submit.prevent="inspect">
        <label v-for="row in data.proposed.rows" :key="row.key" class="text-sm">
          {{ configurationFieldLabel(row.key, locale) }}
          <span class="block text-xs text-slate-500">{{ row.service }} × {{ row.replicas }} · {{ current(row.key) }} → {{ row.value ?? c.unknown }}</span>
          <input v-model="changes[row.key]" class="input mt-1 w-full" inputmode="numeric" :aria-label="configurationFieldLabel(row.key, locale)" />
        </label>
        <div class="sm:col-span-2 flex flex-wrap gap-2">
          <button class="btn-secondary" :disabled="!canInspect">{{ c.preview }}</button>
          <button type="button" class="btn-primary" :disabled="!canApply || !fresh || !data.safe || dirty" @click="apply">{{ c.apply }}</button>
        </div>
      </form>
      <p v-if="dirty" class="text-sm" role="status">{{ c.dirty }}</p>
      <p class="text-xs text-slate-500">{{ c.impact }}</p>
    </template>
  </section>
</template>

<script setup lang="ts">
import {computed, ref, watch} from 'vue'
import {useI18n} from 'vue-i18n'
import type {Operation} from '../operations'
import type {PoolBudgetSnapshot} from '../poolBudget'
import {configurationFieldLabel} from '../configurationInventory'
const props = defineProps<{operation?: Operation; now: number; online: boolean; revision: string; canInspect: boolean; canApply: boolean}>()
const emit = defineEmits<{request: [action: string, arguments_: Record<string, unknown>, subject?: string]}>()
const {locale} = useI18n()
const en = {
  title: 'Database connection budget', help: 'Review all six connection limits against live PostgreSQL capacity before applying them through the current release.',
  inspect: 'Inspect connection budget', unavailable: 'A successful budget inspection is required. Missing or failed observations remain unverified.', stale: 'This review expired or the host changed. Inspect again before applying.',
  configured: 'Configured application budget', proposed: 'Reviewed proposed budget', reserve: 'operational reserve', usable: 'Usable database slots', used: 'in use',
  running: 'Budget from running container settings', unknown: 'Unverified', evidence: 'Running environment values describe container configuration. They do not measure active connections or prove application consumption. Missing image defaults remain unverified.',
  ceiling: 'Live connection ceiling', protected: 'PostgreSQL protected slots', fits: 'Reviewed budget fits the current capacity checks', blocked: 'Capacity or recovery state blocks this change',
  preview: 'Review proposed limits', apply: 'Apply reviewed budget', dirty: 'Inputs changed. Review the proposed limits before applying.',
  impact: 'Application deployment briefly interrupts service. The live capacity gate, backup and deployment checks run again. Running container settings are checked afterward. The database connection ceiling is unchanged.',
}
const tr: typeof en = {
  title: 'Veritabanı bağlantı bütçesi', help: 'Etkin sürüm üzerinden uygulamadan önce altı bağlantı sınırını canlı PostgreSQL kapasitesine göre inceleyin.',
  inspect: 'Bağlantı bütçesini incele', unavailable: 'Başarılı bir bütçe incelemesi gerekiyor. Eksik veya başarısız gözlemler doğrulanmamış kalır.', stale: 'İnceleme süresi doldu veya sunucu değişti. Uygulamadan önce yeniden inceleyin.',
  configured: 'Yapılandırılmış uygulama bütçesi', proposed: 'İncelenen önerilen bütçe', reserve: 'işletim rezervi', usable: 'Kullanılabilir veritabanı bağlantıları', used: 'kullanımda',
  running: 'Çalışan konteyner ayarlarından hesaplanan bütçe', unknown: 'Doğrulanmadı', evidence: 'Çalışan ortam değerleri konteyner yapılandırmasını gösterir. Etkin bağlantıları ölçmez veya uygulamanın bu değerleri kullandığını kanıtlamaz. Eksik imaj varsayılanları doğrulanmamış kalır.',
  ceiling: 'Canlı bağlantı üst sınırı', protected: 'PostgreSQL korumalı bağlantıları', fits: 'İncelenen bütçe güncel kapasite kontrollerine uyuyor', blocked: 'Kapasite veya kurtarma durumu değişikliği engelliyor',
  preview: 'Önerilen sınırları incele', apply: 'İncelenen bütçeyi uygula', dirty: 'Girdiler değişti. Uygulamadan önce önerilen sınırları inceleyin.',
  impact: 'Uygulama dağıtımı hizmeti kısa süreli keser. Canlı kapasite, yedekleme ve dağıtım kontrolleri yeniden çalışır. Ardından çalışan konteyner ayarları kontrol edilir. Veritabanı bağlantı üst sınırı değişmez.',
}
const c = computed(() => locale.value === 'tr' ? tr : en)
const data = computed(() => props.operation?.status === 'succeeded' && props.operation.result.data?.format === 1 ? props.operation.result.data as PoolBudgetSnapshot : undefined)
const changes = ref<Record<string, string>>({})
watch(() => data.value?.inspection_id, () => {changes.value = {...data.value?.changes}}, {immediate: true})
const fresh = computed(() => !!data.value && props.online && data.value.host_revision === props.revision && props.now - data.value.observed_at >= 0 && props.now - data.value.observed_at <= 60)
const dirty = computed(() => !!data.value && Object.entries(data.value.changes).some(([key, value]) => changes.value[key] !== value))
function current(key: string) {const row=data.value?.configured.rows.find(row => row.key === key); return row?.source === 'contract_default' ? `${row.value} (${locale.value === 'tr' ? 'sürüm sözleşmesi varsayılanı' : 'contract default'})` : row?.value ?? c.value.unknown}
function inspect() {if (props.canInspect) emit('request', 'pool_budget', {changes: {...changes.value}})}
function apply() {if (data.value && props.canApply && fresh.value && data.value.safe && !dirty.value) emit('request', 'apply_pool_budget', {inspection_id: data.value.inspection_id}, `${c.value.title} · ${data.value.configured.total ?? c.value.unknown} → ${data.value.proposed.total} + ${data.value.headroom}`)}
</script>
