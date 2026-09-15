<template>
  <div class="space-y-5 max-w-6xl">
    <h1 class="page-title">{{ 'Device Blackbox' }}</h1>
    <form class="flex gap-2" @submit.prevent="search()">
      <label class="sr-only" for="blackbox-search">{{ tr ? 'Cihaz ara' : 'Search devices' }}</label>
      <input id="blackbox-search" v-model="query" class="input flex-1 min-w-0" :placeholder="searchPlaceholder" maxlength="160" />
      <button class="btn-primary" :disabled="busy">{{ tr ? 'Ara' : 'Search' }}</button>
    </form>
    <OperationsNav />
    <p v-if="error" role="alert" class="text-rose-600">{{ error }}</p>
    <p v-if="busy" role="status">{{ tr ? 'Yükleniyor…' : 'Loading…' }}</p>
    <section v-if="!deviceId || searched" class="surface p-4 sm:p-5 space-y-3">
      <RouterLink v-for="result in results" :key="result.id" :to="`/operations/blackbox/device/${result.id}`" class="block border-b border-slate-200 dark:border-slate-800 py-3">
        <strong>{{ result.student_name }}</strong><p>{{ result.name || result.model || result.platform }} · {{ result.platform }} · {{ result.model }}</p>
        <p class="text-xs text-slate-500">{{ tr ? 'Yönetim' : 'Management' }}: {{ date(result.last_management_checkin) }} · DNS: {{ date(result.last_dns_at) }} · {{ result.removed_at ? (tr?'Kaldırıldı':'Removed') : (tr?'Kayıtlı':'Enrolled') }}</p>
      </RouterLink>
      <p v-if="!results.length && !busy">{{ tr ? 'Eşleşen cihaz yok.' : 'No matching devices.' }}</p>
      <button v-if="nextSearch" class="btn-secondary" @click="search(true)">{{ tr ? 'Daha fazla' : 'More devices' }}</button>
    </section>
    <template v-if="device">
      <section class="surface p-4 sm:p-5 space-y-4">
        <div class="flex flex-wrap justify-between gap-3"><div><h2 class="text-xl font-semibold">{{ device.student_name }} · {{ device.name || device.model || device.platform }}</h2><p class="text-slate-500">{{ device.model }} · {{ device.platform }} {{ device.os_version }}</p></div>
          <div class="flex gap-2 items-start"><button class="btn-secondary" :disabled="busy" @click="loadDevice">{{ tr ? 'Tanılamayı yenile' : 'Refresh diagnostics' }}</button><RouterLink class="btn-secondary" :to="relatedLogs(device.id)">{{ tr ? 'Tüm günlükler' : 'View all logs' }}</RouterLink></div></div>
        <div class="grid sm:grid-cols-2 lg:grid-cols-4 gap-3">
          <button v-for="card in cards" :key="card.section" class="text-left rounded-lg border border-slate-200 dark:border-slate-700 p-3" @click="openSection(card.section)"><span class="text-sm text-slate-500">{{ card.label }}</span><strong class="block mt-1">{{ card.value }}</strong><span class="block text-xs mt-2">{{ card.detail }}</span></button>
        </div>
        <details><summary class="cursor-pointer font-medium">{{ tr ? 'Geliştirici kimlikleri' : 'Developer identifiers' }}</summary><dl class="mt-3 grid gap-3 sm:grid-cols-3"><div v-for="field in identifiers" :key="field.label"><dt class="text-xs text-slate-500">{{ field.label }}</dt><dd class="font-mono text-xs break-all mt-1">{{ field.value }}</dd><button class="text-action text-sm mt-1" @click="copy(field.value)">{{ tr?'Kopyala':'Copy' }}</button></div></dl></details>
        <p v-if="copied" role="status" class="text-sm">{{ tr?'Kopyalandı':'Copied' }}</p>
      </section>
      <section class="surface p-4 sm:p-5 space-y-3">
        <h2 class="font-semibold">{{ tr?'Uyarılar / Olaylar':'Alerts / Incidents' }}</h2>
        <p v-if="!incidents.length" class="text-slate-500">{{ empty }}</p>
        <article v-for="issue in incidents" :key="issue.id" class="border-t border-slate-200 dark:border-slate-800 pt-3">
          <div class="flex flex-wrap justify-between gap-2"><button class="text-action text-left" @click="loadEvidence(issue.id)">{{ issue.type }} · {{ issue.requires_attention ? (tr?'İlgi gerekiyor':'Attention') : issue.teacher_severity || issue.dev_severity }} · {{ issue.state }}</button><RouterLink class="text-action text-sm" :to="relatedLogs(device.id, issue.detected_at || issue.first_seen_at || issue.last_seen_at)">{{ tr?'İlgili günlükler':'Related logs' }}</RouterLink></div>
          <div v-if="snapshots[issue.id]" class="mt-3 space-y-3"><p v-if="!snapshots[issue.id]!.length">{{ empty }}</p><div v-for="snapshot in snapshots[issue.id]" :key="snapshot.id" class="rounded border border-slate-200 dark:border-slate-700 p-3">
            <h3 class="font-medium">{{ tr?'Bu olay neden oluşturuldu?':'Why was this issue raised?' }}</h3><p class="text-sm mt-1">{{ date(snapshot.occurred_at) }} · {{ snapshot.details.rule }} · v{{ snapshot.details.rule_version }}</p>
            <p class="text-sm mt-2">{{ decisionReason(snapshot.details,tr) }}</p><BlackboxEvidence class="mt-3" :evidence="{...snapshot.details.observed_values, observed_elapsed_seconds:snapshot.details.observed_elapsed_seconds, warning_after:snapshot.details.rule_configuration?.warning_after, attention_after:snapshot.details.rule_configuration?.attention_after, critical_after:snapshot.details.rule_configuration?.critical_after}" />
            <RouterLink class="text-action text-sm" :to="relatedLogs(device.id,snapshot.occurred_at,'core',snapshot.details)">{{ tr?'İlgili günlükler':'Related logs' }}</RouterLink><details class="mt-2"><summary>{{ tr?'Ham kanıt':'Raw evidence' }}</summary><pre class="text-xs whitespace-pre-wrap break-all mt-2">{{ JSON.stringify(snapshot.details,null,2) }}</pre></details>
          </div><button v-if="nextEvidence[issue.id]" class="btn-secondary" @click="loadEvidence(issue.id,true)">{{ tr?'Daha eski kararlar':'Older decisions' }}</button></div>
        </article>
      </section>
      <section class="surface p-4 sm:p-5 space-y-3">
        <div class="flex flex-wrap justify-between gap-2"><h2 class="font-semibold">{{ tr?'Birleşik zaman çizelgesi':'Unified timeline' }}</h2><select v-model="days" class="input" :aria-label="rangeLabel" @change="loadTimeline()"><option :value="1">{{ '24h' }}</option><option :value="7">{{ '7d' }}</option><option :value="30">{{ '30d' }}</option></select></div>
        <p v-if="!events.length">{{ empty }}</p>
        <ol class="space-y-2"><li v-for="event in events" :key="event.key" class="border-l-2 border-slate-200 dark:border-slate-700 pl-3 py-2"><details><summary class="cursor-pointer"><time class="text-xs text-slate-500">{{ date(event.occurred_at) }}</time> <span class="badge mx-2">{{ event.service }}</span> {{ event.event_type }}</summary><p class="mt-2 text-xs text-slate-500">{{ event.source_record_type }} · {{ event.source_record_id }}</p><BlackboxEvidence class="mt-2" :evidence="event.evidence" /><RouterLink class="text-action text-sm" :to="relatedLogs(device.id,event.occurred_at,event.service,event.evidence)">{{ tr?'İlgili günlükler':'View related logs' }}</RouterLink><details class="mt-2"><summary>{{ tr?'Ham kanıt':'Raw evidence' }}</summary><pre class="text-xs whitespace-pre-wrap break-all">{{ JSON.stringify(event,null,2) }}</pre></details></details></li></ol>
        <button v-if="nextTimeline" class="btn-secondary" :disabled="busy" @click="loadTimeline(true)">{{ tr?'Daha eski olaylar':'Older events' }}</button>
      </section>
      <section class="surface p-4 sm:p-5 space-y-3">
        <h2 class="font-semibold">{{ device.platform==='ios' ? 'iOS DNS' : 'Android VPN / DNS' }} · {{ tr?'Tanılama zinciri':'Diagnostic chain' }}</h2>
        <p class="text-sm text-slate-500">✓ {{ tr?'Doğrulandı':'Confirmed' }} · ✗ {{ tr?'Doğrulanmış hata':'Confirmed failure' }} · ? {{ tr?'Bilinmiyor / kanıt yok':'Unknown / no evidence' }}</p>
        <details v-for="stage in stages" :key="stage.key" class="border-t border-slate-200 dark:border-slate-800 pt-2"><summary class="cursor-pointer">{{ stageSymbols[stage.status] }} {{ stage.label }}</summary><p class="text-xs mt-2">{{ stage.service }} · {{ stage.status }}</p><p v-if="!stage.evidence" class="text-sm mt-2">{{ empty }}</p><BlackboxEvidence v-else class="mt-2" :evidence="stage.evidence" /><RouterLink class="text-action text-sm" :to="relatedLogs(device.id,stage.evidence?.occurred_at as string | undefined,stage.service,stage.evidence || {})">{{ tr?'İlgili günlükler':'View related logs' }}</RouterLink></details>
      </section>
      <section class="surface p-4 sm:p-5 space-y-3">
        <details v-for="section in sections" :id="`diagnostic-${section.key}`" :key="section.key" @toggle="sectionToggle($event,section.key)"><summary class="cursor-pointer font-medium">{{ section.label }}</summary><p v-if="!diagnostics[section.key]" class="text-sm mt-2">{{ tr?'Yükleniyor…':'Loading…' }}</p><template v-else><p class="text-xs text-slate-500 mt-2">{{ diagnostics[section.key].source }}</p><BlackboxEvidence class="mt-2" :evidence="diagnostics[section.key].evidence" /></template></details>
        <RouterLink class="text-action block" :to="relatedLogs(device.id)">{{ tr?'Ham günlükler':'Raw Logs' }}</RouterLink>
      </section>
    </template>
  </div>
