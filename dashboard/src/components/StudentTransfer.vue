<template>
  <div class="transfer-control">
    <span v-if="options?.source" class="text-sm text-slate-500 dark:text-slate-400">{{ copy.owner }}: {{ options.source.name }}</span>
    <button class="btn-secondary" @click="open">{{ copy.title }}</button>
    <UiDialog v-if="visible" :label="copy.title" @close="close">
      <form class="space-y-4 max-w-2xl" @submit.prevent="submit">
        <h2 class="text-lg font-semibold">{{ copy.title }} · {{ studentName }}</h2>
        <p>{{ copy.owner }}: {{ options?.source?.name ?? '—' }}</p>
        <label class="block">{{ copy.destination }}
          <select v-model="destination" class="input mt-1" required :disabled="busy || !!requestBody" @change="selectDestination">
            <option value="" disabled>{{ copy.choose }}</option>
            <option v-for="teacher in options?.teachers.filter(t => t.id !== options?.source?.id)" :key="teacher.id" :value="teacher.id">{{ teacher.name }}</option>
          </select>
        </label>
        <label v-if="destination" class="block">{{ copy.group }}
          <select v-model="group" class="input mt-1" :disabled="busy || !!requestBody"><option value="">{{ copy.ungrouped }}</option><option v-for="item in options?.groups.filter(g => g.teacher_id === destination)" :key="item.id" :value="item.id">{{ item.name }}</option></select>
        </label>
        <p v-if="loading" role="status">{{ copy.loading }}</p>
        <template v-if="options?.preview">
          <p class="rounded-md p-3 bg-amber-50 dark:bg-amber-950 text-amber-900 dark:text-amber-100">{{ copy.impact(options.preview.devices.filter(d => d.enrolled).length) }}</p>
          <p class="text-sm">{{ copy.policyHelp }}</p>
          <details v-for="scope in scopes" :key="scope" class="border-b border-slate-200 dark:border-slate-700 pb-2">
            <summary class="cursor-pointer font-medium">{{ copy.scopes[scope] }} ({{ policies(scope).length }})</summary>
            <div v-if="policies(scope).length" class="overflow-x-auto mt-2"><table class="w-full text-sm"><thead><tr><th class="text-left p-2">{{ copy.rule }}</th><th class="text-left p-2">{{ copy.setting }}</th></tr></thead><tbody><tr v-for="policy in policies(scope)" :key="String(policy.values.id)"><td class="p-2 break-all">{{ policy.values.domain ?? policy.values.category ?? policy.values.package_name }}<span v-if="policy.values.platform"> · {{ policy.values.platform }}</span><span v-if="policy.values.device_id"> · {{ copy.device }} {{ String(policy.values.device_id).slice(0, 8) }}</span></td><td class="p-2"><code class="whitespace-pre-wrap break-all">{{ describePolicy(policy.values) }}</code></td></tr></tbody></table></div>
          </details>
          <label class="flex gap-2 items-start"><input v-model="reviewed" type="checkbox" required :disabled="busy" class="mt-1" />{{ copy.confirm }}</label>
        </template>
        <p v-if="error" role="alert" class="text-rose-600 dark:text-rose-400">{{ error }}</p>
        <div class="flex flex-wrap justify-end gap-2"><button type="button" class="btn-secondary" :disabled="busy" @click="close">{{ copy.cancel }}</button><button type="submit" class="btn-primary" :disabled="busy || loading || !reviewed || !options?.preview || !options?.source">{{ busy ? copy.saving : copy.title }}</button></div>
      </form>
    </UiDialog>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../api'
import { useToast } from '../composables/useToast'
import UiDialog from './UiDialog.vue'

