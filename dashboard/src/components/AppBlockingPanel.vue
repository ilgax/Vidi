<template>
  <div class="space-y-4">
    <p v-if="platform === 'ios'" class="text-sm text-slate-600 dark:text-slate-300">{{ $t('compliance.title') }} · {{ $t('compliance.explanation') }}</p>
    <section class="space-y-3 rounded-md border border-slate-200 bg-white p-5 shadow-sm dark:border-slate-800 dark:bg-slate-900">
      <div class="grid grid-cols-1 gap-3 md:grid-cols-4">
        <label class="space-y-1">
          <span class="field-label">{{ $t('blocks.apps.platform') }}</span>
          <select v-model="platform" class="input w-full" @change="onPlatformChange">
            <option value="android">{{ $t('blocks.apps.platforms.android') }}</option>
            <option value="ios">{{ $t('blocks.apps.platforms.ios') }}</option>
          </select>
        </label>
        <label class="space-y-1">
          <span class="field-label">{{ $t('blocks.apps.scope') }}</span>
          <select v-model="targeting" class="input w-full" @change="onTargetingChange">
            <option value="all_students">{{ $t('blocks.apps.scopes.all_students') }}</option>
            <option value="student">{{ $t('blocks.apps.scopes.student') }}</option>
          </select>
        </label>
        <label v-if="targeting === 'student'" class="space-y-1">
          <span class="field-label">{{ $t('blocks.apps.student') }}</span>
          <select v-model="studentId" class="input w-full" @change="onStudentChange">
            <option value="">{{ $t('blocks.apps.choose_student') }}</option>
            <option v-for="student in students" :key="student.id" :value="student.id">{{ studentName(student) }}</option>
          </select>
        </label>
        <label v-if="targeting === 'student' && selectedDevices.length > 1" class="space-y-1">
          <span class="field-label">{{ $t('blocks.apps.device') }}</span>
          <select v-model="applyTo" class="input w-full" @change="onApplyToChange">
            <option value="all">{{ $t('blocks.apps.all_devices') }}</option>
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
          <span class="field-label">{{ $t('blocks.apps.manual_identifier') }}</span>
          <input v-model="manualPackage" class="input w-full" maxlength="255" :placeholder="$t('blocks.apps.identifier_placeholder')" @input="manualError = ''" />
        </label>
        <label class="min-w-48 flex-1 space-y-1">
          <span class="field-label">{{ $t('blocks.apps.manual_label') }}</span>
          <input v-model="manualLabel" class="input w-full" maxlength="200" :placeholder="$t('blocks.apps.label_placeholder')" />
        </label>
        <button class="btn-secondary" :disabled="!manualPackage.trim()" @click="addManualApp">{{ $t('blocks.apps.add_manual') }}</button>
        <p v-if="manualError" class="basis-full text-xs text-red-600 dark:text-red-400">{{ manualError }}</p>
      </div>
    </section>

    <div v-if="loading" class="space-y-3">
      <div v-for="i in 3" :key="i" class="skeleton h-28 w-full rounded-md"></div>
    </div>
    <p v-else-if="targeting === 'student' && !studentId" class="rounded-md border border-dashed border-slate-300 p-6 text-center text-sm italic text-slate-500 dark:border-slate-700">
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
          <span class="badge-gray">{{ app.observed === false ? $t('blocks.apps.manual') : $t('blocks.apps.observed') }}</span>
        </div>
        <div class="grid grid-cols-1 gap-3 xl:grid-cols-2">
          <div v-for="kind in ruleTypes" :key="kind" class="space-y-2 rounded border border-slate-100 p-3 dark:border-slate-800" :class="{ 'opacity-60': !isRuleSupported(kind) }">
            <div class="flex items-center justify-between gap-2">
              <span class="text-sm font-semibold text-slate-700 dark:text-slate-200">{{ $t(`blocks.apps.rules.${kind}`) }}</span>
              <select v-model="draftFor(app, kind).mode" class="input w-32 py-1 text-xs" :disabled="!isRuleSupported(kind)" @change="onModeChange(app, kind)">
                <option value="inherit">{{ $t('blocks.apps.modes.inherit') }}</option>
                <option value="disabled">{{ $t('blocks.apps.modes.disabled') }}</option>
                <option value="configured">{{ $t('blocks.apps.modes.configured') }}</option>
              </select>
            </div>
            <p class="text-xs text-slate-400">
              {{ $t('blocks.apps.effective') }}: {{ modeLabel(app.rules[kind]?.effective_mode || 'inherit') }}
              <span v-if="app.rules[kind]?.source"> · {{ sourceLabel(app.rules[kind]?.source || 'none') }}</span>
            </p>
            <p v-if="!isRuleSupported(kind)" class="text-xs text-amber-700 dark:text-amber-300">{{ $t('blocks.apps.ios_rule_unavailable') }}</p>
            <div v-else-if="draftFor(app, kind).mode === 'configured'" class="space-y-2">
              <select v-if="kind === 'temporary_block'" v-model.number="draftFor(app, kind).duration_minutes" class="input w-full py-1 text-sm">
                <option :value="null">{{ $t('blocks.apps.choose_duration') }}</option>
                <option v-for="minutes in temporaryDurations" :key="minutes" :value="minutes">{{ minutes }} {{ $t('blocks.apps.minutes') }}</option>
              </select>
              <input v-if="kind === 'daily_allowance' || kind === 'weekly_allowance'" v-model.number="draftFor(app, kind).limit_minutes" class="input w-full py-1 text-sm" type="number" min="1" max="10080" :placeholder="$t('blocks.apps.minutes')" />
              <div v-if="kind === 'curfew'" class="grid grid-cols-2 gap-2">
                <input v-model="draftFor(app, kind).start" class="input py-1 text-sm" type="time" />
                <input v-model="draftFor(app, kind).end" class="input py-1 text-sm" type="time" />
                <input v-model="draftFor(app, kind).days" class="input col-span-2 py-1 text-sm" :placeholder="$t('blocks.apps.days_placeholder')" />
              </div>
              <label v-if="platform === 'android'" class="flex items-center gap-2 text-sm"><input type="checkbox" v-model="draftFor(app, kind).allow_access_requests" />{{ $t('access.allow_requests') }}</label>
              <p v-if="draftFor(app, kind).error" class="text-xs text-red-600 dark:text-red-400">{{ draftFor(app, kind).error }}</p>
              <button class="btn-primary px-3 py-1 text-xs" :disabled="saving === `${app.package_name}:${kind}`" @click="saveRule(app, kind)">{{ $t('blocks.apps.save') }}</button>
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
          <tbody class="divide-y divide-slate-100 dark:divide-slate-800"><tr v-for="attempt in attempts" :key="attempt.client_event_id"><td class="px-2 py-2"><span class="font-medium">{{ attempt.app_label || attempt.package_name }}</span><span class="block font-mono text-slate-400">{{ attempt.device_id }}</span></td><td class="px-2 py-2">{{ reasonLabel(attempt.reason) }}</td><td class="px-2 py-2 text-slate-500">{{ fmtDate(attempt.attempted_at) }}</td></tr></tbody>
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
import {
  appBlockingRuleTypes,
  filterAppBlockingCatalog,
  isAppBlockingRuleSupported,
  isValidAppBlockingDuration,
  isValidAppBlockingIdentifier,
  isValidAppBlockingTime,
  parseAppBlockingDays,
  resolveAppBlockingScope,
  type AppBlockingPlatform,
  type AppBlockingRuleType,
} from './appBlockingPolicy'
import {
  appBlockingPolicyKey,
  policyResponseOwnsCurrentSelection,
  policySaveTargetsCurrentSelection,
} from './appBlockingRequest'

