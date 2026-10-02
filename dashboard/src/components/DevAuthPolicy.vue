<template>
  <section class="surface space-y-4 p-4">
    <div><h2 class="text-sm font-semibold text-slate-900 dark:text-slate-100">{{ t('dev_controls.policy_title') }}</h2>
      <p class="mt-1 text-sm text-slate-500">{{ t('dev_controls.policy_description') }}</p></div>
    <p v-if="error" role="alert" class="text-sm text-rose-600">{{ error }}</p>
    <p v-if="!policy">{{ t('dev_controls.loading') }}</p>
    <template v-else>
      <ol class="space-y-2">
        <li v-for="(factor, index) in factors" :key="factor" class="flex flex-wrap items-center gap-2 rounded-md border border-slate-200 p-3 dark:border-slate-700">
          <span class="text-xs text-slate-400">{{ index + 1 }}</span>
          <strong class="min-w-[10rem] flex-1 text-sm">{{ t(`dev_controls.${factor}`) }}</strong>
          <span v-if="policy.available_factors.find(item => item.id === factor)?.legacy" class="badge-gray">{{ t('dev_controls.legacy') }}</span>
          <div class="ml-auto flex gap-2">
          <button class="btn-secondary" :disabled="busy || index === 0" :aria-label="$t('dev_controls.move_up', {factor})" @click="move(index, -1)">↑</button>
          <button class="btn-secondary" :disabled="busy || index === factors.length - 1" :aria-label="$t('dev_controls.move_down', {factor})" @click="move(index, 1)">↓</button>
          <button class="btn-secondary" :disabled="busy" @click="factors.splice(index, 1)">{{ t('dev_controls.remove') }}</button>
          </div>
        </li>
      </ol>
      <div class="flex flex-wrap gap-2">
        <button v-for="factor in available" :key="factor.id" class="btn-secondary" :disabled="busy" @click="factors.push(factor.id)">+ {{ t(`dev_controls.${factor.id}`) }}<span v-if="factor.legacy" class="ml-1 text-xs">({{ t('dev_controls.legacy') }})</span></button>
      </div>
      <p class="text-xs text-slate-500">{{ t('dev_controls.policy_snapshot') }}</p>
      <button class="btn-primary" :disabled="busy || factors.length === 0" @click="save">{{ t('dev_controls.save_policy') }}</button>
      <p v-if="saved" role="status" class="text-sm text-emerald-600">{{ t('dev_controls.policy_saved') }}</p>
    </template>
    <SecureLockOverrideKey />
  </section>
</template>
<script setup lang="ts">
import {computed, onMounted, ref} from 'vue'
import {useI18n} from 'vue-i18n'
import api from '../api'
import type {DevPolicy} from '../devControls'
import SecureLockOverrideKey from './SecureLockOverrideKey.vue'
const {t} = useI18n()
const policy = ref<DevPolicy | null>(null)
const factors = ref<string[]>([])
const busy = ref(false), error = ref(''), saved = ref(false)
const available = computed(() => policy.value?.available_factors.filter(item => !factors.value.includes(item.id)) || [])
function move(index: number, direction: number) {
  const value = factors.value.splice(index, 1)[0]
  if (value) factors.value.splice(index + direction, 0, value)
}
async function load() {
  try { policy.value = (await api.get('/teacher/dev-controls/policy')).data.data; factors.value = [...policy.value!.factors] }
  catch { error.value = t('dev_controls.load_failed') }
}
async function save() {
  busy.value = true; error.value = ''; saved.value = false
  try { policy.value = (await api.put('/teacher/dev-controls/policy', {factors: factors.value})).data.data; saved.value = true }
  catch { error.value = t('dev_controls.save_failed') }
  finally { busy.value = false }
}
onMounted(load)
</script>
