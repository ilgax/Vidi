<template>
  <!-- Android screen time -->
  <section
    class="card order-1 min-w-0 xl:col-span-2"
    :aria-busy="screenTimeLoading || screenTimeRefreshing"
  >
    <div
      class="flex flex-wrap items-center justify-between gap-2 border-b border-slate-100 pb-3 dark:border-slate-800"
    >
      <div class="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1">
        <h2 class="compact-heading">
          {{ $t('device_detail.screen_time.title') }}
        </h2>
        <span
          v-if="screenTime?.snapshot"
          class="text-xs text-slate-400"
          :title="screenTimeSnapshotTitle"
          >{{ screenTimeSnapshotFreshness }}</span
        >
        <span
          v-if="screenTimeRefreshing"
          class="text-xs font-medium text-blue-600 dark:text-blue-400"
          >· {{ $t('device_detail.screen_time.refreshing') }}</span
        >
      </div>
      <button
        v-if="!history"
        type="button"
        class="btn-secondary px-3 py-1.5 text-xs"
        :disabled="requestingScreenTime || !!screenTime?.pending_request"
        @click="requestScreenTimeFromUi"
      >
        {{
          requestingScreenTime
            ? $t('device_detail.screen_time.requesting')
            : $t('device_detail.screen_time.refresh')
        }}
      </button>
    </div>

    <label v-if="history && historySnapshots.length" class="mt-3 block"
      ><span class="field-label">{{ $t('activity.snapshot_day') }}</span
      ><select
        v-model="selectedSnapshot"
        class="input w-full"
        @change="selectHistorySnapshot"
      >
        <option
          v-for="snapshot in historySnapshots"
          :key="snapshot.request_id"
          :value="snapshot.request_id"
        >
          {{
            new Date(
              snapshot.day_start ?? snapshot.captured_at,
            ).toLocaleDateString(undefined, {
              timeZone: snapshot.device_timezone || undefined,
            })
          }}
        </option>
      </select></label
    >
    <div
      v-if="screenTimeRequestFailed"
      class="mt-3 flex flex-wrap items-center justify-between gap-2 rounded-md border border-amber-200 bg-amber-50 px-3 py-2 text-xs text-amber-800 dark:border-amber-800/50 dark:bg-amber-950/20 dark:text-amber-200"
      role="alert"
    >
      <span>{{ $t('device_detail.screen_time.err_request') }}</span>
      <button
        type="button"
        class="btn-secondary px-2.5 py-1 text-xs"
        :disabled="requestingScreenTime"
        @click="requestScreenTimeFromUi"
      >
        {{ $t('device_detail.screen_time.retry') }}
      </button>
    </div>

    <div
      v-if="screenTimeLoading && !screenTime"
      class="mt-3 flex items-center gap-2 rounded-md border border-dashed border-slate-200 px-3 py-3 text-sm text-slate-500 dark:border-slate-700 dark:text-slate-400"
      role="status"
    >
      <span class="skeleton h-2 w-2 rounded-full"></span>
      {{
        requestingScreenTime
          ? $t('device_detail.screen_time.requesting_current')
          : $t('device_detail.screen_time.loading')
      }}
    </div>
    <div v-else class="mt-3 space-y-3">
      <div
        v-if="screenTimeState !== 'idle' && screenTimeState !== 'completed'"
        class="flex flex-wrap items-center gap-x-2 gap-y-1 rounded-md border px-3 py-2 text-sm"
        :class="screenTimeStateClass"
      >
        <span class="font-semibold">{{
          $t(`device_detail.screen_time.states.${screenTimeState}`)
        }}</span>
        <span v-if="screenTime?.pending_request" class="text-xs opacity-75">{{
          $t('device_detail.screen_time.expires', {
            time: fmtDate(screenTime.pending_request.expires_at),
          })
        }}</span>
      </div>

      <div v-if="screenTime?.snapshot" class="space-y-3">
        <div class="flex flex-wrap items-end gap-x-8 gap-y-2">
          <div v-if="!screenTimeChartItems.length">
            <p
              class="text-3xl font-bold tabular-nums text-slate-900 dark:text-white"
            >
              {{ fmtDuration(screenTime.snapshot.total_foreground_ms) }}
            </p>
            <p class="text-xs text-slate-400">
              {{ $t('device_detail.screen_time.total_usage') }}
            </p>
          </div>
          <div>
            <p
              class="text-xl font-semibold tabular-nums text-slate-900 dark:text-white"
            >
              {{ sortedScreenTimeEntries.length }}
            </p>
            <p class="text-xs text-slate-400">
              {{ $t('device_detail.screen_time.apps_used') }}
            </p>
          </div>
          <span
            v-if="screenTime.snapshot.device_timezone"
            class="badge-gray sm:ml-auto"
            >{{ screenTime.snapshot.device_timezone }}</span
          >
        </div>
        <div
          v-if="screenTimeChartItems.length"
          class="grid min-w-0 items-start gap-3 xl:grid-cols-[minmax(0,1.15fr)_minmax(18rem,0.85fr)]"
        >
          <div class="min-w-0">
            <ScreenTimePie
              :items="screenTimeChartItems"
              :labels="screenTimeChartLabels"
              :selected-id="selectedScreenTimeChartId"
              :format-duration="fmtDuration"
              @select="selectScreenTimeChartItem"
            />
            <div
              class="mt-3 flex flex-wrap items-center justify-between gap-2 border-t border-slate-200 pt-2 text-xs dark:border-slate-700"
            >
              <p
                aria-live="polite"
                class="min-w-0 break-words font-medium text-slate-600 dark:text-slate-300"
              >
                <template v-if="selectedScreenTimeChartItem">
                  {{ $t('device_detail.screen_time.analytics.selected') }}:
                  {{ selectedScreenTimeChartItem.label }}
                </template>
                <template v-else>{{
                  $t('device_detail.screen_time.analytics.all_apps')
                }}</template>
              </p>
              <button
                v-if="selectedScreenTimeChartItem"
                type="button"
                class="btn-secondary px-2.5 py-1 text-xs"
                @click="clearScreenTimeChartSelection"
              >
                {{ $t('device_detail.screen_time.analytics.clear') }} ·
                {{ $t('device_detail.screen_time.analytics.all_apps') }}
              </button>
            </div>
          </div>

          <div
            class="max-h-80 min-w-0 overflow-auto rounded-md border border-slate-200 dark:border-slate-800"
          >
            <table class="w-full table-fixed text-left text-sm">
              <thead
                class="sticky top-0 bg-slate-50 text-xs uppercase tracking-wider text-slate-500 dark:bg-slate-800/95 dark:text-slate-400"
              >
                <tr>
                  <th class="px-3 py-2">
                    {{ $t('device_detail.screen_time.app') }}
                  </th>
                  <th class="px-3 py-2 text-right">
                    {{ $t('device_detail.screen_time.foreground') }}
                  </th>
                </tr>
              </thead>
              <tbody class="divide-y divide-slate-100 dark:divide-slate-800/50">
                <tr
                  v-for="entry in visibleScreenTimeEntries"
                  :key="entry.package_name"
                >
                  <td class="px-3 py-2">
                    <p
                      class="truncate font-medium text-slate-800 dark:text-slate-200"
                      :title="screenTimeEntryLabel(entry)"
                    >
                      {{ screenTimeEntryLabel(entry) }}
                    </p>
                    <p
                      v-if="screenTimeEntryLabel(entry) !== entry.package_name"
                      class="truncate text-xs text-slate-400"
                      :title="entry.package_name"
                    >
                      {{ entry.package_name }}
                    </p>
                  </td>
                  <td
                    class="px-3 py-2 text-right font-semibold text-slate-700 dark:text-slate-300"
                  >
                    {{ fmtDuration(entry.foreground_ms) }}
                  </td>
                </tr>
              </tbody>
            </table>
            <p
              v-if="!visibleScreenTimeEntries.length"
              class="p-3 text-sm text-slate-500"
              role="status"
            >
              {{ $t('device_detail.screen_time.analytics.empty') }}
            </p>
          </div>
        </div>
        <p v-else class="text-sm italic text-slate-500 dark:text-slate-400">
          {{ $t('device_detail.screen_time.no_usage') }}
        </p>
      </div>
      <p
        v-else-if="requestingScreenTime"
        class="rounded-md border border-dashed border-slate-200 px-3 py-3 text-sm text-slate-500 dark:border-slate-700 dark:text-slate-400"
      >
        {{ $t('device_detail.screen_time.requesting_current') }}
      </p>
      <p
        v-else-if="!screenTime?.pending_request"
        class="text-sm italic text-slate-500 dark:text-slate-400"
      >
        {{ $t('device_detail.screen_time.empty') }}
      </p>
    </div>
  </section>