type Scope = 'teacher' | 'student' | 'device'
type Targeting = 'all_students' | 'student'
type RuleMode = 'inherit' | 'disabled' | 'configured'
type RuleType = AppBlockingRuleType
type Platform = AppBlockingPlatform
interface Student { id: string; name: string | null; surname: string | null }
interface Device { id: string; student_id: string; name?: string | null; model?: string | null; platform?: string }
interface RuleView { mode: RuleMode; effective_mode: RuleMode; source: string; config?: Record<string, unknown> }
interface AppView { package_name: string; app_label?: string | null; observed?: boolean; pending?: boolean; policyKey?: string; rules: Partial<Record<RuleType, RuleView>> }
interface Attempt { client_event_id: string; device_id: string; package_name: string; app_label?: string | null; attempted_at: string; reason: string }
interface RuleDraft { allow_access_requests: boolean; mode: RuleMode; duration_minutes: number | null; limit_minutes: number | null; start: string; end: string; days: string; error: string }

const { t } = useI18n()
const toast = useToast()
const ruleTypes: RuleType[] = appBlockingRuleTypes
const temporaryDurations = [15, 30, 45, 60, 120, 240, 480, 1440]
const platform = ref<Platform>('android')
const targeting = ref<Targeting>('all_students')
const studentId = ref('')
const applyTo = ref('all')
const search = ref('')
const manualPackage = ref('')
const manualLabel = ref('')
const manualError = ref('')
const loading = ref(false)
const saving = ref('')
const apps = ref<AppView[]>([])
const attempts = ref<Attempt[]>([])
const students = ref<Student[]>([])
const devices = ref<Device[]>([])
const drafts = reactive<Record<string, RuleDraft>>({})
const loadedPolicyKey = ref('')
let policyGeneration = 0
let activePolicyController: AbortController | null = null

