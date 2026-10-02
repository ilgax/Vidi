<template>
  <section class="card space-y-3" data-testid="teacher-protection">
    <div class="flex flex-wrap items-center justify-between gap-2">
      <h2 class="compact-heading">{{ t('device_ia.protection') }}</h2>
      <span
        :class="
          status?.classification === 'healthy'
            ? 'badge-green'
            : status?.classification === 'device'
              ? 'badge-red'
              : 'badge-gray'
        "
        >{{
          t('device_ia.classifications.' + (status?.classification ?? 'vidi'))
        }}</span
      >
    </div>
    <p v-if="status && status.classification !== 'healthy'" class="text-sm">
      {{ t('device_ia.explanations.' + status.classification) }}
    </p>
    <p v-else class="text-sm" role="status">{{ t('device_ia.unverified') }}</p>
    <ul v-if="status" class="grid grid-cols-1 gap-2 sm:grid-cols-2">
      <li v-for="check in status.checks" :key="check.name">
        <RouterLink
          :to="checkLocation(check.name)"
          :data-testid="'protection-check-' + check.name"
          class="flex flex-wrap items-center justify-between gap-2 rounded-md border border-slate-100 p-3 transition-colors hover:border-slate-300 dark:border-slate-800 dark:hover:border-slate-600"
        >
          <span class="text-sm">{{ t('device_ia.checks.' + check.name) }}</span>
          <span
            :class="
              check.state === 'active'
                ? 'badge-green'
                : check.state === 'needs_attention'
                  ? 'badge-red'
                  : 'badge-gray'
            "
          >
            {{ t('device_ia.states.' + check.state) }}
          </span>
        </RouterLink>
      </li>
    </ul>
    <RouterLink
      v-if="compact"
      class="text-action"
      :to="`/devices/${device.id}/protection`"
      >{{ t('device_ia.view_protection') }}</RouterLink
    >
    <div v-else class="flex flex-wrap items-center gap-3">
      <button
        v-if="!status || status.can_retry"
        class="btn-secondary"
        :disabled="busy"
        @click="emit('retry')"
      >
        {{ t('device_ia.retry') }}
      </button>
      <VpnRecoveryPanel
        v-if="status?.classification === 'device' && status.can_relaunch"
        :device-id="device.id"
        :health="device.protection_health?.vpn_recovery"
        compact
      />
      <DnsRetryPanel
        v-if="status?.classification !== 'offline' && status?.can_retry_dns"
        :device-id="device.id"
        degraded
        compact
      />
      <button
        v-if="status?.classification === 'device' && status.can_repair_profile"
        class="btn-secondary"
        :disabled="busy"
        @click="repair"
      >
        {{ t('device_ia.repair') }}
      </button>
    </div>
    <DeviceOperationStatus v-if="!compact && device.platform === 'ios'" :device-id="device.id" kind="ios_profile_repair" />
    <p v-if="error" role="alert" class="text-sm text-rose-600">
      {{ t('device_ia.action_error') }}
    </p>
  </section>
</template>
<script setup lang="ts">
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import {submitDeviceOperation} from '../composables/useDeviceOperations'
import DeviceOperationStatus from './DeviceOperationStatus.vue'
import type { Device, TeacherProtection } from '../teacherDevice'
import VpnRecoveryPanel from './VpnRecoveryPanel.vue'
import DnsRetryPanel from './DnsRetryPanel.vue'
import { protectionCheckLocation } from '../activityNavigation'
const props = defineProps<{
  device: Device
  status: TeacherProtection | null
  compact?: boolean
  busy?: boolean
}>()
const emit = defineEmits<{ retry: [] }>(),
  { t } = useI18n(),
  error = ref(false)
const checkLocation = (name: TeacherProtection['checks'][number]['name']) =>
  protectionCheckLocation(name, props.device.id)
async function repair() {
  error.value = false
  try {
    await submitDeviceOperation(props.device.id, 'ios_profile_repair', `/teacher/devices/${props.device.id}/ios/profile-repair`)
    emit('retry')
  } catch {
    error.value = true
  }
}
</script>
