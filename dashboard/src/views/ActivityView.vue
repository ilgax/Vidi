<template>
  <div class="space-y-6">
    <header>
      <h1 class="page-title">{{ t('activity.title') }}</h1>
    </header>
    <UiTabs
      id="activity-tabs"
      v-model="section"
      :tabs="tabs"
      :label="t('activity.title')"
      class="activity-tabs"
    />
    <section
      class="card grid grid-cols-1 items-end gap-3 sm:grid-cols-2 xl:grid-cols-5"
      :aria-label="$t('activity.filters')"
    >
      <label
        ><span class="field-label">{{ t('activity.group') }}</span
        ><select
          class="input w-full"
          :value="groupId"
          @change="setScope('group_id', $event)"
        >
          <option value="">{{ t('activity.all_students') }}</option>
          <option v-for="group in groups" :key="group.id" :value="group.id">
            {{ group.name }}
          </option>
        </select></label
      >
      <label
        ><span class="field-label">{{ t('activity.student') }}</span
        ><select
          class="input w-full"
          :value="studentId"
          @change="setScope('student_id', $event)"
        >
          <option value="">{{ t('activity.all_students') }}</option>
          <option
            v-for="student in availableStudents"
            :key="student.id"
            :value="student.id"
          >
            {{ [student.name, student.surname].filter(Boolean).join(' ') }}
          </option>
        </select></label
      >
      <label
        ><span class="field-label">{{ t('activity.device') }}</span
        ><select
          class="input w-full"
          :value="scopedDeviceId"
          @change="setScope('device_id', $event)"
        >
          <option value="">{{ t('activity.all_devices') }}</option>
          <option
            v-for="device in availableDevices"
            :key="device.id"
            :value="device.id"
          >
            {{ deviceDisplayName(device) }}
          </option>
        </select></label
      >
      <label
        ><span class="field-label">{{ t('activity.from') }}</span
        ><input
          class="input w-full"
          type="date"
          :value="fromDate"
          @change="setDate('from', $event)"
      /></label>
      <label
        ><span class="field-label">{{ t('activity.to') }}</span
        ><input
          class="input w-full"
          type="date"
          :value="toDate"
          @change="setDate('to', $event)"
      /></label>
      <div class="flex flex-wrap gap-2 sm:col-span-2 xl:col-span-5">
        <button
          v-for="window in ['today', '7d', '30d']"
          :key="window"
          class="btn-secondary text-xs"
          :aria-pressed="queryValue(route.query.window) === window"
          @click="setWindow(window)"
        >
          {{ t('activity.ranges.' + window) }}</button
        ><button class="text-action text-xs" @click="clearScope">
          {{ t('activity.clear') }}</button
        ><button class="text-action ml-auto text-xs" @click="refreshKey++">
          {{ t('btn.refresh') }}
        </button>
      </div>
    </section>
    <p v-if="referenceError" role="alert" class="card">
      {{ t('activity.scope_error') }}
      <button class="text-action" @click="loadReferences">
        {{ t('btn.refresh') }}
      </button>
    </p>
    <p v-if="!validRange" role="alert" class="card">
      {{ t('activity.invalid_range') }}
    </p>
    <div
      v-else
      id="activity-tabs-panel"
      role="tabpanel"
      :aria-labelledby="'activity-tabs-' + section"
      tabindex="0"
      class="space-y-4"
    >
      <template v-if="section === 'screen-time'">
        <StudentScreenTimeCard
          :key="scopeKey"
          :window="screenWindow"
          :scope="screenScope"
          :custom-range-label="
            route.query.from || route.query.to
              ? `${fromDate} – ${toDate}`
              : undefined
          "
        />
        <DeviceScreenTimePanel
          v-if="selectedDevice?.platform === 'android'"
          :key="scopeKey"
          :device-id="scopedDeviceId"
          :history="
            queryValue(route.query.window) === 'today' &&
            !route.query.from &&
            !route.query.to
              ? undefined
              : {
                  window: screenWindow,
                  since: screenScope.since,
                  until: screenScope.until,
                }
          "
        />
      </template>
      <MediaActivityPanel
        v-else-if="section === 'media'"
        :key="scopeKey"
        global-scope
        :group-id="groupId || undefined"
        :student-id="studentId || undefined"
        :device-id="scopedDeviceId || undefined"
        :since="range.since"
        :until="range.until"
        :device-students="deviceStudents"
      />
      <template v-else>
        <p v-if="section === 'network'" class="text-sm text-slate-500">
          {{ t('activity.network_notice') }}
        </p>
        <BrowsingActivityPanel
          v-if="section === 'network'"
          :key="scopeKey"
          global-scope
          :group-id="groupId || undefined"
          :student-id="studentId || undefined"
          :device-id="deviceId || undefined"
          :since="range.since"
          :until="range.until"
        />
        <section class="card">
          <p v-if="loading" role="status" class="py-5 text-sm">
            {{ t('activity.loading') }}
          </p>
          <p v-else-if="error" role="alert" class="py-5 text-sm">
            {{ t('activity.error') }}
            <button class="text-action" @click="reload">
              {{ t('btn.refresh') }}
            </button>
          </p>
          <template v-else
            ><ActivityFeed :items="items" />
            <div class="mt-3 flex flex-wrap justify-between gap-3">
              <button
                class="btn-secondary"
                :disabled="pageIndex === 0"
                @click="previous"
              >
                {{ t('activity.previous') }}</button
              ><span class="text-sm text-slate-500">{{
                t('activity.page', { page: pageIndex + 1 })
              }}</span
              ><button
                class="btn-secondary"
                :disabled="!nextCursor"
                @click="next"
              >
                {{ t('activity.next') }}
              </button>
            </div></template
          >
        </section>
        <DeviceUserSwitchActivity
          v-if="
            section === 'overview' && selectedDevice?.platform === 'android'
          "
          :key="scopeKey"
          :device-id="deviceId"
          :since="range.since"
          :until="range.until"
        />
        <ActivityNetworkSummary
          v-if="section === 'network'"
          :key="scopeKey"
          :scope="requestScope"
        />
      </template>
    </div>
  </div>
