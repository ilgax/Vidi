<template>
  <UiDialog drawer :label="detail ? title(detail.incident.type, !!detail.incident.interval, detail.incident.app_compliance?.display_name) : $t('incidents.details')" @close="$emit('close')">
    <div class="drawer-heading"><p class="eyebrow">{{ $t(system ? 'incidents.system' : 'incidents.title') }}</p><button class="icon-button" :aria-label="$t('incidents.close')" @click="$emit('close')"><UiIcon name="close" /></button></div>
    <p v-if="error" role="alert" class="text-rose-600">{{ error }}</p>
    <p v-if="!detail && !error" role="status">{{ $t('incidents.loading') }}</p>
    <template v-if="detail">
      <header class="drawer-problem">
        <h2>{{ title(detail.incident.type, !!detail.incident.interval, detail.incident.app_compliance?.display_name) }}</h2>
        <p class="drawer-identity"><RouterLink v-if="detail.incident.student_id" :to="'/students/' + detail.incident.student_id" @click="$emit('close')">{{ detail.incident.student_name }}</RouterLink><span>{{ detail.incident.device_name || detail.incident.component }}</span></p>
        <div class="flex flex-wrap items-center gap-2"><span :class="detail.incident.severity === 'critical' ? 'badge-red' : detail.incident.severity === 'warning' ? 'badge-yellow' : 'badge-blue'">{{ $t('incidents.' + detail.incident.severity) }}</span><span>{{ $t('incidents.' + detail.incident.state) }}</span><span v-if="detail.incident.acknowledged" class="text-slate-500">{{ $t('incidents.acknowledged') }}</span><span v-if="detail.incident.suppressed" class="text-slate-500">{{ $t('incidents.suppressed') }}</span></div>
        <p class="text-sm text-slate-500">{{ description(detail.incident.type, !!detail.incident.interval, detail.incident.app_compliance?.display_name) }}</p>
        <div class="drawer-actions">
          <RouterLink v-if="detail.incident.access_request_id" class="btn-primary" :to="{ path: '/blocks', query: { tab: 'requests', request: detail.incident.access_request_id } }">{{ $t('access.title') }}</RouterLink>
          <VpnRecoveryPanel v-if="!system && canRecover(detail.incident)" :device-id="detail.incident.device_id!" compact prominent />
          <DnsRetryPanel v-if="!system && canRetryDns(detail.incident)" :device-id="detail.incident.device_id!" :degraded="true" compact prominent />
          <button v-if="!detail.incident.acknowledged" class="btn-secondary" :disabled="busy" @click="acknowledge">{{ $t('incidents.acknowledge') }}</button>
          <button v-else class="btn-secondary" :disabled="busy" @click="$emit('delete')">{{ $t('incidents.delete') }}</button>
        </div>
      </header>
      <div v-if="!system && detail.incident.state !== 'resolved'" class="remediation-guidance"><h3>{{ $t('incidents.action') }}</h3><p>{{ action(detail.incident.type) }}</p></div>
      <dl class="drawer-metadata"><div><dt>{{ $t('incidents.since') }}</dt><dd><time :datetime="detail.incident.first_seen_at">{{ formatDate(detail.incident.first_seen_at) }}</time></dd></div><div><dt>{{ $t('incidents.last_seen') }}</dt><dd><time :datetime="detail.incident.last_seen_at">{{ formatDate(detail.incident.last_seen_at) }}</time></dd></div><div v-if="detail.incident.occurrence_count > 1"><dd>{{ $t('incidents.occurrences', { count: detail.incident.occurrence_count }) }}</dd></div><div v-if="system"><dt>{{ $t('incidents.recoveries') }}</dt><dd>{{ detail.incident.recovery_count }}</dd></div><div v-if="system"><dd>{{ $t(detail.incident.impacted ? 'incidents.impacted' : 'incidents.not_impacted') }}</dd></div></dl>
        <div v-if="detail.incident.app_compliance" class="space-y-2 text-sm">
          <p>{{ detail.incident.app_compliance.bundle_id }}</p>
          <IOSAppRemediationStatus v-if="detail.incident.app_compliance.remediation" :remediation="detail.incident.app_compliance.remediation" :device-id="detail.incident.device_id" @retried="load" />
          <p v-if="detail.incident.app_compliance.resolution_reason">{{ $t('compliance.reasons.' + detail.incident.app_compliance.resolution_reason) }}</p>
          <RouterLink v-if="detail.incident.device_id" class="text-brand-600 dark:text-brand-300" :to="'/devices/' + detail.incident.device_id + '#app-compliance'">{{ $t('compliance.title') }}</RouterLink>
        </div>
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
                class="text-brand-600 dark:text-brand-300"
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
        <RunnerMaintenanceMissingEvidence
          v-if="system && detail.incident.type === 'runner_maintenance_missing'"
          :incident="detail.incident"
        />
        <BackgroundWorkEvidence
          v-if="system && ['job_backlog', 'recovery_worker_failure'].includes(detail.incident.type)"
          :incident="detail.incident"
        />
        <OperationsHealthEvidence
          v-if="system && ['host_capacity_pressure', 'host_service_failed', 'host_timer_failed', 'host_worker_stale', 'operations_health_unavailable'].includes(detail.incident.type)"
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
        <details
          v-if="!system && detail.incident.student_id"
          class="alert-controls space-y-3"
        >
          <summary>{{ $t('refinement.alert_controls') }}</summary>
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
        </details>
    </template>
  </UiDialog>
