import {ref, watch, onUnmounted, type Ref} from 'vue'
import {useI18n} from 'vue-i18n'
import api from '../api'
import type {Device, IOSApp} from '../teacherDevice'
import {useToast} from './useToast'
import {acquireRefreshResource, useObservationWindow, currentResourceKey} from './useRefreshResource'
import {useDeviceOperations, submitDeviceOperation, recoverDeviceOperationSubmission} from './useDeviceOperations'
export function useIOSDeviceApps(id: string, device: Ref<Device | null>) {
const toast = useToast(), {t} = useI18n()
const iosAppsWorking = ref(false)
const inventoryObservation = useObservationWindow()
const iosAppsRefreshing = inventoryObservation.active
const operations = useDeviceOperations(id)
const inventoryOperationID = ref<string | null>(null)
const inventoryCapturedAt = ref<string | null>(null)
const inventoryReadError = ref(false)
const inventoryUnconfirmed = ref(false)
let inventoryResource: ReturnType<typeof acquireRefreshResource<{apps: IOSApp[]; capturedAt: string | null; revision: string}>> | undefined
let stopInventorySnapshot: (() => void) | undefined
let stopInventoryError: (() => void) | undefined
let stopInventoryLoading: (() => void) | undefined
let requestedInventoryRevision = ''
const iosApps = ref<IOSApp[]>([])
const iosAppsLoading = ref(false)
const iosAppsVisible = ref(false)

let iosAppsRefreshInFlight = false
let viewDisposed = false

async function loadIOSApps(revision = ''): Promise<void> {
  if (inventoryResource && requestedInventoryRevision === revision) return
  requestedInventoryRevision = revision
  stopInventorySnapshot?.(); stopInventoryError?.(); stopInventoryLoading?.(); inventoryResource?.release()
  iosAppsVisible.value = true
  let cached: {apps: IOSApp[]; capturedAt: string | null; revision: string} | null = null
  inventoryResource = acquireRefreshResource(currentResourceKey('ios-installed-apps', id, revision), {
    async read(signal) {
      if (cached) return cached
      const response = await api.get(`/teacher/devices/${encodeURIComponent(id)}/ios/apps`, {signal})
      const apps = response.data?.data
      const meta = response.data?.meta
      if (!Array.isArray(apps) || apps.some(app => !app || typeof app.bundle_id !== 'string' || typeof app.name !== 'string') || !meta || (meta.captured_at !== null && !Number.isFinite(Date.parse(meta.captured_at))) || typeof meta.revision !== 'string') throw new Error('Invalid full inventory snapshot')
      if (revision && meta.revision !== revision) throw new Error('Inventory revision changed')
      cached = {apps, capturedAt: meta.captured_at, revision: meta.revision}
      return cached
    },
  })
  stopInventorySnapshot = watch(inventoryResource.snapshot, value => {
    if (value) {
      iosApps.value = value.apps; inventoryCapturedAt.value = value.capturedAt
      reconcileInventoryDownload()
      if (device.value?.ios && value.capturedAt) {
        device.value.ios.installed_apps_timestamp = value.capturedAt
        device.value.ios.apps_state = 'success'
      }
    }
  }, {immediate: true})
  stopInventoryError = watch(inventoryResource.error, value => {inventoryReadError.value = Boolean(value)
    if ([401,403,404].includes((value as {response?: {status?: number}})?.response?.status ?? 0)) {iosApps.value = []; inventoryCapturedAt.value = null}
  }, {immediate: true})
  stopInventoryLoading = watch(inventoryResource.loading, value => {iosAppsLoading.value = value && !inventoryCapturedAt.value}, {immediate: true})
}

// Only acceptance mutates. Every observation reads the shared compact resource;
// a correlated committed receipt triggers one inventory download for its revision.
async function startIOSAppsRefresh(options: {silent?: boolean} = {}): Promise<boolean> {
  if (iosAppsRefreshInFlight || document.hidden || viewDisposed) return false
  iosAppsRefreshInFlight = true; inventoryUnconfirmed.value = false
  inventoryObservation.start(60_000)
  try {
    const recovered = options.silent ? await recoverDeviceOperationSubmission(id, 'ios_inventory') : null
    const response = recovered ?? await submitDeviceOperation(id, 'ios_inventory', `/teacher/devices/${encodeURIComponent(id)}/ios/apps/refresh`)
    if (viewDisposed) return false
    const operation = response.data.meta.operation
    inventoryOperationID.value = operation?.operation_id ?? null
    operations.fenceRead()
    if (operation?.terminal || !operation) inventoryObservation.stop()
    else operations.observe(60_000)
    return true
  } catch {
    if (!viewDisposed) {
      inventoryUnconfirmed.value = true; inventoryObservation.stop()
      if (!options.silent) toast.add(t('device_detail.ios.err_action'))
      operations.refresh()
    }
    return false
  } finally {iosAppsRefreshInFlight = false}
}
function reconcileInventoryDownload() {
  const page = operations.snapshot.value
  if (!page || device.value?.platform !== 'ios') return
  const completed = page.operations.filter(operation => operation.kind === 'ios_inventory' && operation.terminal && operation.state === 'verified' && operation.snapshot)
    .sort((a, b) => Date.parse(b.snapshot!.captured_at) - Date.parse(a.snapshot!.captured_at))[0]
  if (iosAppsVisible.value && completed?.snapshot && completed.snapshot.revision !== requestedInventoryRevision && completed.snapshot.revision !== inventoryResource?.snapshot.value?.revision && (inventoryResource?.snapshot.value || inventoryResource?.error.value)) void loadIOSApps(completed.snapshot.revision)
  const own = page.operations.find(operation => operation.operation_id === inventoryOperationID.value)
  if (own?.terminal) {inventoryObservation.stop(); inventoryUnconfirmed.value = own.state !== 'verified'}
}
watch(operations.snapshot, reconcileInventoryDownload)
watch(iosAppsRefreshing, (active, previous) => {if (!active && previous && !viewDisposed && inventoryOperationID.value) {
  const own = operations.snapshot.value?.operations.find(operation => operation.operation_id === inventoryOperationID.value)
  if (!own?.terminal) inventoryUnconfirmed.value = true
}})

async function refreshIOSApps() {
  iosAppsWorking.value = true
  try {
    if (await startIOSAppsRefresh()) toast.add(t('device_detail.ios.apps_queued'), 'info')
  } finally {
    iosAppsWorking.value = false
  }
}

function stopIOSAppsPolling(): void {
  inventoryObservation.stop()
  stopInventorySnapshot?.(); stopInventoryError?.(); stopInventoryLoading?.(); inventoryResource?.release()
}


onUnmounted(() => {viewDisposed = true; stopIOSAppsPolling()})
return {iosApps, iosAppsWorking, iosAppsRefreshing, iosAppsLoading, iosAppsVisible, inventoryReadError, inventoryUnconfirmed, inventoryCapturedAt, loadIOSApps, startIOSAppsRefresh, refreshIOSApps}
}