</template>
<script setup lang="ts">
import { computed, ref, watch, onMounted, onUnmounted } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../api'
import {acquireRefreshResource, currentResourceKey} from '../composables/useRefreshResource'
import {useDeviceOperations, submitDeviceOperation} from '../composables/useDeviceOperations'
import ScreenTimePie from './charts/ScreenTimePie.vue'
import { useToast } from '../composables/useToast'
import { useWsStore } from '../stores/ws'
import { shouldAutoRequestScreenTime } from '../screenTimeRefresh'
import {
  buildScreenTimeChartItems,
  screenTimeDurationParts,
  screenTimeEntriesForSelection,
  screenTimeEntryLabel,
  sortScreenTimeEntries,
  type ScreenTimeEntry,
} from './charts/screenTimeChartMath'
import {
  formatDeviceDateTime,
  formatRelativeTime,
  type RelativeTimeLabels,
} from '../deviceDetailFormatting'
const props = defineProps<{
  deviceId: string
  history?: { window: string; since?: string; until?: string }
}>()
const id = props.deviceId,
  toast = useToast(),
  wsStore = useWsStore(),
  { t } = useI18n()
const relativeNow = ref(Date.now())
const fmtDate = formatDeviceDateTime
const relativeTimeLabels = computed<RelativeTimeLabels>(() => ({
  justNow: t('device_detail.relative.just_now'),
  minutesAgo: (minutes) => t('device_detail.relative.minutes', { minutes }),
  hoursAgo: (hours) => t('device_detail.relative.hours', { hours }),
  daysAgo: (days) => t('device_detail.relative.days', { days }),
  unavailable: t('device_detail.info.none'),
}))
function fmtRelative(value: string | null | undefined): string {
  return formatRelativeTime(value, relativeNow.value, relativeTimeLabels.value)
}

