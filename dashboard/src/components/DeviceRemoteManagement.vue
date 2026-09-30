<template>
  <!-- Remote management -->
  <section
    class="rounded-md border border-slate-200 bg-white p-4 shadow-sm dark:border-slate-800 dark:bg-slate-900"
  >
    <div
      class="flex items-center justify-between gap-2 border-b border-slate-100 pb-3 dark:border-slate-800"
    >
      <h2 class="compact-heading">{{ $t('device_detail.remote.title') }}</h2>
      <span
        v-if="device.platform === 'android'"
        class="text-xs font-semibold"
        >{{ $t(`secure_lock.${androidLockStatus}`) }}</span
      >
      <span
        v-else-if="
          device.locked_until && isCurrentlyLocked(device.locked_until)
        "
        class="badge-red"
        >{{ $t('device_detail.remote.locked') }}</span
      >
    </div>
    <p v-if="device.platform === 'android'" class="mt-2 text-xs text-slate-500">
      {{ $t('secure_lock.health_explanation') }}
    </p>
    <template
      v-if="
        device.locked_until &&
        (device.platform === 'android' ||
          isCurrentlyLocked(device.locked_until))
      "
    >
      <div
        class="mt-3 flex items-center gap-2 rounded-md border border-rose-100 bg-rose-50 px-3 py-2 text-xs font-medium text-rose-700 dark:border-rose-800/30 dark:bg-rose-900/10 dark:text-rose-400"
      >
        <svg
          xmlns="http://www.w3.org/2000/svg"
          class="h-4 w-4 shrink-0"
          fill="none"
          viewBox="0 0 24 24"
          stroke="currentColor"
        >
          <path
            stroke-linecap="round"
            stroke-linejoin="round"
            stroke-width="2"
            d="M12 15v2m-6 4h12a2 2 0 002-2v-6a2 2 0 00-2-2H6a2 2 0 00-2 2v6a2 2 0 002 2zm10-10V7a4 4 0 00-8 0v4h8z"
          />
        </svg>
        <span v-if="device.platform === 'android'">{{
          $t('device_detail.remote.until_unlocked')
        }}</span>
        <span v-else>{{
          $t('device_detail.remote.locked_until', {
            time: fmtDate(device.locked_until),
          })
        }}</span>
      </div>
      <button
        @click="unlockDevice"
        :disabled="locking"
        class="btn-secondary mt-2 w-full py-1.5 text-xs"
      >
        {{
          locking
            ? $t('device_detail.remote.unlocking')
            : $t('device_detail.remote.unlock')
        }}
      </button>
      <DeviceOperationStatus :device-id="id" kind="lock" />
</template>
    <template v-else>
      <div class="mt-3 space-y-2">
        <select
          v-if="device.platform !== 'android'"
          v-model="lockDuration"
          class="w-full rounded-md border border-slate-300 bg-white px-2.5 py-1.5 text-xs text-slate-900 shadow-sm outline-none transition-shadow focus:border-blue-500 focus:ring-2 focus:ring-brand-500/50 dark:border-slate-600 dark:bg-slate-800 dark:text-white"
        >
          <option :value="0">
            {{ $t('device_detail.remote.until_unlocked') }}
          </option>
          <option :value="15">
            {{ $t('device_detail.remote.durations.m15') }}
          </option>
          <option :value="30">
            {{ $t('device_detail.remote.durations.m30') }}
          </option>
          <option :value="60">
            {{ $t('device_detail.remote.durations.h1') }}
          </option>
          <option :value="120">
            {{ $t('device_detail.remote.durations.h2') }}
          </option>
          <option :value="240">
            {{ $t('device_detail.remote.durations.h4') }}
          </option>
        </select>
        <p v-if="device.platform === 'android'" class="text-xs text-slate-500">
          {{ $t('device_detail.remote.until_unlocked') }}
        </p>
        <input
          v-model="lockMessage"
          :placeholder="$t('device_detail.remote.msg_placeholder')"
          class="w-full rounded-md border border-slate-300 bg-white px-2.5 py-1.5 text-xs text-slate-900 shadow-sm outline-none transition-shadow focus:border-blue-500 focus:ring-2 focus:ring-brand-500/50 dark:border-slate-600 dark:bg-slate-800 dark:text-white"
        />
        <!-- Only the Android lock screen shows an image; iOS DeviceLock carries a message only. -->
        <div v-if="device.platform === 'android'" class="relative flex items-center">
          <input
            v-model="lockImageUrl"
            :placeholder="$t('device_detail.remote.img_placeholder')"
            class="w-full rounded-md border border-slate-300 bg-white px-2.5 py-1.5 pr-9 text-xs text-slate-900 shadow-sm outline-none transition-shadow focus:border-blue-500 focus:ring-2 focus:ring-brand-500/50 dark:border-slate-600 dark:bg-slate-800 dark:text-white"
          />
          <button
            @click="triggerFileUpload"
            :disabled="uploadingLockImage"
            class="absolute right-2 p-1 text-slate-400 transition-colors hover:text-slate-600 dark:hover:text-slate-300"
            :title="$t('device_detail.remote.upload_image')"
            :aria-label="$t('device_detail.remote.upload_image')"
            :aria-busy="uploadingLockImage"
          >
            <svg
              xmlns="http://www.w3.org/2000/svg"
              class="h-4 w-4"
              fill="none"
              viewBox="0 0 24 24"
              stroke="currentColor"
            >
              <path
                stroke-linecap="round"
                stroke-linejoin="round"
                stroke-width="2"
                d="M4 16v1a3 3 0 003 3h10a3 3 0 003-3v-1m-4-8l-4-4m0 0L8 8m4-4v12"
              />
            </svg>
          </button>
          <input
            type="file"
            ref="fileInput"
            class="hidden"
            accept="image/png,image/jpeg,image/gif,image/webp"
            @change="handleFileUpload"
            :disabled="uploadingLockImage"
          />
        </div>
        <button
          @click="lockDevice"
          :disabled="locking"
          class="btn-primary w-full bg-rose-600 py-1.5 text-xs hover:bg-rose-700"
        >
          {{
            locking
              ? $t('device_detail.remote.locking')
              : $t('device_detail.remote.lock_device')
          }}
        </button>
      </div>
      <DeviceOperationStatus :device-id="id" kind="lock" />
