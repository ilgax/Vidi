<template>
  <div class="space-y-4">
    <section class="space-y-3 rounded-md border border-slate-200 bg-white p-5 shadow-sm dark:border-slate-800 dark:bg-slate-900">
      <div class="grid grid-cols-1 gap-3 md:grid-cols-4">
        <label class="space-y-1">
          <span class="field-label">{{ $t('blocks.apps.scope') }}</span>
          <select v-model="scope" class="input w-full" @change="loadPolicy">
            <option value="teacher">{{ $t('blocks.apps.scopes.teacher') }}</option>
            <option value="student">{{ $t('blocks.apps.scopes.student') }}</option>
            <option value="device">{{ $t('blocks.apps.scopes.device') }}</option>
          </select>
        </label>
        <label v-if="scope !== 'teacher'" class="space-y-1">
          <span class="field-label">{{ $t('blocks.apps.student') }}</span>
          <select v-model="studentId" class="input w-full" @change="onStudentChange">
            <option value="">{{ $t('blocks.apps.choose_student') }}</option>
            <option v-for="student in students" :key="student.id" :value="student.id">{{ studentName(student) }}</option>
          </select>
        </label>
        <label v-if="scope === 'device' && selectedDevices.length > 1" class="space-y-1">
          <span class="field-label">{{ $t('blocks.apps.device') }}</span>
          <select v-model="deviceId" class="input w-full" @change="loadPolicy">
            <option value="">{{ $t('blocks.apps.choose_device') }}</option>
            <option v-for="device in selectedDevices" :key="device.id" :value="device.id">{{ deviceLabel(device) }}</option>
          </select>
        </label>
        <label class="space-y-1 md:col-span-2">
          <span class="field-label">{{ $t('blocks.apps.search') }}</span>
          <input v-model="search" class="input w-full" type="search" :placeholder="$t('blocks.apps.search_placeholder')" />
        </label>
      </div>
      <p class="text-xs text-slate-500 dark:text-slate-400">{{ $t('blocks.apps.inheritance_help') }}</p>
      <div class="flex flex-wrap items-end gap-2 border-t border-slate-100 pt-3 dark:border-slate-800">
        <label class="min-w-64 flex-1 space-y-1">
          <span class="field-label">{{ $t('blocks.apps.manual_package') }}</span>
          <input v-model="manualPackage" class="input w-full" maxlength="255" :placeholder="$t('blocks.apps.package_placeholder')" />
        </label>
        <label class="min-w-48 flex-1 space-y-1">
          <span class="field-label">{{ $t('blocks.apps.manual_label') }}</span>
          <input v-model="manualLabel" class="input w-full" maxlength="200" :placeholder="$t('blocks.apps.label_placeholder')" />
        </label>
        <button class="btn-secondary" :disabled="!manualPackage.trim()" @click="addManualApp">{{ $t('blocks.apps.add_manual') }}</button>
      </div>
    </section>

    <div v-if="loading" class="space-y-3">
      <div v-for="i in 3" :key="i" class="skeleton h-28 w-full rounded-md"></div>
    </div>
    <p v-else-if="scope !== 'teacher' && (!studentId || (scope === 'device' && !deviceId))" class="rounded-md border border-dashed border-slate-300 p-6 text-center text-sm italic text-slate-500 dark:border-slate-700">
      {{ $t('blocks.apps.choose_scope') }}
    </p>
    <p v-else-if="filteredApps.length === 0" class="rounded-md border border-slate-200 bg-white p-6 text-center text-sm italic text-slate-500 shadow-sm dark:border-slate-800 dark:bg-slate-900">
      {{ $t('blocks.apps.empty') }}
    </p>
    <section v-else class="space-y-3">
      <article v-for="app in filteredApps" :key="app.package_name" class="space-y-3 rounded-md border border-slate-200 bg-white p-4 shadow-sm dark:border-slate-800 dark:bg-slate-900">
        <div class="flex flex-wrap items-start justify-between gap-3">
          <div>
            <h3 class="font-semibold text-slate-900 dark:text-white">{{ app.app_label || app.package_name }}</h3>
            <p class="font-mono text-xs text-slate-400">{{ app.package_name }}</p>
          </div>
          <span class="badge-gray">{{ $t('blocks.apps.observed') }}</span>
        </div>
        <div class="grid grid-cols-1 gap-3 xl:grid-cols-2">
          <div v-for="kind in ruleTypes" :key="kind" class="space-y-2 rounded border border-slate-100 p-3 dark:border-slate-800">
            <div class="flex items-center justify-between gap-2">
              <span class="text-sm font-semibold text-slate-700 dark:text-slate-200">{{ $t(`blocks.apps.rules.${kind}`) }}</span>
              <select v-model="draftFor(app, kind).mode" class="input w-32 py-1 text-xs" @change="saveRule(app, kind)">
                <option value="inherit">{{ $t('blocks.apps.modes.inherit') }}</option>
                <option value="disabled">{{ $t('blocks.apps.modes.disabled') }}</option>
                <option value="configured">{{ $t('blocks.apps.modes.configured') }}</option>
              </select>
            </div>
            <p class="text-xs text-slate-400">
              {{ $t('blocks.apps.effective') }}: {{ modeLabel(app.rules[kind]?.effective_mode || 'inherit') }}
              <span v-if="app.rules[kind]?.source"> · {{ sourceLabel(app.rules[kind]?.source || 'none') }}</span>
            </p>
            <div v-if="draftFor(app, kind).mode === 'configured'" class="space-y-2">
              <input v-if="kind === 'temporary_block'" v-model="draftFor(app, kind).expires_at" class="input w-full py-1 text-sm" type="datetime-local" @change="saveRule(app, kind)" />
              <input v-if="kind === 'daily_allowance' || kind === 'weekly_allowance'" v-model.number="draftFor(app, kind).limit_minutes" class="input w-full py-1 text-sm" type="number" min="1" max="10080" :placeholder="$t('blocks.apps.minutes')" @change="saveRule(app, kind)" />
              <div v-if="kind === 'curfew'" class="grid grid-cols-2 gap-2">
                <input v-model="draftFor(app, kind).start" class="input py-1 text-sm" type="time" @change="saveRule(app, kind)" />
                <input v-model="draftFor(app, kind).end" class="input py-1 text-sm" type="time" @change="saveRule(app, kind)" />
                <input v-model="draftFor(app, kind).days" class="input col-span-2 py-1 text-sm" :placeholder="$t('blocks.apps.days_placeholder')" @change="saveRule(app, kind)" />
              </div>
              <button v-if="kind === 'always_block'" class="btn-primary px-3 py-1 text-xs" :disabled="saving === `${app.package_name}:${kind}`" @click="saveRule(app, kind)">{{ $t('blocks.apps.save') }}</button>
            </div>
          </div>
        </div>
      </article>
    </section>

    <section class="space-y-3 rounded-md border border-slate-200 bg-white p-5 shadow-sm dark:border-slate-800 dark:bg-slate-900">
      <div class="flex items-center justify-between gap-3">
        <h3 class="font-semibold text-slate-900 dark:text-white">{{ $t('blocks.apps.attempts_title') }}</h3>
        <button class="btn-secondary px-3 py-1 text-xs" @click="loadPolicy">{{ $t('btn.refresh') }}</button>
      </div>
      <p v-if="attempts.length === 0" class="text-sm italic text-slate-500">{{ $t('blocks.apps.attempts_empty') }}</p>
      <div v-else class="overflow-x-auto">
        <table class="w-full text-left text-xs">
          <thead class="border-b border-slate-200 text-slate-500 dark:border-slate-700"><tr><th class="px-2 py-2">{{ $t('blocks.apps.app') }}</th><th class="px-2 py-2">{{ $t('blocks.apps.reason') }}</th><th class="px-2 py-2">{{ $t('blocks.apps.attempted_at') }}</th></tr></thead>
          <tbody class="divide-y divide-slate-100 dark:divide-slate-800"><tr v-for="attempt in attempts" :key="attempt.client_event_id"><td class="px-2 py-2"><span class="font-medium">{{ attempt.app_label || attempt.package_name }}</span><span class="block font-mono text-slate-400">{{ attempt.device_id }}</span></td><td class="px-2 py-2">{{ attempt.reason }}</td><td class="px-2 py-2 text-slate-500">{{ fmtDate(attempt.attempted_at) }}</td></tr></tbody>
        </table>
      </div>
    </section>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../api'
