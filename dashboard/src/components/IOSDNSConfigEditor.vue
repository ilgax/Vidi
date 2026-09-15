<template>
  <fieldset :disabled="disabled" class="space-y-4 min-w-0">
    <div class="grid grid-cols-2 gap-3">
      <label class="text-sm">{{ copy.scope }}<select class="input mt-1" :value="modelValue.payload_scope" disabled><option>{{ modelValue.payload_scope }}</option></select></label>
      <label class="text-sm">{{ copy.protocol }}<select class="input mt-1" :value="modelValue.dns_protocol" disabled><option>{{ modelValue.dns_protocol }}</option></select></label>
    </div>
    <p class="text-xs text-slate-500">{{ copy.scopeHelp }}</p>
    <div class="space-y-1">
      <label class="flex items-center gap-2 text-sm"><input type="checkbox" data-dns="url" :checked="modelValue.include_server_url" @change="set('include_server_url', checked($event))" />ServerURL · {{ copy.include }}</label>
      <p class="text-xs break-all text-slate-500">{{ serverUrl }}</p>
      <p v-if="!modelValue.include_server_url" class="text-xs text-amber-700 dark:text-amber-300">{{ copy.urlHelp }}</p>
    </div>
    <div class="space-y-2">
      <label class="flex items-center gap-2 text-sm"><input type="checkbox" data-dns="addresses" :checked="modelValue.server_addresses !== null" @change="set('server_addresses', checked($event) ? ['23.94.105.198'] : null)" />ServerAddresses · {{ copy.include }}</label>
      <input v-if="modelValue.server_addresses !== null" :aria-label="dnsKeys.addresses" class="input" required :placeholder="copy.list" :value="modelValue.server_addresses.join(', ')" @input="set('server_addresses', list($event))" />
    </div>
    <div class="space-y-1">
      <p class="text-xs text-amber-700">{{ copy.experimental }}</p>
      <label class="flex items-center gap-2 text-sm"><input type="checkbox" data-dns="identity" :checked="modelValue.include_identity" @change="set('include_identity', checked($event))" />PayloadCertificateUUID · {{ copy.identity }}</label>
      <p v-if="modelValue.include_identity" class="text-xs text-slate-500">{{ copy.identityHelp }}</p>
    </div>
    <div class="space-y-2">
      <label class="flex items-center gap-2 text-sm"><input type="checkbox" data-dns="ondemand" :checked="modelValue.on_demand_action !== null" @change="set('on_demand_action', checked($event) ? 'Connect' : null)" />OnDemandRules · {{ copy.include }}</label>
      <label v-if="modelValue.on_demand_action !== null" class="flex items-center gap-2 text-sm"><input type="checkbox" data-dns="probe" :checked="!!modelValue.url_string_probe" @change="set('url_string_probe', checked($event) ? 'http://captive.apple.com/hotspot-detect.html' : null)" />{{ copy.captive }}</label>
      <label v-if="modelValue.on_demand_action !== null" class="block text-sm">{{ copy.action }}<select class="input mt-1" disabled><option>{{ modelValue.on_demand_action }}</option></select></label>
    </div>
    <div class="space-y-2">
      <label class="flex items-center gap-2 text-sm"><input type="checkbox" data-dns="domains" :checked="modelValue.supplemental_match_domains !== null" @change="set('supplemental_match_domains', checked($event) ? [] : null)" />SupplementalMatchDomains · {{ copy.include }}</label>
      <input v-if="modelValue.supplemental_match_domains !== null" :aria-label="dnsKeys.domains" class="input" required :placeholder="copy.list" :value="modelValue.supplemental_match_domains.join(', ')" @input="set('supplemental_match_domains', list($event))" />
    </div>
    <div class="space-y-2">
      <label class="flex items-center gap-2 text-sm"><input type="checkbox" data-dns="failover" :checked="modelValue.allow_failover !== null" @change="set('allow_failover', checked($event) ? false : null)" />AllowFailover · {{ copy.include }}</label>
      <select v-if="modelValue.allow_failover !== null" :aria-label="dnsKeys.failover" class="input" :value="String(modelValue.allow_failover)" @change="set('allow_failover', ($event.target as HTMLSelectElement).value === 'true')"><option value="false">{{ String(false) }}</option><option value="true">{{ String(true) }}</option></select>
      <p class="text-xs text-slate-500">{{ copy.newer }}</p>
    </div>
    <details class="text-sm">
      <summary class="cursor-pointer font-medium">{{ copy.preview }}</summary>
      <pre class="mt-2 rounded bg-slate-100 dark:bg-slate-950 p-3 text-xs whitespace-pre-wrap break-all max-h-64 overflow-auto">{{ preview }}</pre>
    </details>
  </fieldset>
</template>
<script setup lang="ts">
import {computed} from 'vue'
import {useI18n} from 'vue-i18n'
import {dnsCopy, dnsKeys, dnsPreview, type IOSDNSConfig} from '../iosDnsConfig'
const props = defineProps<{modelValue: IOSDNSConfig; serverUrl: string; disabled?: boolean}>()
const emit = defineEmits<{'update:modelValue': [IOSDNSConfig]}>()
const {locale} = useI18n()
const copy = computed(() => dnsCopy(locale.value))
const preview = computed(() => dnsPreview(props.modelValue, props.serverUrl))
function set<K extends keyof IOSDNSConfig>(key: K, value: IOSDNSConfig[K]) { emit('update:modelValue', {...props.modelValue, [key]: value}) }
const checked = (event: Event) => (event.target as HTMLInputElement).checked
const list = (event: Event) => (event.target as HTMLInputElement).value.split(',').map(s => s.trim())
</script>
