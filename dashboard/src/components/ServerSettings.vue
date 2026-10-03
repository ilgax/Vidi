<template>
  <section class="surface p-5 space-y-4">
    <h2 class="font-semibold text-lg">{{ copy.title }}</h2>
    <p class="text-sm text-slate-500">{{ copy.help }}</p>
    <p v-if="loading" role="status">{{ copy.loading }}</p>
    <p v-if="error" role="alert" class="text-sm text-rose-600 whitespace-pre-line">{{ error }}</p>
    <button v-if="!response && !loading" class="btn-secondary" @click="load">{{ copy.retry }}</button>
    <form v-if="response" class="space-y-4" @submit.prevent="save">
      <details v-for="[group, settings] in groups" :key="group">
        <summary class="cursor-pointer font-medium">{{ groupLabel(group, locale) }}</summary>
        <div v-for="setting in settings" :key="setting.key" class="space-y-1 mt-4">
          <label v-if="setting.kind === 'boolean'" class="flex items-center gap-2 text-sm">
            <input :id="inputId(setting)" v-model="draft[setting.key]" type="checkbox" :disabled="saving" @change="saved = false" />
            {{ settingLabel(setting.key, locale) }}
          </label>
          <template v-else>
            <label :for="inputId(setting)" class="block text-sm">{{ settingLabel(setting.key, locale) }}</label>
            <input
              :id="inputId(setting)" v-model="draft[setting.key]" class="input w-full"
              :class="{'font-mono text-xs': setting.key.endsWith('SHA256')}"
              :inputmode="setting.kind === 'text' ? undefined : 'decimal'" :disabled="saving" @input="saved = false"
            />
          </template>
          <p class="text-xs text-slate-500">
            <span class="font-medium">{{ copy.sources[setting.source] }}</span>
            <template v-if="setting.source === 'dashboard' && setting.env_value !== null"> · {{ copy.envValue }}: <code>{{ setting.env_value }}</code></template>
            <template v-else-if="setting.source === 'dashboard'"> · {{ copy.defaultValue }}: <code>{{ display(setting.default) }}</code></template>
            <template v-if="!setting.live"> · {{ copy.restart }}</template>
          </p>
          <p v-if="settingHelp(setting.key, locale)" class="text-xs text-slate-500">{{ settingHelp(setting.key, locale) }}</p>
          <button v-if="setting.source === 'dashboard'" type="button" class="text-xs underline" :disabled="saving" @click="reset(setting.key)">{{ copy.reset }}</button>
        </div>
      </details>
      <p v-if="saved" role="status" class="text-sm text-emerald-700 dark:text-emerald-400">{{ copy.saved }}</p>
      <button type="submit" class="btn-primary" :disabled="saving || !hasChanges">{{ copy.save }}</button>
    </form>
  </section>
</template>
<script setup lang="ts">
import {computed, onMounted, ref} from 'vue'
import {useI18n} from 'vue-i18n'
import api from '../api'
import {
  changedSettings, groupLabel, groupSettings, serverSettingsCopy, settingHelp, settingLabel, settingsError, toInput,
  type ServerSetting, type ServerSettingsResponse, type ServerSettingValue,
} from '../serverSettings'
const {locale} = useI18n()
const response = ref<ServerSettingsResponse | null>(null), draft = ref<Record<string, string | boolean>>({})
const loading = ref(true), saving = ref(false), saved = ref(false), error = ref('')
const copy = computed(() => serverSettingsCopy(locale.value, response.value?.refresh_seconds))
const groups = computed(() => groupSettings(response.value?.settings ?? []))
const hasChanges = computed(() => Object.keys(changedSettings(response.value?.settings ?? [], draft.value)).length > 0)
const options = {_skipImpersonate: true} as any
const inputId = (setting: ServerSetting) => `server-setting-${setting.key.toLowerCase()}`
const display = (value: ServerSettingValue) => value === '' ? '—' : String(value)
function apply(data: ServerSettingsResponse) {
  response.value = data
  draft.value = Object.fromEntries(data.settings.map(setting => [setting.key, toInput(setting)]))
}
async function load() {
  loading.value = true; error.value = ''
  try { const {data} = await api.get('/dev/server-settings', options); apply(data.data) }
  catch (cause) { error.value = settingsError(cause, copy.value.failed, locale.value) } finally { loading.value = false }
}
async function send(changes: Record<string, ServerSettingValue | null>) {
  saving.value = true; error.value = ''; saved.value = false
  try { const {data} = await api.put('/dev/server-settings', {changes}, options); apply(data.data); saved.value = true }
  catch (cause) { error.value = settingsError(cause, copy.value.failed, locale.value) } finally { saving.value = false }
}
const save = () => send(changedSettings(response.value?.settings ?? [], draft.value))
const reset = (key: string) => send({[key]: null})
onMounted(load)
</script>
