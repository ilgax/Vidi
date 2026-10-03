<template>
  <div class="space-y-5 max-w-3xl">
    <h1 class="page-title">{{ copy.title }}</h1>
    <OperationsNav />
    <p class="page-description">{{ copy.description }}</p>
    <ServerSettings />
    <IOSDNSDefaults />
    <p v-if="loading" role="status">{{ copy.loading }}</p>
    <p v-else-if="error" class="text-rose-600" role="alert">{{ error }}</p>
    <section v-else class="surface space-y-4">
      <template v-if="origin">
        <p>{{ copy.ready }}</p>
        <a :href="origin + '/recovery?section=' + encodeURIComponent(String($route.query.section || 'overview'))" class="btn-primary inline-flex" target="_blank" rel="noopener noreferrer">{{ copy.open }}</a>
        <p class="text-sm text-slate-500">{{ copy.bookmark }}</p>
      </template>
      <p v-else>{{ copy.unconfigured }}</p>
    </section>
  </div>
</template>
<script setup lang="ts">
import {computed, onMounted, ref} from 'vue'
import {useI18n} from 'vue-i18n'
import api from '../api'
import IOSDNSDefaults from '../components/IOSDNSDefaults.vue'
import OperationsNav from '../components/OperationsNav.vue'
import ServerSettings from '../components/ServerSettings.vue'
const {locale} = useI18n()
const origin = ref(''), error = ref(''), loading = ref(true)
const copy = computed(() => locale.value === 'tr' ? {
  title: 'Operasyonlar', description: 'Sunucular, tanılama, bakım ve kurtarma işlemleri.', loading: 'Yükleniyor…',
  ready: 'Operasyon konsolu, Vidi servisleri kullanılamadığında da çalışır.', open: 'Operasyon konsolunu aç',
  bookmark: 'Kesinti sırasında doğrudan erişmek için kurtarma adresini yer imlerinize ekleyin. Konsolun ayrı bir giriş ve geçiş anahtarı vardır.',
  unconfigured: 'Bağımsız operasyon servisi henüz yapılandırılmadı.', failed: 'Operasyon yapılandırması yüklenemedi.',
} : {
  title: 'Operations', description: 'Servers, diagnostics, maintenance and recovery.', loading: 'Loading…',
  ready: 'The Operations console stays available when Vidi services are unavailable.', open: 'Open Operations console',
  bookmark: 'Bookmark the recovery address for direct access during an outage. The console has its own sign-in and recovery passkey.',
  unconfigured: 'The independent Operations service has not been configured yet.', failed: 'Could not load Operations configuration.',
})
onMounted(async () => {
  try { const {data} = await api.get('/dev/operations'); origin.value = data.data.origin ?? '' }
  catch { error.value = copy.value.failed } finally { loading.value = false }
})
</script>
