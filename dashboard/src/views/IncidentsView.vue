<template>
  <div class="incidents-page space-y-6">
    <header class="flex flex-wrap items-start justify-between gap-3">
      <div>
        <p class="eyebrow">{{ $t('console.monitor_and_respond') }}</p>
        <h2 class="page-title">
          {{ $t(system ? 'incidents.system' : 'incidents.title') }}
        </h2>
        <p class="text-sm text-slate-500 mt-1">
          {{ $t(system ? 'incidents.system_intro' : 'incidents.intro') }}
        </p>
      </div>
      <button
        v-if="!system"
        class="btn-secondary"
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

    <div
      class="section-tabs"
      role="tablist"
    >
      <button
        v-for="tab in ['attention', 'history'] as const"
        :key="tab"
        role="tab"
        :aria-selected="view === tab"
        class="px-4 py-3 text-sm font-semibold border-b-2"
        :class="
          view === tab
            ? 'border-blue-600 text-blue-600'
            : 'border-transparent text-slate-500'
        "
        @click="view = tab"
      >
        {{
          $t(
            system
              ? tab === 'attention'
                ? 'incidents.active'
                : 'incidents.history'
              : tab === 'attention'
                ? 'incidents.attention'
                : 'incidents.activity',
          )
        }}
      </button>
    </div>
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
    <div class="incident-list">
      <article
        v-for="i in items"
        :key="i.id"
        class="incident-row"
        :class="
          i.severity === 'critical'
            ? 'border-l-rose-500'
            : i.severity === 'warning'
              ? 'border-l-amber-400'
              : 'border-l-blue-400'
        "
      >
        <div class="flex flex-wrap justify-between gap-3">
          <div class="space-y-2">
            <div class="flex flex-wrap items-center gap-2 text-xs">
              <span
                :class="
                  i.severity === 'critical'
                    ? 'badge-red'
                    : i.severity === 'warning'
                      ? 'badge-yellow'
                      : 'badge-blue'
                "
                >{{ $t(`incidents.${i.severity}`) }}</span
              ><span>{{ $t(`incidents.${i.state}`) }}</span
              ><span v-if="i.acknowledged"
                >· {{ $t('incidents.acknowledged') }}</span
              ><span v-if="i.suppressed"
                >· {{ $t('incidents.suppressed') }}</span
              >
            </div>
            <h3 class="text-base font-semibold text-slate-900 dark:text-white">
              {{ title(i.type, !!i.interval, i.app_compliance?.display_name) }}
              <span v-if="system && i.type === 'runner_disk_pressure'"> · {{ i.details?.runner_name }}</span>
            </h3>
            <p class="font-medium text-sm">
              <RouterLink
                v-if="i.student_id"
                :to="`/students/${i.student_id}`"
                class="text-blue-600"
                >{{ i.student_name }}</RouterLink
              ><span v-if="i.device_name"> · {{ i.device_name }}</span
              ><span v-if="system">{{ i.component }}</span>
            </p>
            <p class="text-sm text-slate-600 dark:text-slate-300">
              {{ description(i.type, !!i.interval, i.app_compliance?.display_name) }}
            </p>
            <p v-if="i.affected_count" class="text-sm font-medium">
              {{ $t('incidents.affected', { count: i.affected_count }) }}
            </p>
            <p v-if="system" class="text-sm">
              {{
                $t(i.impacted ? 'incidents.impacted' : 'incidents.not_impacted')
              }}
            </p>
            <p
              v-if="!system && i.state !== 'resolved'"
              class="text-sm text-slate-600 dark:text-slate-300"
            >
              <strong>{{ $t('incidents.action') }}</strong> {{ action(i.type) }}
            </p>
            <div class="flex gap-4 text-xs text-slate-500">
              <span
                >{{ $t('incidents.since') }} {{ formatDate(i.first_seen_at) }} ·
                {{ age(i.first_seen_at) }}</span
              ><span v-if="i.occurrence_count > 1">{{
                $t('incidents.occurrences', { count: i.occurrence_count })
              }}</span>
            </div>
          </div>
          <div class="flex flex-wrap items-start gap-2">
            <VpnRecoveryPanel v-if="!system && i.device_id && i.state !== 'resolved' && ['vpn_offline', 'vpn_repeated_interruptions', 'vpn_consent_required'].includes(i.type)" :device-id="i.device_id" compact />
            <button
              v-if="!i.acknowledged"
              class="btn-secondary"
              :disabled="busy"
              @click="acknowledge(i)"
            >
              {{ $t('incidents.acknowledge') }}
            </button>
            <button class="btn-secondary" @click="open(i.id)">
              {{ $t('incidents.details') }}
            </button>
          </div>
        </div>
      </article>
    </div>
    <div class="flex justify-between">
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

    <div
      v-if="detail"
      class="fixed inset-0 z-50 bg-slate-950/40 flex justify-end"
      @click.self="detail = null"
    >
      <section
        ref="dialogPanel"
        tabindex="-1"
        @keydown.tab="trapFocus"
        role="dialog"
        aria-modal="true"
        :aria-label="title(detail.incident.type, !!detail.incident.interval, detail.incident.app_compliance?.display_name)"
        class="bg-white dark:bg-slate-900 w-full max-w-2xl overflow-y-auto p-6 space-y-5 shadow-xl"
        @keydown.esc="detail = null"
      >
        <div class="flex justify-between items-start gap-3">
          <h3 class="text-xl font-semibold">
            {{ title(detail.incident.type, !!detail.incident.interval, detail.incident.app_compliance?.display_name) }}
          </h3>
          <button class="btn-secondary" @click="detail = null">
            {{ $t('incidents.close') }}
          </button>
        </div>
        <p>
          {{ description(detail.incident.type, !!detail.incident.interval, detail.incident.app_compliance?.display_name) }}
        </p>
        <div v-if="detail.incident.app_compliance" class="space-y-2 text-sm">
          <p>{{ detail.incident.app_compliance.bundle_id }}</p>
          <p v-if="detail.incident.app_compliance.resolution_reason">{{ $t('compliance.reasons.' + detail.incident.app_compliance.resolution_reason) }}</p>
          <RouterLink v-if="detail.incident.device_id" class="text-blue-600" :to="'/devices/' + detail.incident.device_id + '#app-compliance'">{{ $t('compliance.title') }}</RouterLink>
        </div>
        <dl class="grid grid-cols-2 gap-3 text-sm">
          <div>
            <dt class="text-slate-500">{{ $t('incidents.state') }}</dt>
            <dd>
              {{ $t(`incidents.${detail.incident.state}`) }} ·
              {{ $t(`incidents.${detail.incident.severity}`) }}
            </dd>
          </div>
          <div>
            <dt class="text-slate-500">
              {{ $t('incidents.acknowledgement') }}
            </dt>
            <dd>
              {{
                $t(
                  detail.incident.acknowledged
                    ? 'incidents.acknowledged'
                    : 'incidents.unacknowledged',
                )
              }}
            </dd>
          </div>
          <div>
            <dt class="text-slate-500">{{ $t('incidents.since') }}</dt>
            <dd>{{ formatDate(detail.incident.first_seen_at) }}</dd>
          </div>
          <div>
            <dt class="text-slate-500">{{ $t('incidents.last_seen') }}</dt>
            <dd>{{ formatDate(detail.incident.last_seen_at) }}</dd>
          </div>
          <div v-if="system">
            <dt>{{ $t('incidents.recoveries') }}</dt>
            <dd>{{ detail.incident.recovery_count }}</dd>
          </div>
        </dl>
        <dl
          v-if="detail.incident.interval"
          class="grid grid-cols-2 gap-3 text-sm"
        >
          <div>
            <dt>{{ $t('incidents.interval_start') }}</dt>
            <dd>{{ formatDate(detail.incident.interval.background_at) }}</dd>
          </div>
          <div>
            <dt>{{ $t('incidents.interval_end') }}</dt>
            <dd>{{ formatDate(detail.incident.interval.returned_at) }}</dd>
          </div>
          <div v-if="detail.incident.interval.duration_ms !== null">
            <dt>{{ $t('incidents.interval_duration') }}</dt>
            <dd>
              {{
                $t('incidents.seconds', {
                  count: Math.round(
                    detail.incident.interval.duration_ms / 1000,
                  ),
                })
              }}
            </dd>
          </div>
          <div>
            <dt>{{ $t('incidents.observed') }}</dt>
            <dd>{{ formatDate(detail.incident.interval.observed_at) }}</dd>
          </div>
        </dl>
        <p
          v-if="
            detail.incident.healthy_since &&
            detail.incident.state !== 'resolved'
          "
          class="text-emerald-600"
        >
          {{ $t('incidents.stability') }}
        </p>
        <button
          v-if="!detail.incident.acknowledged"
          class="btn-primary"
          :disabled="busy"
          @click="acknowledge(detail.incident)"
        >
          {{ $t('incidents.acknowledge') }}
        </button>
        <section
          v-if="!system && detail.incident.student_id"
          class="border border-slate-200 dark:border-slate-700 rounded-lg p-4 space-y-3"
        >
          <h4 class="font-medium">{{ $t('incidents.mute') }}</h4>
          <p class="text-sm text-slate-500">{{ $t('incidents.mute_hint') }}</p>
          <select
            v-model="mutePreset"
            class="input"
            :aria-label="$t('incidents.mute')"
          >
            <option value="30">
              {{ $t('incidents.minutes', { count: 30 }) }}
            </option>
            <option value="60">
              {{ $t('incidents.hours', { count: 1 }) }}
            </option>
            <option value="120">
              {{ $t('incidents.hours', { count: 2 }) }}
            </option>
            <option value="monitoring">
              {{ $t('incidents.until_monitoring') }}
            </option>
            <option value="custom">{{ $t('incidents.custom') }}</option>
          </select>
          <input
            v-if="mutePreset === 'custom'"
            v-model="muteCustom"
            type="datetime-local"
            class="input"
            :aria-label="$t('incidents.custom')"
          />
          <div class="flex gap-2">
            <button class="btn-secondary" @click="mute(false)">
              {{ $t('incidents.mute') }}</button
            ><button class="btn-secondary" @click="mute(true)">
              {{ $t('incidents.unmute') }}
            </button>
          </div>
        </section>
        <section v-if="detail.affected.length">
          <h4 class="font-semibold mb-2">
            {{
              $t('incidents.affected', {
                count: detail.incident.affected_count,
              })
            }}
          </h4>
          <ul class="space-y-2 text-sm">
            <li v-for="a in detail.affected" :key="a.device_id">
              <RouterLink
                class="text-blue-600"
                :to="`/students/${a.student_id}`"
                >{{ a.student_name }}</RouterLink
              >
              · {{ a.device_name }} ·
              {{
                $t(a.recovered_at ? 'incidents.resolved' : 'incidents.active')
              }}
            </li>
          </ul>
          <button
            v-if="detail.has_more_affected"
            class="btn-secondary mt-3"
            @click="moreAffected"
          >
            {{ $t('incidents.next') }}
          </button>
        </section>
        <section>
          <h4 class="font-semibold mb-3">{{ $t('incidents.timeline') }}</h4>
          <ol
            class="border-l border-slate-200 dark:border-slate-700 ml-2 space-y-4"
          >
            <li v-for="e in detail.events" :key="e.id" class="pl-4">
              <time class="text-xs text-slate-500">{{
                formatDate(e.occurred_at)
              }}</time>
              <p class="text-sm">
                {{ $t(`incidents.events.${e.kind}`)
                }}<span
                  v-if="e.kind === 'severity_changed' && e.details.severity"
                >
                  · {{ $t(`incidents.${e.details.severity}`) }}</span
                >
              </p>
            </li>
          </ol>
          <button
            v-if="detail.has_more_events"
            class="btn-secondary mt-3"
            @click="moreEvents"
          >
            {{ $t('incidents.more') }}
          </button>
        </section>
        <RunnerDiskEvidence
          v-if="system && detail.incident.type === 'runner_disk_pressure'"
          :incident="detail.incident"
        />
        <details v-if="system">
          <summary class="cursor-pointer font-semibold">
            {{ $t('incidents.diagnostics') }}
          </summary>
          <pre
            class="text-xs whitespace-pre-wrap break-all rounded bg-slate-100 dark:bg-slate-800 p-3 mt-3"
            >{{ JSON.stringify(detail.incident.details, null, 2) }}</pre
          >
          <p v-if="detail.incident.root_id">
            {{ $t('incidents.root') }}: {{ detail.incident.root_id }}
          </p>
        </details>
      </section>
    </div>
  </div>
