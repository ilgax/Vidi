<template>
  <article class="incident-row" :class="'incident-' + incident.severity">
    <div class="incident-copy">
      <div class="incident-status"><span :class="incident.severity === 'critical' ? 'badge-red' : incident.severity === 'warning' ? 'badge-yellow' : 'badge-blue'">{{ $t('incidents.' + incident.severity) }}</span><span>{{ $t('incidents.' + incident.state) }}</span><span v-if="incident.acknowledged">{{ $t('incidents.acknowledged') }}</span><span v-if="incident.suppressed">{{ $t('incidents.suppressed') }}</span></div>
      <h3><button type="button" class="incident-open" @click="$emit('open')">{{ title(incident.type, !!incident.interval, incident.app_compliance?.display_name) }}<span v-if="system && incident.type === 'runner_disk_pressure'"> · {{ incident.details?.runner_name }}</span><span v-if="system && incident.type === 'runner_maintenance_missing'"> · {{ incident.details?.host_name }}</span></button></h3>
      <p class="incident-subject"><RouterLink v-if="incident.student_id" :to="'/students/' + incident.student_id">{{ incident.student_name }}</RouterLink><span v-if="incident.device_name"> · {{ incident.device_name }}</span><span v-if="system">{{ incident.component }}</span></p>
      <p class="incident-meta"><time :datetime="incident.first_seen_at">{{ age(incident.first_seen_at) }}</time><span v-if="incident.occurrence_count > 1"> · {{ $t('incidents.occurrences', { count: incident.occurrence_count }) }}</span><span v-if="incident.affected_count"> · {{ $t('incidents.affected', { count: incident.affected_count }) }}</span></p>
    </div>
    <div class="incident-actions">
      <VpnRecoveryPanel v-if="!system && canRecover(incident)" :device-id="incident.device_id!" compact prominent />
      <DnsRetryPanel v-if="!system && canRetryDns(incident)" :device-id="incident.device_id!" :degraded="true" compact prominent />
      <OverflowMenu :label="$t('refinement.actions_for', { name: title(incident.type) })" :items="[{ id: 'details', label: $t('incidents.details') }, ...(!incident.acknowledged ? [{ id: 'acknowledge', label: $t('incidents.acknowledge'), disabled: busy }] : [{ id: 'delete', label: $t('incidents.delete'), destructive: true, disabled: busy }])]" @select="action => action === 'acknowledge' ? $emit('acknowledge') : action === 'delete' ? $emit('delete') : $emit('open')" />
    </div>
  </article>
</template>
<script setup lang="ts">
import { computed } from 'vue'
import type { Incident } from '../incidents'
import { canRecover, canRetryDns } from '../incidentPresentation'
import { useIncidentPresentation } from '../composables/useIncidentPresentation'
import OverflowMenu from './OverflowMenu.vue'
import VpnRecoveryPanel from './VpnRecoveryPanel.vue'
import DnsRetryPanel from './DnsRetryPanel.vue'
const props = defineProps<{ incident: Incident; system?: boolean; busy?: boolean }>()
defineEmits<{ open: []; acknowledge: []; delete: [] }>()
const { title, age } = useIncidentPresentation(computed(() => !!props.system))
</script>
