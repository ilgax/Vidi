<template>
  <div class="incidents-page space-y-6">
    <header class="flex flex-wrap items-start justify-between gap-3">
      <div>
        <h2 class="page-title">
          {{ $t(system ? 'incidents.system' : 'incidents.title') }}
        </h2>
        <p v-if="system" class="page-description">
          {{ $t('incidents.system_intro') }}
        </p>
      </div>
      <button
        v-if="!system"
        class="btn-secondary"
        :aria-expanded="settingsOpen"
        @click="settingsOpen = !settingsOpen"
      >
        {{ $t('incidents.settings') }}
      </button>
    </header>

    <section v-if="settingsOpen && !system" class="card p-5 space-y-4">
      <h3 class="font-semibold">{{ $t('incidents.settings') }}</h3>
      <p class="text-sm text-slate-500">
        {{ $t('incidents.safety_settings') }}
      </p>
      <select
        v-model="settingType"
        class="input"
        :aria-label="$t('incidents.type')"
      >
        <option v-for="c in configurable" :key="c.type" :value="c.type">
          {{ title(c.type) }}
        </option>
      </select>
      <label class="flex gap-2"
        ><input v-model="preference.visible" type="checkbox" />{{
          $t('incidents.visible')
        }}</label
      >
      <label class="flex gap-2"
        ><input v-model="preference.warning_attention" type="checkbox" />{{
          $t('incidents.warning_attention')
        }}</label
      >
      <details>
        <summary class="cursor-pointer font-medium">
          {{ $t('incidents.advanced') }}
        </summary>
        <div class="grid sm:grid-cols-3 gap-3 mt-3">
          <label
            >{{ $t('incidents.grace')
            }}<input
              v-model.number="preference.grace_seconds"
              type="number"
              min="0"
              max="86400"
              class="input"
          /></label>
          <label
            >{{ $t('incidents.attention_after')
            }}<input
              v-model.number="preference.attention_seconds"
              type="number"
              min="0"
              max="86400"
              class="input"
          /></label>
          <label
            >{{ $t('incidents.repeat')
            }}<input
              v-model.number="preference.repeat_threshold"
              type="number"
              min="2"
              max="20"
              class="input"
          /></label>
        </div>
      </details>
      <button
        class="btn-primary"
        :disabled="settingsLoading"
        @click="saveSettings"
      >
        {{ $t('incidents.save') }}
      </button>
    </section>

    <UiTabs id="alert-tabs" :model-value="view" :label="$t('incidents.title')" :tabs="[{ id: 'attention', label: $t(system ? 'incidents.active' : 'incidents.attention') }, { id: 'history', label: $t(system ? 'incidents.history' : 'incidents.activity') }]" @update:model-value="view = $event as 'attention' | 'history'" />
    <div id="alert-tabs-panel" role="tabpanel" :aria-labelledby="'alert-tabs-' + view" class="space-y-4">
    <form class="incident-filters" @submit.prevent="applyFilters">
      <input
        v-model="filters.search"
        type="search"
        class="input flex-1 min-w-48"
        :placeholder="$t('incidents.search')"
        :aria-label="$t('incidents.search')"
      />
      <select
        v-model="filters.student_id"
        class="input w-44"
        :aria-label="$t('incidents.student')"
      >
        <option value="">{{ $t('incidents.all_students') }}</option>
        <option v-for="s in students" :key="s.id" :value="s.id">
          {{ s.name }} {{ s.surname }}
        </option>
      </select>
      <select
        v-model="filters.severity"
        class="input w-36"
        :aria-label="$t('incidents.severity')"
      >
        <option value="">{{ $t('incidents.severity') }}</option>
        <option
          v-for="s in system
            ? ['warning', 'critical']
            : ['info', 'warning', 'critical']"
          :key="s"
          :value="s"
        >
          {{ $t(`incidents.${s}`) }}
        </option>
      </select>
      <select
        v-model="filters.type"
        class="input w-56"
        :aria-label="$t('incidents.type')"
      >
        <option value="">{{ $t('incidents.all_types') }}</option>
        <option v-for="c in visibleCatalog" :key="c.type" :value="c.type">
          {{ title(c.type) }}
        </option>
      </select>
      <details class="advanced-filters">
        <summary><UiIcon name="filter" />{{ $t('console.more_filters') }}<span v-if="activeAdvancedFilters" class="filter-count">{{ activeAdvancedFilters }}</span></summary>
        <div class="advanced-filter-fields">
      <input
        v-if="system"
        v-model="filters.component"
        class="input w-40"
        :placeholder="$t('incidents.component')"
        :aria-label="$t('incidents.component')"
      />
      <select
        v-model="filters.state"
        class="input w-36"
        :aria-label="$t('incidents.state')"
      >
        <option value="">{{ $t('incidents.state') }}</option>
        <option value="active">{{ $t('incidents.active') }}</option>
        <option value="resolved">{{ $t('incidents.resolved') }}</option>
      </select>
      <select
        v-model="filters.acknowledged"
        class="input w-48"
        :aria-label="$t('incidents.acknowledgement')"
      >
        <option value="">{{ $t('incidents.acknowledgement') }}</option>
        <option value="true">{{ $t('incidents.acknowledged') }}</option>
        <option value="false">{{ $t('incidents.unacknowledged') }}</option>
      </select>
      <label class="text-xs text-slate-500"
        >{{ $t('incidents.from')
        }}<input v-model="from" type="date" class="input"
      /></label>
      <label class="text-xs text-slate-500"
        >{{ $t('incidents.to') }}<input v-model="to" type="date" class="input"
      /></label>
      </div></details>
      <button class="btn-secondary" type="submit">
        {{ $t('incidents.apply') }}
      </button>
    </form>
    <p v-if="error" role="alert" class="text-rose-600">{{ error }}</p>
    <p v-if="loading" role="status" class="text-slate-500">
      {{ $t('incidents.loading') }}
    </p>
    <div v-else-if="!items.length" class="card p-10 text-center text-slate-500">
      {{ $t('incidents.empty') }}
    </div>
    <div class="incident-list incident-list-separated">
      <IncidentRow v-for="i in items" :key="i.id" :incident="i" :system="system" :busy="busy" @open="open(i.id)" @acknowledge="acknowledge(i)" @delete="remove(i.id)" />
    </div>
    <div v-if="offset > 0 || hasMore" class="flex justify-between">
      <button
        class="btn-secondary"
        :disabled="offset === 0 || loading"
        @click="changePage(-50)"
      >
        {{ $t('incidents.previous') }}</button
      ><button
        class="btn-secondary"
        :disabled="!hasMore || loading"
        @click="changePage(50)"
      >
        {{ $t('incidents.next') }}
      </button>
    </div>
    <LegacyIncidentHistory v-if="!system && view === 'history'" />
    <p v-if="!system && view === 'history'" class="text-xs text-slate-500">
      {{ $t('incidents.retention') }}
    </p>

    </div>
    <IncidentDrawer v-if="selectedId" :key="`${system}:${selectedId}`" :incident-id="selectedId" :system="system" @close="selectedId = null" @updated="load" @delete="remove(selectedId)" />
  </div>