const props = defineProps<{ studentId: string; studentName: string }>()
const emit = defineEmits<{ transferred: [] }>()
type Scope = 'source_defaults' | 'destination_defaults' | 'student' | 'developer'
type Policy = { kind: string; scope: Scope; values: Record<string, unknown> }
type Options = { source: { id: string; name: string; role: string } | null; teachers: { id: string; name: string }[]; groups: { id: string; name: string; teacher_id: string }[]; preview: { revision: string; devices: { id: string; platform: string; enrolled: boolean }[]; policies: Policy[] } | null }
const scopes: Scope[] = ['source_defaults', 'destination_defaults', 'student', 'developer']
const { locale } = useI18n()
const toast = useToast()
const options = ref<Options | null>(null)
const visible = ref(false), busy = ref(false), loading = ref(false), reviewed = ref(false)
const destination = ref(''), group = ref(''), error = ref('')
let requestId = ''
const requestBody = ref<Record<string, unknown> | null>(null)
let generation = 0
const copy = computed(() => locale.value === 'tr' ? {
  title: 'Öğrenciyi aktar', owner: 'Sorumlu', destination: 'Yeni öğretmen', choose: 'Öğretmen seçin', group: 'Hedef grup (isteğe bağlı)', ungrouped: 'Grupsuz', loading: 'Aktarım önizlemesi yükleniyor…', saving: 'Aktarılıyor…', cancel: 'İptal', rule: 'Kural', setting: 'Ayar', device: 'Cihaz', confirm: 'Sorumluluk ve politika değişikliklerini inceledim.',
  impact: (count: number) => `${count} cihazın kaydı, geçmişi ve programları korunur. Eski öğretmen erişimini kaybeder. Kullanılmamış kayıt bağlantıları sona erer, eski grup üyelikleri kaldırılır.`,
  policyHelp: 'Eski öğretmenin genel kuralları sona erer; yeni öğretmenin genel kuralları devreye girer. Öğrenci ve cihaz kuralları taşınır; geliştirici kuralları korunur. Çevrimdışı cihazlar yeniden bağlandığında güncellenir.',
  scopes: { source_defaults: 'Kaldırılan genel kurallar', destination_defaults: 'Yeni genel kurallar', student: 'Taşınan öğrenci ve cihaz kuralları', developer: 'Korunan geliştirici kuralları' },
  failed: 'Aktarım tamamlanamadı. Durumu yenileyip tekrar deneyin.', success: 'Öğrenci aktarıldı. Cihazların yeni politikayı alması bekleniyor.',
} : {
  title: 'Transfer student', owner: 'Owner', destination: 'New teacher', choose: 'Choose a teacher', group: 'Destination group (optional)', ungrouped: 'Ungrouped', loading: 'Loading transfer preview…', saving: 'Transferring…', cancel: 'Cancel', rule: 'Rule', setting: 'Setting', device: 'Device', confirm: 'I reviewed the ownership and policy changes.',
  impact: (count: number) => `${count} devices keep their enrollment, history and schedules. The former teacher loses access. Unused enrollment links expire and existing group memberships are removed.`,
  policyHelp: 'The former teacher’s defaults stop applying and the new teacher’s defaults take effect. Student and device rules move with the student; developer rules remain. Offline devices update when they reconnect.',
  scopes: { source_defaults: 'Defaults removed', destination_defaults: 'New defaults', student: 'Student and device rules retained', developer: 'Developer rules retained' },
  failed: 'Transfer could not complete. Refresh the status and try again.', success: 'Student transferred. Devices still need to receive their updated policy.',
})
function policies(scope: Scope) { return options.value?.preview?.policies.filter(p => p.scope === scope) ?? [] }
function describePolicy(values: Record<string, unknown>) { return JSON.stringify(Object.fromEntries(['active', 'action', 'enabled', 'rule_type', 'mode', 'config'].filter(key => key in values).map(key => [key, values[key]])), null, 2) }
async function refresh() {
  const version = ++generation
  loading.value = true
  try {
    const response = await api.get(`/dev/students/${props.studentId}/transfer`, { params: destination.value ? { destination_id: destination.value } : {}, _skipImpersonate: true })
    if (version === generation) options.value = response.data.data
  } catch { if (version === generation) error.value = copy.value.failed }
  finally { if (version === generation) loading.value = false }
}
function selectDestination() { group.value = ''; reviewed.value = false; requestBody.value = null; requestId = crypto.randomUUID(); if (options.value) options.value.preview = null; void refresh() }
function open() { visible.value = true; error.value = ''; destination.value = ''; group.value = ''; reviewed.value = false; requestId = crypto.randomUUID(); requestBody.value = null; void refresh() }
function close() { if (!busy.value) visible.value = false }
async function submit() {
  if (!options.value?.preview || !options.value.source || busy.value || !reviewed.value) return
  busy.value = true; error.value = ''
  // Retain the exact request after an ambiguous response; never repeat effects.
  requestBody.value ??= { source_id: options.value.source.id, destination_id: destination.value, group_id: group.value || null, request_id: requestId, preview_revision: options.value.preview.revision }
  try {
    await api.post(`/dev/students/${props.studentId}/transfer`, requestBody.value, { _skipImpersonate: true })
    visible.value = false; toast.add(copy.value.success, 'success'); emit('transferred'); void refresh()
  } catch (failure: any) {
    error.value = typeof failure?.response?.data?.detail === 'string' ? failure.response.data.detail : copy.value.failed
    if ([400, 403, 404, 409, 422].includes(failure?.response?.status)) { requestBody.value = null; reviewed.value = false; requestId = crypto.randomUUID(); void refresh() }
  } finally { busy.value = false }
}
onMounted(refresh)
</script>

<style scoped>
.transfer-control { display: flex; flex-wrap: wrap; align-items: center; gap: .75rem; }
</style>