function timestampTitle(value: string | null | undefined): string | undefined {
  if (!value || !Number.isFinite(new Date(value).getTime())) return undefined
  return formatDeviceDateTime(value)
}

interface ScreenTimeRequest {
  id: string
  status: string
  expires_at: string
  requested_at: string
}
interface ScreenTimeSnapshot {
  day_start?: string
  request_id: string
  captured_at: string
  completed_at?: string | null
  device_timezone?: string
  total_foreground_ms: number
  entries: ScreenTimeEntry[]
}
interface ScreenTimeResult {
  request_id: string
  device_id: string
  status: 'completed' | 'permission_denied' | 'failed' | 'expired'
  failure_code?: string
  completed_at?: string
}
interface ScreenTimeRead {
  pending_request: ScreenTimeRequest | null
  snapshot: ScreenTimeSnapshot | null
  latest_result: ScreenTimeResult | null
  snapshots?: ScreenTimeSnapshot[]
}

const screenTime = ref<ScreenTimeRead | null>(null)
const historySnapshots = ref<ScreenTimeSnapshot[]>([])
const selectedSnapshot = ref('')
function selectHistorySnapshot() {
  screenTime.value = {
    snapshot:
      historySnapshots.value.find(
        (s) => s.request_id === selectedSnapshot.value,
      ) ?? null,
    pending_request: null,
    latest_result: null,
  }
}
const screenTimeLoading = ref(false)
const requestingScreenTime = ref(false)
const screenTimeDelivery = ref<'immediate' | 'pending_reconciliation' | null>(
  null,
)
const screenTimeDisconnected = ref(false)
const screenTimeRequestFailed = ref(false)
const screenTimeAutoRefreshAttempted = ref(false)
const selectedScreenTimeChartId = ref<string | null>(null)
let screenTimeResource: ReturnType<typeof acquireRefreshResource<ScreenTimeRead>> | undefined
let stopScreenSnapshot: (() => void) | undefined
let stopScreenError: (() => void) | undefined
let stopScreenLoading: (() => void) | undefined
const operations = useDeviceOperations(id)
watch(() => operations.snapshot.value?.operations.filter(o => o.kind === 'screen_time').map(o => `${o.operation_id}:${o.version}:${o.state}`).join(','), value => {if (value) screenTimeResource?.refresh()})
let viewDisposed = false
const screenTimeState = computed(() => {
  if (screenTime.value?.pending_request) {
    if (
      screenTimeDisconnected.value ||
      screenTimeDelivery.value === 'pending_reconciliation'
    )
      return 'reconnecting'
    return 'waiting'
  }
  const status = screenTime.value?.latest_result?.status
  if (
    status === 'permission_denied' ||
    status === 'failed' ||
    status === 'expired' ||
    status === 'completed'
  )
    return status
  return 'idle'
})