const selectedDevices = computed(() => devices.value.filter(device => device.student_id === studentId.value && (device.platform || 'android') === platform.value))
const scope = computed<Scope>(() => resolveAppBlockingScope(
  targeting.value,
  applyTo.value,
  selectedDevices.value.map(device => device.id),
))
const filteredApps = computed(() => {
  return filterAppBlockingCatalog(platform.value, apps.value, search.value)
})

function studentName(student: Student): string { return [student.name, student.surname].filter(Boolean).join(' ') || student.id }
function deviceLabel(device: Device): string { return device.name || device.model || device.id }
function fmtDate(value: string): string { return new Date(value).toLocaleString() }
function modeLabel(mode: string): string { return t(`blocks.apps.modes.${mode}`) }
function sourceLabel(source: string): string { return t(`blocks.apps.sources.${source}`) }
function reasonLabel(reason: string): string {
  const key = `blocks.apps.reasons.${reason}`
  const translated = t(key)
  return translated === key ? t('blocks.apps.reasons.unknown') : translated
}
function draftKey(app: AppView, kind: RuleType): string { return `${platform.value}:${app.package_name}:${kind}` }
function resetDrafts() { Object.keys(drafts).forEach(key => { delete drafts[key] }) }
function isRuleSupported(kind: RuleType): boolean { return isAppBlockingRuleSupported(platform.value, kind) }

function currentPolicyKey(): string {
  return appBlockingPolicyKey({
    platform: platform.value,
    targeting: targeting.value,
    studentId: studentId.value,
    applyTo: applyTo.value,
    scope: scope.value,
  })
}

function invalidateLoadedPolicy() {
  loadedPolicyKey.value = ''
  resetDrafts()
}

function draftFor(app: AppView, kind: RuleType): RuleDraft {
  const key = draftKey(app, kind)
  if (!drafts[key]) {
    const config = app.rules[kind]?.config || {}
    const configuredExpiry = typeof config.expires_at === 'string' ? Date.parse(config.expires_at) : NaN
    const remainingMinutes = Number.isFinite(configuredExpiry)
      ? Math.max(1, Math.ceil((configuredExpiry - Date.now()) / 60000))
      : null
    drafts[key] = {
      mode: app.rules[kind]?.mode || 'inherit',
      allow_access_requests: config.allow_access_requests !== false,
      duration_minutes: typeof config.duration_minutes === 'number' ? config.duration_minutes : remainingMinutes,
      limit_minutes: typeof config.limit_minutes === 'number' ? config.limit_minutes : null,
      start: typeof config.start === 'string' ? config.start : '20:00',
      end: typeof config.end === 'string' ? config.end : '07:00',
      days: Array.isArray(config.days) ? config.days.join(',') : '0,1,2,3,4',
      error: '',
    }
  }
  return drafts[key]
}

function onTargetingChange() {
  studentId.value = ''
  applyTo.value = 'all'
  invalidateLoadedPolicy()
  void loadPolicy()
}

function onPlatformChange() {
  studentId.value = ''
  applyTo.value = 'all'
  manualPackage.value = ''
  manualLabel.value = ''
  manualError.value = ''
  invalidateLoadedPolicy()
  void loadPolicy()
}

function onStudentChange() {
  applyTo.value = 'all'
  invalidateLoadedPolicy()
  void loadPolicy()
}

function onApplyToChange() {
  invalidateLoadedPolicy()
  void loadPolicy()
}

function addManualApp() {
  const packageName = manualPackage.value.trim()
  if (!isValidAppBlockingIdentifier(platform.value, packageName)) {
    manualError.value = t('blocks.apps.invalid_identifier')
    return
  }
  const label = manualLabel.value.trim()
  const existing = apps.value.find(app => app.package_name === packageName)
  if (existing) {
    existing.pending = true
    if (label) existing.app_label = label
  } else {
    apps.value.unshift({
      package_name: packageName,
      app_label: label || packageName,
      observed: false,
      pending: true,
      policyKey: currentPolicyKey(),
      rules: {},
    })
  }
  search.value = packageName
  manualPackage.value = ''
  manualLabel.value = ''
  manualError.value = ''
}