</template>

<script setup lang="ts">
import UiTabs from '../components/UiTabs.vue'
import UiIcon from '../components/UiIcon.vue'
import {
  preferencePayload,
  type IncidentPreference,
  type PreferenceDraft,
} from '../incidentPreferences'
import LegacyIncidentHistory from '../components/LegacyIncidentHistory.vue'
import IncidentDrawer from '../components/IncidentDrawer.vue'
import IncidentRow from '../components/IncidentRow.vue'
import { useIncidentPresentation } from '../composables/useIncidentPresentation'
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import api from '../api'
import { useWsStore } from '../stores/ws'
import { mergeIncident, type Incident } from '../incidents'
import { useConfirm } from '../composables/useConfirm'
const route = useRoute(),
  { t } = useI18n(),
  ws = useWsStore()
const system = computed(() => route.path === '/system-alerts')
const endpoint = computed(
  () => `/teacher/${system.value ? 'system-incidents' : 'incidents'}`,
)
const view = ref<'attention' | 'history'>('attention'),
  items = ref<Incident[]>([]),
  selectedId = ref<string | null>(null)
const loading = ref(false),
  busy = ref(false),
  error = ref(''),
  offset = ref(0),
  hasMore = ref(false)
const filters = ref({
    search: '',
    student_id:
      typeof route.query.student_id === 'string' ? route.query.student_id : '',
    device_id:
      typeof route.query.device_id === 'string' ? route.query.device_id : '',
    severity: '',
    type: '',
    component: '',
    state: '',
    acknowledged: '',
  }),
  from = ref(''),
  to = ref('')
const students = ref<{ id: string; name: string; surname: string }[]>([])
type Catalog = {
  type: string
  audience: string
  configurable: boolean
  severity: string
  warning_after: number
  attention_after: number
  repeat_threshold: number
}
const catalog = ref<Catalog[]>([]),
  settingsOpen = ref(false),
  settingType = ref('vpn_offline')