import { useToast } from '../composables/useToast'

type Scope = 'teacher' | 'student' | 'device'
type RuleMode = 'inherit' | 'disabled' | 'configured'
type RuleType = 'always_block' | 'temporary_block' | 'daily_allowance' | 'weekly_allowance' | 'curfew'
interface Student { id: string; name: string | null; surname: string | null }
interface Device { id: string; student_id: string; name?: string | null; model?: string | null; platform?: string }
interface RuleView { mode: RuleMode; effective_mode: RuleMode; source: string; config?: Record<string, unknown> }
interface AppView { package_name: string; app_label?: string | null; rules: Partial<Record<RuleType, RuleView>> }
interface Attempt { client_event_id: string; device_id: string; package_name: string; app_label?: string | null; attempted_at: string; reason: string }
interface RuleDraft { mode: RuleMode; expires_at: string; limit_minutes: number | null; start: string; end: string; days: string }

const { t } = useI18n()
const toast = useToast()
const ruleTypes: RuleType[] = ['always_block', 'temporary_block', 'daily_allowance', 'weekly_allowance', 'curfew']
const scope = ref<Scope>('teacher')
const studentId = ref('')
const deviceId = ref('')
const search = ref('')
const manualPackage = ref('')
const manualLabel = ref('')
const loading = ref(false)
const saving = ref('')
const apps = ref<AppView[]>([])
const attempts = ref<Attempt[]>([])
const students = ref<Student[]>([])
const devices = ref<Device[]>([])
const drafts = reactive<Record<string, RuleDraft>>({})

