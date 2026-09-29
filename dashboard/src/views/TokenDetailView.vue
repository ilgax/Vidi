<template>
  <div class="space-y-6">
    <nav class="flex flex-wrap items-center gap-2 text-sm" :aria-label="$t('tokens.detail.breadcrumbs')">
      <RouterLink to="/students" class="font-medium text-slate-500 dark:text-slate-400 hover:underline">{{ $t('student_detail.breadcrumbs.students') }}</RouterLink>
      <template v-if="token">
        <span class="text-slate-300 dark:text-slate-600">/</span>
        <RouterLink :to="`/students/${token.student_id}`" class="font-medium text-brand-600 dark:text-brand-300 hover:underline">{{ studentName }}</RouterLink>
      </template>
      <span class="text-slate-300 dark:text-slate-600">/</span>
      <span class="font-semibold text-slate-900 dark:text-slate-100">{{ $t('tokens.detail.title') }}</span>
    </nav>

    <div v-if="loading" class="skeleton h-64 rounded-md" />
    <div v-else-if="error || paused" role="status" class="bg-white dark:bg-slate-900 border border-slate-200 dark:border-slate-800 rounded-md p-5 space-y-3">
      <p class="text-sm text-slate-600 dark:text-slate-300">{{ $t(error || 'tokens.detail.paused') }}</p>
      <button class="btn-secondary" @click="refresh">{{ $t('tokens.detail.refresh') }}</button>
    </div>

    <template v-if="token && status">
      <div class="flex flex-wrap items-center justify-between gap-4">
        <h2 class="text-xl font-semibold text-slate-900 dark:text-white tracking-tight">{{ $t('tokens.detail.title') }}</h2>
        <div class="flex items-center gap-3">
          <span :class="status === 'active' ? 'badge-green' : status === 'used' ? 'badge-blue' : 'badge-gray'" aria-live="polite">{{ $t(`tokens.status.${status}`) }}</span>
          <OverflowMenu :label="$t('refinement.actions_for', { name: studentName })" :items="[{ id: 'delete', label: $t('tokens.detail.delete'), destructive: true, disabled: deleting }]" @select="deleteToken" />
        </div>
      </div>

      <section class="surface p-5 space-y-2 text-sm">
        <p><span class="text-slate-500">{{ copyDNS.platform }}:</span> {{ token.target_platform === 'ios' ? 'iPad / iPhone' : token.target_platform === 'android' ? 'Android' : copyDNS.legacy }}</p>
        <template v-if="token.ios_dns_config && token.target_platform !== 'android'">
          <p>{{ copyDNS.title }}: {{ token.ios_dns_source === 'custom' ? copyDNS.custom : token.ios_dns_source === 'legacy' ? copyDNS.legacy : copyDNS.default }}</p>
          <p class="text-xs whitespace-pre-line leading-6">{{ dnsSummary(token.ios_dns_config) }}</p>
          <p v-if="token.ios_dns_config.server_url" class="text-xs break-all text-slate-500">{{ token.ios_dns_config.server_url }}</p>
          <p v-if="token.ios_dns_config.server_addresses" class="text-xs break-all">ServerAddresses: {{ token.ios_dns_config.server_addresses.join(', ') }}</p>
          <p v-if="token.ios_dns_config.supplemental_match_domains" class="text-xs break-all">SupplementalMatchDomains: {{ token.ios_dns_config.supplemental_match_domains.join(', ') }}</p>
          <p v-if="token.ios_dns_config.allow_failover !== null" class="text-xs text-slate-500">{{ copyDNS.newer }}</p>
        </template>
      </section>

      <section v-if="status === 'used'" role="status" class="bg-white dark:bg-slate-900 border border-slate-200 dark:border-slate-800 rounded-md shadow-sm p-6 space-y-3">
        <h3 class="font-semibold text-slate-900 dark:text-white">{{ $t('tokens.detail.success') }}</h3>
        <p class="text-sm text-slate-500 dark:text-slate-400">{{ $t('tokens.detail.success_help') }}</p>
        <template v-if="token.device_id">
          <RouterLink :to="`/devices/${token.device_id}`" class="block text-sm font-mono text-brand-600 dark:text-brand-300 hover:underline break-all">{{ token.device_id }}</RouterLink>
          <RouterLink :to="`/devices/${token.device_id}`" class="btn-primary inline-flex">{{ $t('tokens.detail.open_device') }}</RouterLink>
        </template>
        <RouterLink v-else :to="`/students/${token.student_id}`" class="btn-secondary inline-flex">{{ $t('tokens.detail.back_student') }}</RouterLink>
      </section>

      <section v-else-if="status === 'expired'" role="status" class="bg-white dark:bg-slate-900 border border-slate-200 dark:border-slate-800 rounded-md shadow-sm p-6 space-y-3">
        <h3 class="font-semibold text-slate-900 dark:text-white">{{ $t('tokens.detail.expired') }}</h3>
        <p class="text-sm text-slate-500 dark:text-slate-400">{{ $t('tokens.detail.expired_help') }}</p>
        <RouterLink :to="`/students/${token.student_id}`" class="btn-primary inline-flex">{{ $t('tokens.detail.back_student') }}</RouterLink>
      </section>

      <section v-else class="bg-white dark:bg-slate-900 border border-slate-200 dark:border-slate-800 rounded-md shadow-sm p-6 space-y-5">
        <p class="text-sm text-slate-500 dark:text-slate-400">{{ $t('tokens.detail.scan_help') }}</p>
        <div class="flex justify-center">
          <img v-if="qrImage" :src="qrImage" :alt="$t('tokens.detail.qr_alt')" width="200" height="200" class="rounded-md" />
          <p v-else-if="qrError" role="alert" class="text-sm text-rose-600 dark:text-rose-400">{{ $t('tokens.detail.err_qr') }}</p>
        </div>
        <div v-if="token.target_platform !== 'android'" class="space-y-2">
          <p class="text-xs font-semibold text-slate-500 dark:text-slate-400 uppercase tracking-wider">{{ $t('tokens.detail.link') }}</p>
          <a :href="enrollmentLink" class="block text-sm text-brand-600 dark:text-blue-400 break-all hover:underline">{{ enrollmentLink }}</a>
          <button class="btn-secondary" @click="copy(enrollmentLink)">{{ $t('tokens.detail.copy_link') }}</button>
        </div>
        <div class="space-y-2">
          <p class="text-xs font-semibold text-slate-500 dark:text-slate-400 uppercase tracking-wider">{{ $t('tokens.detail.manual_token') }}</p>
          <p class="font-mono text-sm text-slate-900 dark:text-slate-100 break-all">{{ token.token }}</p>
          <button class="btn-secondary" @click="copy(token.token)">{{ $t('tokens.detail.copy_token') }}</button>
        </div>
      </section>

      <dl class="bg-white dark:bg-slate-900 border border-slate-200 dark:border-slate-800 rounded-md shadow-sm p-5 grid sm:grid-cols-2 gap-4 text-sm">
        <div>
          <dt class="text-slate-500 dark:text-slate-400">{{ $t('tokens.columns.student') }}</dt>
          <dd><RouterLink :to="`/students/${token.student_id}`" class="text-brand-600 dark:text-brand-300 hover:underline">{{ studentName }}</RouterLink></dd>
        </div>
        <div><dt class="text-slate-500 dark:text-slate-400">{{ $t('tokens.columns.expires') }}</dt><dd class="text-slate-900 dark:text-slate-100">{{ fmtDate(token.expires_at) }}</dd></div>
        <div v-if="token.used_at"><dt class="text-slate-500 dark:text-slate-400">{{ $t('tokens.detail.used_at') }}</dt><dd class="text-slate-900 dark:text-slate-100">{{ fmtDate(token.used_at) }}</dd></div>
      </dl>
    </template>
  </div>
