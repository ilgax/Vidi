<template>
  <section v-if="realDev" class="surface space-y-3">
    <div class="flex justify-between"><h2 class="font-semibold">{{ tr?'Geliştirici':'Developer' }}</h2><details><summary :aria-label="actionsLabel" class="cursor-pointer">•••</summary><button class="text-action block" @click="copy(deviceId)">{{ tr?'Cihaz kimliğini kopyala':'Copy device ID' }}</button><RouterLink class="text-action block" :to="blackbox">{{ tr?'Device Blackbox aç':'Open in Device Blackbox' }}</RouterLink></details></div>
    <dl class="grid sm:grid-cols-2 gap-3"><div><dt class="text-xs text-slate-500">{{ tr?'Cihaz kimliği':'Device ID' }}</dt><dd class="font-mono text-xs break-all mt-1">{{ deviceId }}</dd><button class="text-action text-sm" @click="copy(deviceId)">{{ tr?'Cihaz kimliğini kopyala':'Copy device ID' }}</button></div><div v-if="udid"><dt class="text-xs text-slate-500">{{ 'UDID' }}</dt><dd class="font-mono text-xs break-all mt-1">{{ udid }}</dd><button class="text-action text-sm" @click="copy(udid)">{{ tr?'Kopyala':'Copy' }}</button></div></dl>
    <div class="flex flex-wrap gap-3"><RouterLink class="text-action" :to="blackbox">{{ tr?'Device Blackbox aç':'Open in Device Blackbox' }}</RouterLink><RouterLink class="text-action" :to="relatedLogs(deviceId)">{{ tr?'Cihaz günlükleri':'View device logs' }}</RouterLink></div><p v-if="message" role="status" class="text-sm">{{ message }}</p>
  </section>
</template>
<script setup lang="ts">
import {computed,ref} from 'vue'
import {useI18n} from 'vue-i18n'
import {useAuthStore} from '../stores/auth'
import {relatedLogs} from '../blackbox'
const props=defineProps<{deviceId:string;udid?:string}>(),auth=useAuthStore(),{locale}=useI18n(),tr=computed(()=>locale.value==='tr')
const actionsLabel=computed(()=>tr.value?'Geliştirici işlemleri':'Developer actions')
const realDev=computed(()=>auth.effectiveRole==='dev'&&!auth.impersonateUser),blackbox=computed(()=>`/operations/blackbox/device/${props.deviceId}`),message=ref('')
async function copy(value:string){try{await navigator.clipboard.writeText(value);message.value=tr.value?'Kopyalandı':'Copied'}catch{message.value=tr.value?'Kopyalanamadı':'Could not copy'}}
</script>