</template>
  </section>
  <DeviceOperationStatus :device-id="id" kind="lock" />
</template>
<script setup lang="ts">
import { computed, ref, onUnmounted } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../api'
import {useDeviceOperations, submitDeviceOperation} from '../composables/useDeviceOperations'
import DeviceOperationStatus from './DeviceOperationStatus.vue'
import type { Device } from '../teacherDevice'
import { deviceLockRequest, secureLockStatus } from '../secureLock'
import { useToast } from '../composables/useToast'
import { useConfirm } from '../composables/useConfirm'
const props = defineProps<{ device: Device }>()
const device = computed(() => props.device),
  id = props.device.id
const operations = useDeviceOperations(id)
const toast = useToast(),
  confirm = useConfirm(),
  { t } = useI18n()
const relativeNow = ref(Date.now())
const clock = setInterval(() => {
  relativeNow.value = Date.now()
}, 60000)
onUnmounted(() => clearInterval(clock))
const isCurrentlyLocked = (iso: string | null) =>
  Boolean(iso && Date.parse(iso) > relativeNow.value)
const fmtDate = (iso: string) => new Date(iso).toLocaleString()
const locking = ref(false)
const uploadingLockImage = ref(false)
const lockDuration = ref(0)
const androidLockStatus = computed(() =>
  secureLockStatus(
    device.value?.locked_until != null,
    device.value?.lock_revision ?? 0,
    device.value?.protection_health?.secure_lock,
    device.value?.protection_health_reported_at ?? null,
    relativeNow.value,
  ),
)
const lockMessage = ref('')
const lockImageUrl = ref('')
const fileInput = ref<HTMLInputElement | null>(null)

async function lockDevice() {
  if (!device.value) return
  if (!(await confirm.show(t('device_detail.script.confirm_lock'), 'Lock')))
    return
  locking.value = true
  try {
    const { data } = await submitDeviceOperation(id, 'lock',
      `/teacher/devices/${id}/lock`,
      deviceLockRequest(
        device.value.platform,
        lockDuration.value,
        lockMessage.value,
        lockImageUrl.value,
      ),
    )
    operations.fenceRead(); operations.observe(60_000)
    if (!data.data) return
    device.value.locked_until = data.data.locked_until
    device.value.lock_revision = data.data.lock_revision
    lockMessage.value = ''
    lockImageUrl.value = ''
    toast.add(
      device.value.platform === 'android' ||
        data.data.command_delivery === 'pending_reconciliation'
        ? t('device_detail.script.lock_pending')
        : t('device_detail.script.lock_sent'),
      device.value.platform === 'android' ||
        data.data.command_delivery === 'pending_reconciliation'
        ? 'info'
        : 'success',
    )
  } catch (e: any) {
    const reason = typeof e?.response?.data === 'string' ? e.response.data : ''
    toast.add(
      reason.includes('has not registered a Firebase push token')
        ? t('device_detail.script.err_lock_push_token')
        : reason.includes('Firebase messaging is unavailable')
          ? t('device_detail.script.err_lock_firebase')
          : t('device_detail.script.err_lock'),
    )
  } finally {
    locking.value = false
  }
}

async function handleFileUpload(event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  // Reset immediately so selecting the same file again still emits change.
  input.value = ''
  if (!file) return
  if (uploadingLockImage.value) return

  const formData = new FormData()
  formData.append('file', file)

  uploadingLockImage.value = true
  try {
    const { data } = await api.post('/teacher/lock-image', formData)
    lockImageUrl.value = data.data
    toast.add(t('device_detail.script.upload_success'), 'success')
  } catch (e: any) {
    toast.add(t('device_detail.script.err_upload'))
  } finally {
    uploadingLockImage.value = false
  }
}

function triggerFileUpload() {
  if (uploadingLockImage.value) return
  fileInput.value?.click()
}

async function unlockDevice() {
  if (!device.value) return
  if (!(await confirm.show(t('device_detail.script.confirm_unlock'), 'Unlock')))
    return
  locking.value = true
  try {
    const { data } = await submitDeviceOperation(id, 'lock', `/teacher/devices/${id}/unlock`)
    operations.fenceRead(); operations.observe(60_000)
    if (!data.data) return
    device.value.locked_until = data.data.locked_until
    device.value.lock_revision = data.data.lock_revision
    toast.add(
      data.data.command_delivery === 'pending_reconciliation'
        ? t('device_detail.script.unlock_pending')
        : t('device_detail.script.unlock_sent'),
      data.data.command_delivery === 'pending_reconciliation'
        ? 'info'
        : 'success',
    )
  } catch (e: any) {
    const reason = typeof e?.response?.data === 'string' ? e.response.data : ''
    toast.add(
      reason.includes('has not registered a Firebase push token')
        ? t('device_detail.script.err_lock_push_token')
        : reason.includes('Firebase messaging is unavailable')
          ? t('device_detail.script.err_lock_firebase')
          : t('device_detail.script.err_unlock'),
    )
  } finally {
    locking.value = false
  }
}
</script>
