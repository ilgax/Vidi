<template>
  <div class="space-y-5 max-w-5xl"><h1 class="page-title">{{ tr?'Günlükler':'Logs' }}</h1><OperationsNav />
    <section class="surface space-y-3"><p>{{ tr?'Üretim günlükleri bağımsız Operasyon konsolundan okunur. Konsolun ayrı geliştirici girişi vardır.':'Production logs are read through the independent Operations console, which has its own developer sign-in.' }}</p>
      <p v-if="error" role="alert">{{ error }}</p><p v-else-if="!origin">{{ tr?'Operasyon yapılandırması yükleniyor veya kullanılamıyor.':'Operations configuration is loading or unavailable.' }}</p>
      <template v-else><a class="btn-primary inline-flex" :href="destination" target="_blank" rel="noopener noreferrer">{{ tr?'Filtrelenmiş günlükleri aç':'Open filtered logs' }}</a><dl class="grid sm:grid-cols-2 gap-2 text-sm"><template v-for="(value,key) in filters" :key="key"><dt>{{ key }}</dt><dd class="font-mono break-all">{{ value }}</dd></template></dl></template>
    </section>
  </div>
</template>
<script setup lang="ts">
import {computed,onMounted,ref} from 'vue'
import {useRoute} from 'vue-router'
import {useI18n} from 'vue-i18n'
import api from '../api'
import OperationsNav from '../components/OperationsNav.vue'
const route=useRoute(),{locale}=useI18n(),tr=computed(()=>locale.value==='tr'),origin=ref(''),error=ref('')
const filters=computed(()=>Object.fromEntries(['device_id','service','since','until','request_id','message_id','command_uuid','severity','text'].flatMap(key=>typeof route.query[key]==='string'?[[key,route.query[key]]]:[])))
const destination=computed(()=>origin.value+'/recovery?'+new URLSearchParams({section:'logs',...filters.value}).toString())
onMounted(async()=>{try{const {data}=await api.get('/dev/operations');origin.value=data.data.origin||''}catch{error.value=tr.value?'Operasyon yapılandırması yüklenemedi.':'Could not load Operations configuration.'}})
</script>
