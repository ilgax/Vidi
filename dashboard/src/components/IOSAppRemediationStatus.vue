<template>
  <div class="space-y-1 text-sm" aria-live="polite">
    <p>{{ $t('compliance.remediation.states.' + remediationStatus(remediation)) }}</p>
    <p v-if="remediation.rejection_count > 0">{{ $t('compliance.remediation.rejections', { count: remediation.rejection_count }) }}</p>
    <p v-if="remediation.next_retry_at && !remediation.automatic_attempts_exhausted">{{ $t('compliance.remediation.next_retry') }}: {{ new Date(remediation.next_retry_at).toLocaleString() }}</p>
    <p v-if="remediation.manual_attempt">{{ $t('compliance.remediation.manual') }}</p>
    <p v-if="remediation.reason && te('compliance.remediation.reasons.' + remediation.reason)">{{ $t('compliance.remediation.reasons.' + remediation.reason) }}</p>
    <button v-if="remediation.retry_available && deviceId" type="button" class="btn-secondary" :disabled="working || requested" @click="retry">{{ $t('compliance.remediation.retry') }}</button>
    <p v-if="error" role="alert">{{ $t('compliance.remediation.retry_error') }}</p>
  </div>
</template>
<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import api from '../api'
import { remediationStatus, type IOSAppRemediation } from '../iosAppRemediation'
const props = defineProps<{ remediation: IOSAppRemediation; deviceId?: string | null }>()
const emit = defineEmits<{ retried: [] }>()
const { te } = useI18n()
const working = ref(false), requested = ref(false), error = ref(false)
watch(() => [props.remediation.id, props.remediation.state, props.remediation.rejection_count], () => { requested.value = false })
async function retry() {
  if (working.value || requested.value || !props.deviceId || !props.remediation.retry_available) return
  working.value = true; error.value = false
  try {
    await api.post('/teacher/devices/' + props.deviceId + '/ios/remediations/' + props.remediation.id + '/retry')
    requested.value = true
    emit('retried')
  } catch { error.value = true }
  finally { working.value = false }
}
</script>