</template>

<script setup lang="ts">
import OverflowMenu from '../components/OverflowMenu.vue'
import { computed, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import QRCode from 'qrcode'
import api from '../api'
import {dnsCopy, dnsSummary} from '../iosDnsConfig'
import { profileUrl } from '../enrollmentToken'
import { useTokenDetail } from '../composables/useTokenDetail'
import { useToast } from '../composables/useToast'
import { useConfirm } from '../composables/useConfirm'

const route = useRoute()
const router = useRouter()
const { t, locale } = useI18n()
const copyDNS = computed(() => dnsCopy(locale.value))
const toast = useToast()
const confirm = useConfirm()
const { token, status, loading, error, paused, refresh, stop } = useTokenDetail(computed(() => route.params.id as string))
const student = ref<{ name: string | null; surname: string | null } | null>(null)
const studentName = computed(() => student.value
  ? [student.value.name, student.value.surname].filter(Boolean).join(' ') || t('tokens.script.unnamed')
  : t('tokens.columns.student'))
const enrollmentLink = computed(() => token.value && status.value === 'active' ? (token.value.target_platform === 'android' ? token.value.token : profileUrl(token.value.token)) : '')
const qrImage = ref('')
const qrError = ref(false)
const deleting = ref(false)

watch(() => token.value?.student_id, async (id, _, onCleanup) => {
  student.value = null
  if (!id) return
  const controller = new AbortController()
  onCleanup(() => controller.abort())
  try {
    const { data } = await api.get(`/teacher/students/${id}`, { signal: controller.signal })
    if (!controller.signal.aborted) student.value = data.data
  } catch {
    if (!controller.signal.aborted) toast.add(t('student_detail.script.err_load'))
  }
})

watch(enrollmentLink, async (url, _, onCleanup) => {
  let cancelled = false
  onCleanup(() => { cancelled = true })
  qrImage.value = ''
  qrError.value = false
  if (!url) return
  try {
    const image = await QRCode.toDataURL(url, { width: 200, margin: 2 })
    if (!cancelled) qrImage.value = image
  } catch {
    if (!cancelled) qrError.value = true
  }
})

function fmtDate(value: string) {
  return new Date(value).toLocaleString(locale.value)
}

async function copy(value: string) {
  if (status.value !== 'active') return
  try {
    await navigator.clipboard.writeText(value)
    toast.add(t('tokens.detail.copied'), 'success')
  } catch {
    toast.add(t('tokens.detail.err_copy'))
  }
}

async function deleteToken() {
  if (!token.value || deleting.value) return
  const target = token.value
  deleting.value = true
  try {
    if (!(await confirm.show(t('tokens.script.confirm_delete', { name: studentName.value }), t('btn.delete'), t('btn.cancel')))) return
    await api.delete(`/teacher/tokens/${target.id}`)
    stop()
    token.value = null
    await router.push(`/students/${target.student_id}`)
  } catch {
    toast.add(t('tokens.script.err_delete'))
  } finally {
    deleting.value = false
  }
}
</script>