</template>

<script setup lang="ts">
import UiIcon from '../components/UiIcon.vue'
import {
  preferencePayload,
  type IncidentPreference,
  type PreferenceDraft,
} from '../incidentPreferences'
import LegacyIncidentHistory from '../components/LegacyIncidentHistory.vue'
import RunnerDiskEvidence from '../components/RunnerDiskEvidence.vue'
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import api from '../api'
import { useWsStore } from '../stores/ws'
import { mergeIncident, type Incident, type IncidentDetail } from '../incidents'
import VpnRecoveryPanel from '../components/VpnRecoveryPanel.vue'
const route = useRoute(),
  { t, te } = useI18n(),
  ws = useWsStore()
const system = computed(() => route.path === '/system-alerts')
const endpoint = computed(
  () => `/teacher/${system.value ? 'system-incidents' : 'incidents'}`,
)
const view = ref<'attention' | 'history'>('attention'),
  items = ref<Incident[]>([]),
  detail = ref<IncidentDetail | null>(null)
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
const mutePreset = ref('30'),
  muteCustom = ref('')
function title(type: string, historical = false, app?: string) {
  if (app && type === 'ios_restricted_app_installed') return t('compliance.incident_title', { app })
  if (historical && type === 'android_user_switch')
    return t('incidents.switch_history_title')
  const key = `incidents.types.${type}.${system.value ? 'dev_title' : 'title'}`
  return te(key) ? t(key) : t(`incidents.types.${type}.title`)
}
function description(type: string, historical = false, app?: string) {
  if (app && type === 'ios_restricted_app_installed') return t('compliance.incident_description', { app })
  if (historical && type === 'android_user_switch')
    return t('incidents.switch_history_description')
  return t(
    `incidents.types.${type}.${system.value ? 'dev_description' : 'description'}`,
  )
}
function action(type: string) {
  return t(`incidents.types.${type}.action`)
}
function formatDate(iso: string) {
  return new Date(iso).toLocaleString()
}
function age(iso: string) {
  const minutes = Math.max(
    0,
    Math.floor((Date.now() - new Date(iso).getTime()) / 60000),
  )
  return minutes < 60
    ? t('incidents.minutes', { count: minutes })
    : t('incidents.hours', { count: Math.floor(minutes / 60) })
}
const dialogPanel = ref<HTMLElement | null>(null)
let previousFocus: HTMLElement | null = null
let previousOverflow = ''
watch(
  () => !!detail.value,
  async (opened) => {
    if (opened) {
      previousFocus = document.activeElement as HTMLElement
      previousOverflow = document.body.style.overflow
      document.body.style.overflow = 'hidden'
      await nextTick()
      dialogPanel.value?.focus()
    } else {
      document.body.style.overflow = previousOverflow
      previousFocus?.focus()
    }
  },
)
function trapFocus(event: KeyboardEvent) {
  const nodes = dialogPanel.value?.querySelectorAll<HTMLElement>(
    'button:not(:disabled),a[href],input,select,summary,[tabindex="0"]',
  )
  if (!nodes?.length) {
    event.preventDefault()
    return
  }
  const first = nodes[0]!,
    last = nodes[nodes.length - 1]!
  if (
    event.shiftKey &&
    (document.activeElement === first ||
      document.activeElement === dialogPanel.value)
  ) {
    event.preventDefault()
    last.focus()
  } else if (!event.shiftKey && document.activeElement === last) {
    event.preventDefault()
    first.focus()
  }
}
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
async function open(id: string) {
  try {
    detail.value = (await api.get(`${endpoint.value}/${id}`)).data.data
  } catch {
    error.value = t('incidents.error')
  }
}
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
async function moreAffected() {
  if (!detail.value) return
  try {
    const data = (
      await api.get(`${endpoint.value}/${detail.value.incident.id}`, {
        params: { affected_offset: detail.value.affected.length },
      })
    ).data.data
    detail.value.affected.push(...data.affected)
    detail.value.has_more_affected = data.has_more_affected
  } catch {
    error.value = t('incidents.error')
  }
}
async function moreEvents() {
  if (!detail.value) return
  try {
    const res = await api.get(`${endpoint.value}/${detail.value.incident.id}`, {
      params: { after: detail.value.events.at(-1)?.id },
    })
    detail.value.events.push(...res.data.data.events)
    detail.value.has_more_events = res.data.data.has_more_events
  } catch {
    error.value = t('incidents.error')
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
async function mute(remove: boolean) {
  const student = detail.value?.incident.student_id
  if (!student) return
  try {
    if (remove) await api.delete(`/teacher/incidents/mutes/${student}`)
    else {
      const until =
        mutePreset.value === 'custom'
          ? new Date(muteCustom.value)
          : new Date(Date.now() + Number(mutePreset.value) * 60000)
      await api.put(
        `/teacher/incidents/mutes/${student}`,
        mutePreset.value === 'monitoring'
          ? { until_monitoring: true }
          : { until: until.toISOString() },
      )
    }
    await load()
  } catch {
    error.value = t('incidents.mute_error')
  }
}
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
    if (detail.value?.incident.id === id) await open(id)
  } catch {
    /* Other-audience events are intentionally inaccessible here. */
  }
}
ws.on('incident_updated', onIncident)
watch([view, system], () => {
  offset.value = 0
  detail.value = null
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
  if (typeof route.query.incident === 'string') void open(route.query.incident)
})
onUnmounted(() => {
  if (detail.value) document.body.style.overflow = previousOverflow
  generation++
  ws.off('incident_updated', onIncident)
})
const activeAdvancedFilters = computed(() => [filters.value.component, filters.value.state, filters.value.acknowledged, from.value, to.value].filter(Boolean).length)
</script>