const selectedDevices = computed(() => devices.value.filter(device => !studentId.value || device.student_id === studentId.value))
const filteredApps = computed(() => {
  const needle = search.value.trim().toLowerCase()
  if (!needle) return apps.value
  return apps.value.filter(app => `${app.package_name} ${app.app_label || ''}`.toLowerCase().includes(needle))
})

function studentName(student: Student): string { return [student.name, student.surname].filter(Boolean).join(' ') || student.id }
function deviceLabel(device: Device): string { return device.name || device.model || device.id }
function fmtDate(value: string): string { return new Date(value).toLocaleString() }
function modeLabel(mode: string): string { return t(`blocks.apps.modes.${mode}`) }
function sourceLabel(source: string): string { return t(`blocks.apps.sources.${source}`) }
function draftKey(app: AppView, kind: RuleType): string { return `${app.package_name}:${kind}` }

function draftFor(app: AppView, kind: RuleType): RuleDraft {
  const key = draftKey(app, kind)
  if (!drafts[key]) {
    const config = app.rules[kind]?.config || {}
    drafts[key] = {
      mode: app.rules[kind]?.mode || 'inherit',
      expires_at: typeof config.expires_at === 'string' ? String(config.expires_at).slice(0, 16) : '',
      limit_minutes: typeof config.limit_minutes === 'number' ? config.limit_minutes : null,
      start: typeof config.start === 'string' ? config.start : '20:00',
      end: typeof config.end === 'string' ? config.end : '07:00',
      days: Array.isArray(config.days) ? config.days.join(',') : '0,1,2,3,4',
    }
  }
  return drafts[key]
}

function onStudentChange() {
  deviceId.value = ''
  if (scope.value === 'device' && selectedDevices.value.length === 1) deviceId.value = selectedDevices.value[0].id
  void loadPolicy()
}

function addManualApp() {
  const packageName = manualPackage.value.trim()
  if (!packageName || apps.value.some(app => app.package_name === packageName)) return
  apps.value.unshift({ package_name: packageName, app_label: manualLabel.value.trim() || packageName, rules: {} })
  search.value = packageName
  manualPackage.value = ''
  manualLabel.value = ''
}

function ruleConfig(app: AppView, kind: RuleType): Record<string, unknown> {
  const draft = draftFor(app, kind)
  if (kind === 'temporary_block') return { expires_at: new Date(draft.expires_at).toISOString() }
  if (kind === 'daily_allowance' || kind === 'weekly_allowance') return { limit_minutes: Number(draft.limit_minutes) }
  if (kind === 'curfew') return {
    start: draft.start,
    end: draft.end,
    days: draft.days.split(',').map(value => Number(value.trim())).filter(value => Number.isInteger(value) && value >= 0 && value <= 6),
  }
  return {}
}

async function saveRule(app: AppView, kind: RuleType) {
  const key = draftKey(app, kind)
  if (scope.value !== 'teacher' && !studentId.value) return
  if (scope.value === 'device' && !deviceId.value) return
  const draft = draftFor(app, kind)
  if (draft.mode === 'configured' && kind === 'temporary_block' && !draft.expires_at) return
  if (draft.mode === 'configured' && (kind === 'daily_allowance' || kind === 'weekly_allowance') && (!draft.limit_minutes || draft.limit_minutes < 1)) return
  saving.value = key
  try {
    await api.put('/teacher/app-blocking/rules', {
      package_name: app.package_name,
      app_label: app.app_label,
      scope: scope.value,
      student_id: scope.value === 'teacher' ? undefined : studentId.value,
      device_id: scope.value === 'device' ? deviceId.value : undefined,
      rule_type: kind,
      mode: draft.mode,
      config: draft.mode === 'configured' ? ruleConfig(app, kind) : {},
    })
    await loadPolicy()
  } catch {
    toast.add(t('blocks.apps.err_update'))
  } finally {
    saving.value = ''
  }
}

async function loadPolicy() {
  if (scope.value !== 'teacher' && !studentId.value) { apps.value = []; attempts.value = []; return }
  if (scope.value === 'device' && !deviceId.value) { apps.value = []; attempts.value = []; return }
  loading.value = true
  try {
    const params: Record<string, string> = {}
    if (studentId.value) params.student_id = studentId.value
    if (deviceId.value) params.device_id = deviceId.value
    const response = await api.get('/teacher/app-blocking', { params })
    apps.value = response.data.data?.apps || []
    attempts.value = response.data.data?.attempts || []
    Object.keys(drafts).forEach(key => { delete drafts[key] })
  } catch {
    toast.add(t('blocks.apps.err_load'))
  } finally {
    loading.value = false
  }
}

async function loadReferenceData() {
  try {
    const [studentResponse, deviceResponse] = await Promise.all([api.get('/teacher/students'), api.get('/teacher/devices')])
    students.value = studentResponse.data.data || []
    devices.value = (deviceResponse.data.data || []).filter((device: Device) => !device.platform || device.platform === 'android')
  } catch {
    toast.add(t('blocks.apps.err_load'))
  }
}

onMounted(() => { void Promise.all([loadReferenceData(), loadPolicy()]) })
</script>