const configurable = computed(() =>
  catalog.value.filter(
    (c) => c.configurable && c.severity !== 'critical' && c.audience !== 'dev',
  ),
)
const visibleCatalog = computed(() =>
  catalog.value.filter((c) =>
    system.value ? c.audience !== 'teacher' : c.audience !== 'dev',
  ),
)
const preference = ref<PreferenceDraft>({
  visible: true,
  warning_attention: false,
  grace_seconds: 60,
  attention_seconds: 300,
  repeat_threshold: 4,
})
const savedPreference = ref<IncidentPreference>({ visible: true })
let preferenceDefaults: PreferenceDraft = { ...preference.value }
const settingsLoading = ref(false)
const { title } = useIncidentPresentation(system)
let appliedParams: Record<string, unknown> = {}
let generation = 0
function applyFilters() {
  offset.value = 0
  void load()
}
function changePage(delta: number) {
  offset.value = Math.max(0, offset.value + delta)
  void load()
}
async function load() {
  const current = ++generation
  loading.value = true
  error.value = ''
  try {
    const params = {
      ...filters.value,
      view: view.value,
      offset: offset.value,
      limit: 50,
      ...(from.value
        ? { from: new Date(`${from.value}T00:00:00`).toISOString() }
        : {}),
      ...(to.value
        ? { to: new Date(`${to.value}T23:59:59`).toISOString() }
        : {}),
    }
    appliedParams = params
    const res = await api.get(endpoint.value, { params })
    if (current !== generation) return
    items.value = res.data.data.items
    hasMore.value = res.data.data.has_more
  } catch {
    if (current === generation) error.value = t('incidents.error')
  } finally {
    if (current === generation) loading.value = false
  }
}
function open(id: string) { selectedId.value = id }
async function acknowledge(i: Incident) {
  busy.value = true
  try {
    await api.post(`${endpoint.value}/${i.id}/acknowledge`)
    i.acknowledged = true
    items.value = mergeIncident(items.value, i)
  } catch {
    error.value = t('incidents.error')
  } finally {
    busy.value = false
  }
}
const confirm = useConfirm()
// Removes an acknowledged incident from this teacher's list. It comes back
// if the problem happens again.
async function remove(id: string) {
  if (!(await confirm.show(t('incidents.delete_confirm'), t('incidents.delete'), t('btn.cancel')))) return
  busy.value = true
  try {
    await api.delete(`${endpoint.value}/${id}`)
    items.value = items.value.filter((i) => i.id !== id)
    if (selectedId.value === id) selectedId.value = null
  } catch {
    error.value = t('incidents.error')
  } finally {
    busy.value = false
  }
}
async function saveSettings() {
  try {
    await api.put(
      `/teacher/incidents/preferences/${settingType.value}`,
      preferencePayload(
        preference.value,
        savedPreference.value,
        preferenceDefaults,
      ),
    )
    settingsOpen.value = false
    await load()
  } catch {
    error.value = t('incidents.settings_error')
  }
}
let preferenceGeneration = 0
async function loadPreference(type: string) {
  const current = ++preferenceGeneration
  const c = catalog.value.find((c) => c.type === type)
  if (!c) return
  settingsLoading.value = true
  const defaults: PreferenceDraft = {
    visible: true,
    warning_attention: c.attention_after >= 0,
    grace_seconds: c.warning_after,
    attention_seconds: Math.max(0, c.attention_after),
    repeat_threshold: c.repeat_threshold,
  }
  try {
    const saved: IncidentPreference = (
      await api.get(`/teacher/incidents/preferences/${type}`)
    ).data.data
    if (current !== preferenceGeneration) return
    savedPreference.value = saved
    preferenceDefaults = defaults
    preference.value = { ...defaults, ...saved }
    settingsLoading.value = false
  } catch {
    if (current === preferenceGeneration) error.value = t('incidents.error')
  }
}
watch(settingType, loadPreference)
watch(settingsOpen, (opened) => {
  if (opened) void loadPreference(settingType.value)
})
// Re-evaluate only the changed incident against the applied server filters.
async function onIncident(data: unknown) {
  const id = (data as { id?: string })?.id
  if (!id) return
  const current = generation
  try {
    const result = (
      await api.get(endpoint.value, {
        params: { ...appliedParams, id, offset: 0, limit: 1 },
      })
    ).data.data
    if (current !== generation) return
    const i: Incident | undefined = result.items[0]
    if (!i) items.value = items.value.filter((a) => a.id !== id)
    else if (items.value.some((a) => a.id === id))
      items.value = mergeIncident(items.value, i)
    else if (offset.value === 0) items.value = [i, ...items.value].slice(0, 50)
  } catch {
    /* Other-audience events are intentionally inaccessible here. */
  }
}
watch(() => route.query.incident, id => { if (typeof id === 'string') open(id) }, { immediate: true })
ws.on('incident_updated', onIncident)
watch([view, system], () => {
  offset.value = 0
  selectedId.value = null
  void load()
})
watch(
  () => ws.status,
  (status) => {
    if (status === 'connected') void load()
  },
)
onMounted(async () => {
  void load()
  try {
    catalog.value = (
      await api.get('/teacher/incidents/catalog')
    ).data.data.sort((a: Catalog, b: Catalog) =>
      title(a.type).localeCompare(title(b.type)),
    )
    students.value = (await api.get('/teacher/students')).data.data
  } catch {
    error.value = t('incidents.error')
  }
})
onUnmounted(() => {
  generation++
  ws.off('incident_updated', onIncident)
})
const activeAdvancedFilters = computed(() => [filters.value.component, filters.value.state, filters.value.acknowledged, from.value, to.value].filter(Boolean).length)
</script>
