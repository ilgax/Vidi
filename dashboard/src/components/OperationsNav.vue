<template>
  <nav class="flex flex-wrap gap-2" :aria-label="navLabel">
    <RouterLink v-for="item in items" :key="item.path" :to="item.path" class="btn-secondary" :aria-current="$route.path === item.path ? 'page' : undefined">{{ item.label }}</RouterLink>
  </nav>
</template>
<script setup lang="ts">
import {computed} from 'vue'
import {useI18n} from 'vue-i18n'
const {locale} = useI18n(), tr = computed(() => locale.value === 'tr')
const navLabel = computed(() => tr.value ? 'Operasyon gezinmesi' : 'Operations navigation')
const items = computed(() => [
  {path:'/operations',label:tr.value?'Genel bakış':'Overview'},
  {path:'/operations/blackbox',label:'Device Blackbox'},
  {path:'/operations/logs',label:tr.value?'Günlükler':'Logs'},
  ...['services','maintenance','configuration','backups','recovery'].map((section,index) => ({path:`/operations?section=${section}`,label:(tr.value?['Servisler','Bakım','Yapılandırma','Yedekler','Kurtarma']:['Services','Maintenance','Configuration','Backups','Recovery'])[index]})),
])
</script>