</template>
<script setup lang="ts">
import { computed, ref, watch, onMounted, onUnmounted } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import api from '../api'
import {
  activitySections,
  queryValue,
  type ActivityEvent,
} from '../activityNavigation'
import type { Device } from '../teacherDevice'
import { deviceDisplayName } from '../deviceDisplay'
import UiTabs from '../components/UiTabs.vue'
import ActivityFeed from '../components/ActivityFeed.vue'
import MediaActivityPanel from '../components/MediaActivityPanel.vue'
import BrowsingActivityPanel from '../components/BrowsingActivityPanel.vue'
import StudentScreenTimeCard from '../components/StudentScreenTimeCard.vue'
import DeviceScreenTimePanel from '../components/DeviceScreenTimePanel.vue'
import DeviceUserSwitchActivity from '../components/DeviceUserSwitchActivity.vue'
import ActivityNetworkSummary from '../components/ActivityNetworkSummary.vue'
const route = useRoute(),
  router = useRouter(),
  { t } = useI18n()
const devices = ref<Device[]>([]),
  students = ref<{ id: string; name: string; surname: string }[]>([]),
  groups = ref<{ id: string; name: string; member_ids: string[] }[]>([]),
  referenceError = ref(false)
const section = computed({
  get: () =>
    activitySections.includes(route.params.section as any)
      ? String(route.params.section)
      : 'overview',
  set: (value) => {
    void router.push({ path: '/activity/' + value, query: route.query })
  },
})
const tabs = computed(() =>
  activitySections.map((id) => ({ id, label: t('activity.sections.' + id) })),
)
const deviceId = computed(() => queryValue(route.query.device_id)),
  studentId = computed(() => queryValue(route.query.student_id)),
  groupId = computed(() => queryValue(route.query.group_id))
// iOS reports neither screen time nor media playback, so those tabs offer
// only Android devices; an iOS selection reads as all devices there and is
// kept in the URL for the other tabs.
const androidOnly = computed(() =>
  ['screen-time', 'media'].includes(section.value),
)
const scopedDeviceId = computed(() =>
  androidOnly.value &&
  devices.value.find((d) => d.id === deviceId.value)?.platform === 'ios'
    ? ''
    : deviceId.value,
)
const selectedDevice = computed(() =>
  devices.value.find((d) => d.id === scopedDeviceId.value),
)
const availableStudents = computed(() =>
  groupId.value
    ? students.value.filter((s) =>
        groups.value
          .find((g) => g.id === groupId.value)
          ?.member_ids.includes(s.id),
      )
    : students.value,
)
const availableDevices = computed(() =>
  devices.value.filter(
    (d) =>
      !(androidOnly.value && d.platform === 'ios') &&
      (!studentId.value || d.student_id === studentId.value) &&
      (!groupId.value ||
        availableStudents.value.some((s) => s.id === d.student_id)),
  ),
)
const deviceStudents = computed(() =>
  Object.fromEntries(
    devices.value.flatMap((d) => {
      const student = students.value.find((s) => s.id === d.student_id)
      const name = [student?.name, student?.surname].filter(Boolean).join(' ')
      return student && name ? [[d.id, { id: student.id, name }]] : []
    }),
  ),
)
const dateString = (d: Date) =>
  `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`