function ruleConfig(app: AppView, kind: RuleType): Record<string, unknown> {
  const draft = draftFor(app, kind)
  const access = platform.value === 'android' ? { allow_access_requests: draft.allow_access_requests } : {}
  if (kind === 'daily_allowance' || kind === 'weekly_allowance') return { ...access, limit_minutes: Number(draft.limit_minutes) }
  if (kind === 'curfew') return { ...access, start: draft.start, end: draft.end, days: parseAppBlockingDays(draft.days) || [] }
  return access
}

function validateDraft(draft: RuleDraft, kind: RuleType): string | null {
  if (draft.mode !== 'configured') return null
  if (kind === 'temporary_block' && !isValidAppBlockingDuration(draft.duration_minutes)) return t('blocks.apps.invalid_duration')
  if ((kind === 'daily_allowance' || kind === 'weekly_allowance') && (!Number.isInteger(draft.limit_minutes) || !draft.limit_minutes || draft.limit_minutes < 1 || draft.limit_minutes > 10080)) return t('blocks.apps.invalid_allowance')
  if (kind === 'curfew' && (!isValidAppBlockingTime(draft.start) || !isValidAppBlockingTime(draft.end) || !parseAppBlockingDays(draft.days))) return t('blocks.apps.invalid_curfew')
  return null
}

function onModeChange(app: AppView, kind: RuleType) {
  const draft = draftFor(app, kind)
  draft.error = ''
  if (draft.mode !== 'configured') void saveRule(app, kind)
}

async function saveRule(app: AppView, kind: RuleType) {
  const key = draftKey(app, kind)
  if (targeting.value === 'student' && !studentId.value) return
  if (!isRuleSupported(kind)) return
  // A selector change can leave the old cards visible while the new request
  // is in flight. Never let a click on an old card submit against the new
  // selector (or vice versa).
  if (
    loading.value ||
    !policySaveTargetsCurrentSelection(
      loadedPolicyKey.value,
      currentPolicyKey(),
      app.policyKey || '',
    )
  ) {
    return
  }
  const draft = draftFor(app, kind)
  const validationError = validateDraft(draft, kind)
  draft.error = validationError || ''
  if (validationError) return
  saving.value = key
  try {
    await api.put('/teacher/app-blocking/rules', {
      package_name: app.package_name,
      app_label: app.app_label,
      platform: platform.value,
      scope: scope.value,
      student_id: scope.value === 'teacher' ? undefined : studentId.value,
      device_id: scope.value === 'device' ? applyTo.value : undefined,
      rule_type: kind,
      mode: draft.mode,
      duration_minutes: draft.mode === 'configured' && kind === 'temporary_block' ? Number(draft.duration_minutes) : undefined,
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
  const generation = ++policyGeneration
  activePolicyController?.abort()
  activePolicyController = null
  const snapshot = {
    platform: platform.value,
    targeting: targeting.value,
    studentId: studentId.value,
    applyTo: applyTo.value,
    scope: scope.value,
  }
  const policyKey = appBlockingPolicyKey(snapshot)
  if (targeting.value === 'student' && !studentId.value) {
    apps.value = []
    attempts.value = []
    loadedPolicyKey.value = ''
    loading.value = false
    resetDrafts()
    return
  }
  const controller = new AbortController()
  activePolicyController = controller
  loading.value = true
  try {
    const params: Record<string, string> = {}
    params.platform = snapshot.platform
    if (snapshot.studentId) params.student_id = snapshot.studentId
    if (snapshot.scope === 'device') params.device_id = snapshot.applyTo
    const response = await api.get('/teacher/app-blocking', { params, signal: controller.signal })
    if (!policyResponseOwnsCurrentSelection(generation, policyGeneration, policyKey, currentPolicyKey())) return
    apps.value = (response.data.data?.apps || []).map((app: AppView) => ({ ...app, policyKey }))
    attempts.value = response.data.data?.attempts || []
    loadedPolicyKey.value = policyKey
    resetDrafts()
  } catch {
    if (controller.signal.aborted || generation !== policyGeneration) return
    toast.add(t('blocks.apps.err_load'))
  } finally {
    if (generation === policyGeneration) {
      loading.value = false
      activePolicyController = null
    }
  }
}

async function loadReferenceData() {
  try {
    const [studentResponse, deviceResponse] = await Promise.all([api.get('/teacher/students'), api.get('/teacher/devices')])
    students.value = studentResponse.data.data || []
    devices.value = deviceResponse.data.data || []
  } catch {
    toast.add(t('blocks.apps.err_load'))
  }
}

onMounted(() => { void Promise.all([loadReferenceData(), loadPolicy()]) })
</script>
