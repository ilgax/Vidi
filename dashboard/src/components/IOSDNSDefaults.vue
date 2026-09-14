<template>
  <section class="surface p-5 space-y-4">
    <h2 class="font-semibold text-lg">{{ copy.title }}</h2>
    <p class="text-sm text-slate-500">{{ copy.help }}</p>
    <p v-if="loading" role="status">{{ copy.loading }}</p>
    <p v-if="error" role="alert" class="text-sm text-rose-600">{{ error }}</p>
    <button v-if="!defaults && !loading" class="btn-secondary" @click="load">{{ copy.retry }}</button>
    <form v-if="defaults && draft" class="space-y-4" @submit.prevent="save">
      <details><summary class="cursor-pointer text-sm font-medium">{{ copy.active }}</summary><p class="text-xs whitespace-pre-line mt-2">{{ dnsSummary(defaults.config) }}</p></details>
      <IOSDNSConfigEditor v-model="draft" :server-url="defaults.managed_server_url" :disabled="saving" @update:model-value="saved = false" />
      <p v-if="saved" role="status" class="text-sm text-emerald-700 dark:text-emerald-400">{{ copy.saved }}</p>
      <div class="flex flex-wrap gap-3">
        <button type="button" class="btn-secondary" :disabled="saving" @click="draft = cloneDNS(defaults.safe_default); saved = false">{{ copy.safe }}</button>
        <button type="submit" class="btn-primary" :disabled="saving">{{ copy.save }}</button>
      </div>
    </form>
  </section>
</template>
<script setup lang="ts">
import {computed, onMounted, ref} from 'vue'
import {useI18n} from 'vue-i18n'
import api from '../api'
import IOSDNSConfigEditor from './IOSDNSConfigEditor.vue'
import {cloneDNS, dnsCopy, dnsSummary, dnsValidationError, type IOSDNSConfig, type IOSDNSDefaults} from '../iosDnsConfig'
const {locale} = useI18n()
const copy = computed(() => dnsCopy(locale.value))
const defaults = ref<IOSDNSDefaults | null>(null), draft = ref<IOSDNSConfig | null>(null)
const loading = ref(true), saving = ref(false), saved = ref(false), error = ref('')
const options = {_skipImpersonate: true} as any
async function load() {
  loading.value = true; error.value = ''
  try { const {data} = await api.get('/dev/ios-dns-config', options); defaults.value = data.data; draft.value = cloneDNS(data.data.config) }
  catch { error.value = copy.value.failed } finally { loading.value = false }
}
async function save() {
  saving.value = true; error.value = ''; saved.value = false
  try { const {data} = await api.put('/dev/ios-dns-config', draft.value, options); defaults.value = data.data; draft.value = cloneDNS(data.data.config); saved.value = true }
  catch (cause) { error.value = dnsValidationError(cause, copy.value.failed) } finally { saving.value = false }
}
onMounted(load)
</script>