</template>
<script setup lang="ts">
import IOSAppRemediationStatus from './IOSAppRemediationStatus.vue'
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../api'
import { useWsStore } from '../stores/ws'
import type { IncidentDetail } from '../incidents'
import { canRecover, canRetryDns } from '../incidentPresentation'
import { useIncidentPresentation } from '../composables/useIncidentPresentation'
import UiDialog from './UiDialog.vue'
import UiIcon from './UiIcon.vue'
import RunnerDiskEvidence from './RunnerDiskEvidence.vue'
import RunnerMaintenanceMissingEvidence from './RunnerMaintenanceMissingEvidence.vue'
import BackgroundWorkEvidence from './BackgroundWorkEvidence.vue'
import OperationsHealthEvidence from './OperationsHealthEvidence.vue'
import VpnRecoveryPanel from './VpnRecoveryPanel.vue'
import DnsRetryPanel from './DnsRetryPanel.vue'
const props = defineProps<{ incidentId: string; system?: boolean }>()
const emit = defineEmits<{ close: []; updated: []; delete: [] }>()
const { t } = useI18n(), ws = useWsStore()
const system = computed(() => !!props.system)
const endpoint = computed(() => `/teacher/${system.value ? 'system-incidents' : 'incidents'}`)
const { title, description, action, formatDate } = useIncidentPresentation(system)
const detail = ref<IncidentDetail | null>(null), error = ref(''), busy = ref(false)
const mutePreset = ref('30'), muteCustom = ref('')
let disposed = false, generation = 0
async function load() {
  const current = ++generation
  try {
    const data = (await api.get(`${endpoint.value}/${props.incidentId}`)).data.data
    if (!disposed && current === generation) { detail.value = data; error.value = '' }
  } catch { if (!disposed && current === generation) error.value = t('incidents.error') }
}
async function acknowledge() {
  if (!detail.value || busy.value) return
  busy.value = true
  try {
    await api.post(`${endpoint.value}/${props.incidentId}/acknowledge`)
    if (!disposed) { detail.value.incident.acknowledged = true; emit('updated') }
  } catch { error.value = t('incidents.error') }
  finally { busy.value = false }
}
async function moreAffected() {
  if (!detail.value) return
  try {
    const data = (
      await api.get(`${endpoint.value}/${detail.value.incident.id}`, {
        params: { affected_offset: detail.value.affected.length },
      })
    ).data.data
    if (disposed || !detail.value) return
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
    if (disposed || !detail.value) return
    detail.value.events.push(...res.data.data.events)
    detail.value.has_more_events = res.data.data.has_more_events
  } catch {
    error.value = t('incidents.error')
  }
}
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
    emit('updated')
    await load()
  } catch {
    error.value = t('incidents.mute_error')
  }
}

function onIncident(data: unknown) { if ((data as { id?: string })?.id === props.incidentId) void load() }
ws.on('incident_updated', onIncident)
onMounted(load)
onUnmounted(() => { disposed = true; generation++; ws.off('incident_updated', onIncident) })
</script>