</template>
<script setup lang="ts">
import {computed,onMounted,ref,watch} from 'vue'
import {useRoute,useRouter} from 'vue-router'
import {useI18n} from 'vue-i18n'
import api from '../api'
import OperationsNav from '../components/OperationsNav.vue'
import BlackboxEvidence from '../components/BlackboxEvidence.vue'
import {relatedLogs,stageSymbols,decisionReason,type BlackboxDevice,type BlackboxEvent,type BlackboxStage} from '../blackbox'
const route=useRoute(),router=useRouter(),{locale}=useI18n(),tr=computed(()=>locale.value==='tr')
const searchPlaceholder=computed(()=>tr.value?'Öğrenci, cihaz adı, UUID, UDID ara…':'Search student, device name, UUID, UDID…'),rangeLabel=computed(()=>tr.value?'Zaman aralığı':'Time range')
const deviceId=computed(()=>String(route.params.deviceId || ''))
const query=ref(''),busy=ref(false),error=ref(''),searched=ref(false),copied=ref(false),days=ref(7)
const results=ref<BlackboxDevice[]>([]),nextSearch=ref<string|null>(null),device=ref<BlackboxDevice|null>(null)
const incidents=ref<any[]>([]),snapshots=ref<Record<string,any[]>>({}),events=ref<BlackboxEvent[]>([]),nextTimeline=ref<string|null>(null),stages=ref<BlackboxStage[]>([]),diagnostics=ref<Record<string,any>>({})
const nextEvidence=ref<Record<string,number|null>>({})
const empty=computed(()=>tr.value?'Bu dönem için kayıtlı kanıt yok.':'No recorded evidence available for this period.')
const identifiers=computed(()=>device.value?[{label:'Device ID',value:device.value.id},{label:'UDID',value:device.value.udid},{label:'Student ID',value:device.value.student_id}].filter(field=>field.value):[])
function date(value:string|null|undefined){return value?new Date(value).toLocaleString(locale.value):(tr.value?'Hiçbir zaman':'Never')}
const cards=computed(()=>device.value?[
  {section:'management',label:tr.value?'Yönetim':'Management',value:device.value.last_management_checkin?(Date.now()-Date.parse(device.value.last_management_checkin)<300000 && Date.now()>=Date.parse(device.value.last_management_checkin)?(tr.value?'Yakın zamanda iletişim':'Recent contact'):(tr.value?'Eski iletişim':'Last contact is old')):(tr.value?'İletişim yok':'No recorded contact'),detail:date(device.value.last_management_checkin)},
  {section:'dns',label:'DNS',value:device.value.last_dns_at?(tr.value?'Gözlem mevcut':'Observation recorded'):(tr.value?'Etkinlik yok':'No activity'),detail:date(device.value.last_dns_at)},
  {section:'enrollment',label:tr.value?'Kayıt':'Enrollment',value:device.value.removed_at?(tr.value?'Kaldırıldı':'Removed'):(tr.value?'Kayıtlı':'Enrolled'),detail:date(device.value.enrolled_at)},
  ...(device.value.platform==='android'?[{section:'enforcement',label:tr.value?'Uygulama denetimi':'Enforcement',value:device.value.protection_health_reported_at && Date.now()-Date.parse(device.value.protection_health_reported_at)<300000?String(device.value.protection_health?.vpn || 'Unknown'):'Unknown',detail:date(device.value.protection_health_reported_at)}]:[]),
  {section:'network',label:tr.value?'Ağ':'Network',value:device.value.last_ip_type||'Unknown',detail:device.value.last_ip||'—'},
]:[])
const sections=computed(()=>[
  {key:'enrollment',label:tr.value?'Kayıt':'Enrollment'},{key:'management',label:device.value?.platform==='android'?'App / Heartbeat':(tr.value?'Yönetim':'Management')},
  ...(device.value?.platform==='ios'?[{key:'profiles',label:tr.value?'Profiller':'Profiles'}]:[{key:'enforcement',label:tr.value?'Uygulama denetimi':'Enforcement'}]),
  {key:'dns',label:'DNS'},{key:'network',label:tr.value?'Ağ':'Network'},{key:'policies',label:tr.value?'Politikalar':'Policies'},
])
async function run(fn:()=>Promise<void>){busy.value=true;error.value='';try{await fn()}catch{error.value=tr.value?'Tanılama yüklenemedi.':'Could not load diagnostics.'}finally{busy.value=false}}
async function search(more=false){await run(async()=>{const {data}=await api.get('/dev/blackbox/devices',{params:{q:query.value,...(more?{after:nextSearch.value}:{})}});results.value=more?[...results.value,...data.data.items]:data.data.items;nextSearch.value=data.data.next;searched.value=true});if(deviceId.value&&!more)await router.push('/operations/blackbox')}
async function loadTimeline(more=false){
  const target=deviceId.value
  if(!target)return
  // Derive both bounds from one instant so request latency cannot exceed the API's 30-day limit.
  const end=Date.now()
  const params=more?{cursor:nextTimeline.value}:{since:new Date(end-days.value*86400000).toISOString(),until:new Date(end).toISOString()}
  await run(async()=>{
    const {data}=await api.get(`/dev/blackbox/devices/${target}/timeline`,{params})
    if(target!==deviceId.value)return
    events.value=more?[...events.value,...data.data.items]:data.data.items
    nextTimeline.value=data.data.next
  })
}
async function loadDevice(){const target=deviceId.value;if(!target)return;device.value=null;events.value=[];snapshots.value={};nextEvidence.value={};diagnostics.value={};stages.value=[];searched.value=false;await run(async()=>{const [summary,chain]=await Promise.all([api.get(`/dev/blackbox/devices/${target}`),api.get(`/dev/blackbox/devices/${target}/chain`)]);if(target!==deviceId.value)return;device.value=summary.data.data.device;incidents.value=summary.data.data.incidents;stages.value=chain.data.data.stages});if(device.value && target===deviceId.value)await loadTimeline()}
async function loadEvidence(id:string,more=false){
  const target=deviceId.value
  await run(async()=>{
    const {data}=await api.get(`/dev/blackbox/devices/${target}/incidents/${id}`,{params:more?{before:nextEvidence.value[id]}:{}})
    if(target!==deviceId.value)return
    snapshots.value[id]=more?[...(snapshots.value[id] || []),...data.data.snapshots]:data.data.snapshots
    nextEvidence.value[id]=data.data.next
  })
}
async function sectionToggle(event:Event,key:string){if(!(event.target as HTMLDetailsElement).open||diagnostics.value[key])return;const target=deviceId.value;await run(async()=>{const {data}=await api.get(`/dev/blackbox/devices/${target}/diagnostics/${key}`);if(target===deviceId.value)diagnostics.value[key]=data.data})}
function openSection(key:string){const el=document.getElementById(`diagnostic-${key}`) as HTMLDetailsElement|null;if(el){el.open=true;el.scrollIntoView({behavior:'smooth',block:'center'})}}
async function copy(value:string){try{await navigator.clipboard.writeText(value);copied.value=true}catch{error.value=tr.value?'Kopyalanamadı.':'Could not copy.'}}
watch(deviceId,()=>{if(deviceId.value)void loadDevice();else device.value=null})
onMounted(()=>{if(deviceId.value)void loadDevice();else void search()})
</script>
