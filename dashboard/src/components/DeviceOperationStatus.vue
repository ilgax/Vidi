<template>
  <p v-if="resource.error.value" role="status" class="text-xs text-amber-700 dark:text-amber-300">{{ t('device_operations.read_failed') }}</p>
  <p v-if="latest" role="status" class="text-xs text-slate-500 dark:text-slate-400">
    {{ t(operationPresentationKey(latest)) }}
    <span v-if="latest.accepted_at"> · {{ new Date(latest.accepted_at).toLocaleString() }}</span>
  </p>
</template>
<script setup lang="ts">
import {computed} from 'vue'
import {operationPresentationKey} from '../deviceOperationPresentation'
import {useI18n} from 'vue-i18n'
import {useDeviceOperations, type DeviceOperation} from '../composables/useDeviceOperations'
const props = defineProps<{deviceId: string; kind: DeviceOperation['kind']}>()
const {t} = useI18n()
const resource = useDeviceOperations(() => props.deviceId)
const latest = computed(() => resource.snapshot.value?.operations.filter(operation => operation.kind === props.kind).sort((a, b) => Date.parse(b.accepted_at ?? '') - Date.parse(a.accepted_at ?? ''))[0])
</script>