const screenTimeRefreshing = computed(
  () =>
    requestingScreenTime.value || Boolean(screenTime.value?.pending_request),
)

const screenTimeSnapshotFreshness = computed(() => {
  const snapshot = screenTime.value?.snapshot
  if (!snapshot) return ''
  if (snapshot.completed_at) {
    return t('device_detail.screen_time.updated', {
      time: fmtRelative(snapshot.completed_at),
    })
  }
  return t('device_detail.screen_time.captured', {
    time: formatDeviceDateTime(snapshot.captured_at),
  })
})

const screenTimeSnapshotTitle = computed(() => {
  const snapshot = screenTime.value?.snapshot
  return timestampTitle(snapshot?.completed_at ?? snapshot?.captured_at)
})

const screenTimeStateClass = computed(() => {
  if (screenTimeState.value === 'completed')
    return 'border-emerald-200 bg-emerald-50 text-emerald-700 dark:border-emerald-800/40 dark:bg-emerald-900/10 dark:text-emerald-400'
  if (
    screenTimeState.value === 'waiting' ||
    screenTimeState.value === 'reconnecting'
  )
    return 'border-blue-200 bg-blue-50 text-blue-700 dark:border-blue-800/40 dark:bg-blue-900/10 dark:text-blue-400'
  return 'border-amber-200 bg-amber-50 text-amber-700 dark:border-amber-800/40 dark:bg-amber-900/10 dark:text-amber-400'
})

const sortedScreenTimeEntries = computed(() =>
  sortScreenTimeEntries(screenTime.value?.snapshot?.entries ?? []),
)
const screenTimeChartItems = computed(() => {
  const snapshot = screenTime.value?.snapshot
  if (!snapshot) return []
  return buildScreenTimeChartItems(
    sortedScreenTimeEntries.value,
    snapshot.total_foreground_ms,
    t('device_detail.screen_time.analytics.other_apps'),
  )
})
const screenTimeChartLabels = computed(() => ({
  title: t('device_detail.screen_time.analytics.chart_label'),
  description: t('device_detail.screen_time.analytics.description'),
  empty: t('device_detail.screen_time.analytics.empty'),
  total: t('device_detail.screen_time.title'),
}))
const selectedScreenTimeChartItem = computed(
  () =>
    screenTimeChartItems.value.find(
      (item) => item.id === selectedScreenTimeChartId.value,
    ) ?? null,
)
const visibleScreenTimeEntries = computed(() =>
  screenTimeEntriesForSelection(
    sortedScreenTimeEntries.value,
    screenTimeChartItems.value,
    selectedScreenTimeChartId.value,
  ),
)
const screenTimeSnapshotKey = computed(() => {
  const snapshot = screenTime.value?.snapshot
  return snapshot ? `${snapshot.request_id}:${snapshot.captured_at}` : null
})

watch(screenTimeSnapshotKey, (nextSnapshotKey, previousSnapshotKey) => {
  if (nextSnapshotKey !== previousSnapshotKey)
    selectedScreenTimeChartId.value = null
})

function selectScreenTimeChartItem(id: string): void {
  if (screenTimeChartItems.value.some((item) => item.id === id))
    selectedScreenTimeChartId.value = id
}

function clearScreenTimeChartSelection(): void {
  selectedScreenTimeChartId.value = null
}

