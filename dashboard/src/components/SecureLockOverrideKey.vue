<template>
  <div class="space-y-2 border-t border-slate-200 pt-4 dark:border-slate-700">
    <h3 class="text-sm font-semibold text-slate-900 dark:text-slate-100">{{ t('dev_controls.override_key_title') }}</h3>
    <p class="text-sm text-slate-500">{{ t('dev_controls.override_key_description') }}</p>
    <p v-if="error" role="alert" class="text-sm text-rose-600">{{ error }}</p>
    <p v-if="!loaded">{{ t('dev_controls.loading') }}</p>
    <div v-else class="flex flex-wrap items-center gap-2">
      <label class="sr-only" for="override-key">{{ t('dev_controls.override_key_title') }}</label>
      <select id="override-key" v-model="selected" class="input min-w-[14rem] flex-1" :disabled="busy">
        <option value="">{{ t('dev_controls.override_key_none') }}</option>
        <option v-for="key in keys" :key="key.id" :value="key.id">{{ key.name }}</option>
      </select>
      <button class="btn-secondary" :disabled="busy || selected === designated" @click="save">{{ t('dev_controls.override_key_save') }}</button>
    </div>
    <p v-if="saved" role="status" class="text-sm text-emerald-600">{{ t('dev_controls.override_key_saved') }}</p>
  </div>
</template>
<script setup lang="ts">
import {onMounted, ref} from 'vue'
import {useI18n} from 'vue-i18n'
import api from '../api'
interface Key { id: string; name: string }
const {t} = useI18n()
const keys = ref<Key[]>([])
const designated = ref(''), selected = ref('')
const loaded = ref(false), busy = ref(false), error = ref(''), saved = ref(false)
async function load() {
  try {
    const [credentials, current] = await Promise.all([
      api.get('/auth/passkey/credentials'),
      api.get('/auth/passkey/secure-lock-credential'),
    ])
    keys.value = Array.isArray(credentials.data.data) ? credentials.data.data : []
    designated.value = selected.value = current.data.data?.credential_id || ''
    loaded.value = true
  } catch { error.value = t('dev_controls.override_key_load_failed') }
}
async function save() {
  busy.value = true; error.value = ''; saved.value = false
  try {
    const result = (await api.put('/auth/passkey/secure-lock-credential', {credential_id: selected.value || null})).data.data
    designated.value = selected.value = result.credential_id || ''
    saved.value = true
  } catch { error.value = t('dev_controls.override_key_save_failed') }
  finally { busy.value = false }
}
onMounted(load)
</script>