const toDate = computed(
  () => queryValue(route.query.to) || dateString(new Date()),
)
const fromDate = computed(() => {
  if (queryValue(route.query.from)) return queryValue(route.query.from)
  const d = new Date()
  const window = queryValue(route.query.window)
  d.setDate(d.getDate() - (window === 'today' ? 0 : window === '7d' ? 6 : 29))
  return dateString(d)
})
const range = computed(() => {
  const start = new Date(fromDate.value + 'T00:00:00')
  const end = new Date(toDate.value + 'T00:00:00')
  end.setDate(end.getDate() + 1)
  return {
    since: Number.isFinite(start.valueOf()) ? start.toISOString() : '',
    until: Number.isFinite(end.valueOf()) ? end.toISOString() : '',
  }
})
const validRange = computed(() =>
  Boolean(
    range.value.since &&
    range.value.until &&
    range.value.since < range.value.until &&
    Date.parse(range.value.until) - Date.parse(range.value.since) <=
      90 * 86400000,
  ),
)
const requestScope = computed(() => ({
  device_id: scopedDeviceId.value || undefined,
  student_id: studentId.value || undefined,
  group_id: groupId.value || undefined,
  ...range.value,
}))
// Presets retain the existing school-timezone day boundaries.
const screenScope = computed<Record<string, string | undefined>>(() =>
  queryValue(route.query.from) || queryValue(route.query.to)
    ? requestScope.value
    : {
        device_id: scopedDeviceId.value || undefined,
        student_id: studentId.value || undefined,
        group_id: groupId.value || undefined,
      },
)
const screenWindow = computed<'today' | '7d' | '30d'>(() =>
  ['today', '7d'].includes(queryValue(route.query.window))
    ? (queryValue(route.query.window) as 'today' | '7d')
    : '30d',
)
const refreshKey = ref(0),
  scopeKey = computed(() =>
    JSON.stringify([requestScope.value, section.value, refreshKey.value]),
  )
const items = ref<ActivityEvent[]>([]),
  nextCursor = ref<string | null>(null),
  cursors = ref<(string | null)[]>([null]),
  pageIndex = ref(0),
  loading = ref(false),
  error = ref(false)
let generation = 0,
  disposed = false
async function loadPage() {
  const current = ++generation
  items.value = []
  error.value = false
  loading.value = true
  try {
    const r = await api.get('/teacher/activity', {
      params: {
        ...requestScope.value,
        kind: section.value,
        limit: 50,
        before: cursors.value[pageIndex.value] || undefined,
      },
    })
    if (!disposed && current === generation) {
      items.value = r.data.data.items
      nextCursor.value = r.data.data.next_cursor
    }
  } catch {
    if (current === generation && !disposed) error.value = true
  } finally {
    if (current === generation && !disposed) loading.value = false
  }
}
function reload() {
  generation++
  pageIndex.value = 0
  cursors.value = [null]
  nextCursor.value = null
  items.value = []
  if (validRange.value && !['media', 'screen-time'].includes(section.value))
    void loadPage()
}
function next() {
  if (!nextCursor.value) return
  cursors.value[++pageIndex.value] = nextCursor.value
  void loadPage()
}
function previous() {
  if (pageIndex.value > 0) {
    pageIndex.value--
    void loadPage()
  }
}
function setScope(key: string, event: Event) {
  const query = {
    ...route.query,
    [key]: (event.target as HTMLSelectElement).value || undefined,
  }
  if (key === 'group_id') {
    delete query.student_id
    delete query.device_id
  }
  if (key === 'student_id') delete query.device_id
  void router.push({ query })
}
function setDate(key: string, event: Event) {
  void router.push({
    query: {
      ...route.query,
      from: fromDate.value,
      to: toDate.value,
      window: undefined,
      [key]: (event.target as HTMLInputElement).value,
    },
  })
}
function setWindow(window: string) {
  void router.push({
    query: { ...route.query, window, from: undefined, to: undefined },
  })
}
function clearScope() {
  void router.push({
    query: {
      ...route.query,
      device_id: undefined,
      student_id: undefined,
      group_id: undefined,
    },
  })
}
async function loadReferences() {
  referenceError.value = false
  try {
    const [d, s, g] = await Promise.all([
      api.get('/teacher/devices'),
      api.get('/teacher/students'),
      api.get('/teacher/student-groups'),
    ])
    if (!disposed) {
      devices.value = d.data.data
      students.value = s.data.data
      groups.value = g.data.data
    }
  } catch {
    if (!disposed) referenceError.value = true
  }
}
watch(scopeKey, reload, { immediate: true })
onMounted(loadReferences)
onUnmounted(() => {
  disposed = true
  generation++
})
</script>
<style scoped>
.activity-tabs {
  flex-wrap: wrap;
  overflow: visible;
}
@media (max-width: 600px) {
  .activity-tabs {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
  .activity-tabs :deep(button) {
    min-width: 0;
    justify-content: center;
  }
}
</style>