function stopScreenTimePolling() {
  stopScreenSnapshot?.(); stopScreenError?.(); stopScreenLoading?.(); screenTimeResource?.release()
}
async function fetchScreenTime(_showError = true): Promise<boolean> {
  if (viewDisposed || document.hidden) return false
  if (!screenTimeResource) {
    const history = props.history ? {...props.history} : undefined
    screenTimeResource = acquireRefreshResource(currentResourceKey('device-screen-time', id, JSON.stringify(history)), {
      async read(signal) {
        const response = await api.get(`/teacher/devices/${id}/screen-time`, history ? {params: history, signal} : {signal})
        const value = response.data?.data as ScreenTimeRead
        if (!value || history && !Array.isArray(value.snapshots) || !history && (!('pending_request' in value) || !('snapshot' in value))) throw new Error('Invalid screen-time snapshot')
        return value
      },
    })
    stopScreenSnapshot = watch(screenTimeResource.snapshot, value => {
      if (props.history) {
        historySnapshots.value = [...(value?.snapshots ?? [])].reverse()
        if (!historySnapshots.value.some(s => s.request_id === selectedSnapshot.value)) selectedSnapshot.value = historySnapshots.value[0]?.request_id ?? ''
        selectHistorySnapshot()
      } else {
        if (value?.snapshot && value.snapshot.request_id !== screenTime.value?.snapshot?.request_id) screenTimeRequestFailed.value = false
        screenTime.value = value
        if (!value?.pending_request) screenTimeDelivery.value = null
      }
    }, {immediate: true})
    stopScreenError = watch(screenTimeResource.error, value => {screenTimeDisconnected.value = Boolean(value)}, {immediate: true})
    stopScreenLoading = watch(screenTimeResource.loading, value => {screenTimeLoading.value = value}, {immediate: true})
  }
  await screenTimeResource.readNow()
  return screenTimeResource.snapshot.value !== null && !screenTimeResource.error.value
}

async function requestScreenTime(
  options: { silent?: boolean } = {},
): Promise<void> {
  if (
    viewDisposed ||
    props.history ||
    requestingScreenTime.value ||
    screenTime.value?.pending_request
  )
    return
  const silent = options.silent ?? false
  requestingScreenTime.value = true
  screenTimeRequestFailed.value = false
  try {
    const response = await submitDeviceOperation(id, 'screen_time',
      `/teacher/devices/${id}/screen-time/requests`,
    )
    screenTimeDelivery.value = response.data.data?.delivery ?? 'pending_reconciliation'
    operations.fenceRead(); operations.observe(60_000)
    screenTimeResource?.fenceRead()
    screenTimeDisconnected.value = false
    if (!silent) {
      toast.add(
        screenTimeDelivery.value === 'immediate'
          ? t('device_detail.screen_time.sent')
          : t('device_detail.screen_time.pending_reconciliation'),
        screenTimeDelivery.value === 'immediate' ? 'success' : 'info',
      )
    }
    const loaded = await fetchScreenTime(false)
    if (!loaded && !screenTime.value?.pending_request)
      screenTimeRequestFailed.value = true
  } catch (error: any) {
    screenTimeRequestFailed.value = true
    if (!silent) toast.add(t('device_detail.screen_time.err_request'))
  } finally {
    requestingScreenTime.value = false
  }
}

function requestScreenTimeFromUi(): void {
  void requestScreenTime()
}

async function maybeAutoRefreshScreenTime(): Promise<void> {
  if (props.history || viewDisposed) return
  const snapshotServerObservedAt =
    screenTime.value?.snapshot?.completed_at ?? null
  if (
    !shouldAutoRequestScreenTime(
      snapshotServerObservedAt,
      Boolean(screenTime.value?.pending_request),
      screenTimeAutoRefreshAttempted.value,
    )
  )
    return

  screenTimeAutoRefreshAttempted.value = true
  await requestScreenTime({ silent: true })
}

function fmtDuration(milliseconds: number): string {
  const { hours, minutes, lessThanMinute } =
    screenTimeDurationParts(milliseconds)
  if (lessThanMinute)
    return t('device_detail.screen_time.duration_less_than_minute')
  if (hours > 0)
    return t('device_detail.screen_time.duration_hours', { hours, minutes })
  return t('device_detail.screen_time.duration_minutes', { minutes })
}

function handleWsScreenTime(data: unknown) {
  const result = data as { device_id?: string }
  if (result.device_id === id) void fetchScreenTime(false)
}

onMounted(async () => {
  await fetchScreenTime(false)
  if (!viewDisposed) void maybeAutoRefreshScreenTime()
})
wsStore.on('screen_time_result', handleWsScreenTime, {device: id})
const clock = setInterval(() => {
  relativeNow.value = Date.now()
}, 60000)
onUnmounted(() => {
  viewDisposed = true
  stopScreenTimePolling()
  clearInterval(clock)
  wsStore.off('screen_time_result', handleWsScreenTime)
})
</script>
