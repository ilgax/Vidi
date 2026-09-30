<template>
  <div class="space-y-4">
    <p v-if="deviceResource.error.value" role="status" class="text-xs text-amber-700">{{ $t('app.data_stale') }}</p>
    <!-- Breadcrumbs -->
    <div class="flex flex-wrap items-center gap-1.5 text-xs">
      <RouterLink to="/students" class="font-medium text-slate-500 transition-colors hover:text-slate-800 dark:text-slate-400 dark:hover:text-slate-200">&larr; {{ $t('device_detail.breadcrumbs.students') }}</RouterLink>
      <span class="text-slate-300 dark:text-slate-600">/</span>
      <RouterLink
        v-if="device"
        :to="`/students/${device.student_id}`"
        class="font-medium text-slate-500 transition-colors hover:text-slate-800 dark:text-slate-400 dark:hover:text-slate-200"
      >{{ studentName }}</RouterLink>
      <span class="text-slate-300 dark:text-slate-600">/</span>
      <span class="font-semibold text-slate-900 dark:text-slate-100">{{ deviceTitle }}</span>
    </div>

    <!-- Skeleton loading -->
    <template v-if="loading">
      <div class="rounded-md border border-slate-200 bg-white p-4 shadow-sm dark:border-slate-800 dark:bg-slate-900">
        <div class="skeleton h-4 w-16"></div>
        <div class="mt-4 grid grid-cols-2 gap-x-4 gap-y-3 md:grid-cols-4">
          <div v-for="i in 8" :key="i" class="space-y-2">
            <div class="skeleton h-3 w-16"></div>
            <div class="skeleton h-4 w-32"></div>
          </div>
        </div>
      </div>
    </template>

    <template v-else-if="device">
      <div>
        <DeviceDeveloper :device-id="device.id" :udid="device.udid" class="mb-4" />
        <!-- Compact device overview -->
        <section class="rounded-md border border-slate-200 bg-white p-4 shadow-sm dark:border-slate-800 dark:bg-slate-900">
          <div class="flex flex-wrap items-start justify-between gap-3 border-b border-slate-100 pb-3 dark:border-slate-800">
            <div class="min-w-0">
              <h1 class="truncate text-base font-semibold text-slate-900 dark:text-white">{{ deviceTitle }}</h1>
            </div>
            <div class="flex flex-wrap items-center justify-end gap-1.5">
              <span v-if="device.management_status === 'offline'" class="badge-gray">{{ $t('app.management.offline') }}</span>
              <span v-else class="badge-green">{{ $t('app.management.online') }}</span>
              <span :class="dnsStatusBadge(device.dns_status)">{{ dnsStatusLabel(device.dns_status) }}</span>
              <span v-if="device.vpn_suspected" class="badge-red">{{ $t('app.risk.vpn_suspected') }}</span>
              <span v-if="device.enrollment_status === 'removed'" class="badge-gray">{{ $t('app.enrollment.removed') }}</span>
            </div>
          </div>

          <dl class="mt-3 grid grid-cols-2 gap-x-4 gap-y-2 text-sm sm:grid-cols-3 xl:grid-cols-4">
            <div>
              <dt class="compact-label">{{ $t('device_detail.info.platform') }}</dt>
              <dd class="compact-value capitalize">{{ device.platform }}</dd>
            </div>
            <div>
              <dt class="compact-label">{{ $t('device_detail.info.model') }}</dt>
              <dd class="compact-value truncate" :title="device.model ?? undefined">{{ device.model ?? $t('device_detail.info.none') }}</dd>
            </div>
            <div>
              <dt class="compact-label">{{ $t('device_detail.info.os_version') }}</dt>
              <dd class="compact-value">{{ device.os_version ?? $t('device_detail.info.none') }}</dd>
            </div>
            <div>
              <dt class="compact-label">{{ $t('device_detail.info.enrolled') }}</dt>
              <dd class="compact-value">{{ formatDeviceDate(device.enrolled_at) }}</dd>
            </div>
            <div v-if="isDev && device.udid" class="min-w-0">
              <dt class="compact-label">{{ $t('device_detail.info.udid') }}</dt>
              <dd class="compact-value break-all text-xs">{{ device.udid }}</dd>
            </div>
            <div>
              <dt class="compact-label">{{ $t('device_detail.info.last_ip') }}</dt>
              <dd class="compact-value text-xs">{{ device.last_ip ?? $t('device_detail.info.none') }}</dd>
            </div>
            <div>
              <dt class="compact-label">{{ $t('device_detail.info.ip_type') }}</dt>
              <dd class="compact-value">{{ ipTypeLabel(device.last_ip_type) }}</dd>
            </div>
            <div>
              <dt class="compact-label">{{ $t('device_detail.info.asn') }}</dt>
              <dd class="compact-value text-xs">{{ device.last_asn ?? $t('device_detail.info.none') }}</dd>
            </div>
            <div>
              <dt class="compact-label">{{ $t('device_detail.info.last_dns') }}</dt>
              <dd class="compact-value" :title="timestampTitle(device.last_dns_at)">{{ fmtRelative(device.last_dns_at) }}</dd>
            </div>
          </dl>

          <div class="mt-3 flex flex-wrap items-center gap-x-5 gap-y-2 border-t border-slate-100 pt-2 text-xs dark:border-slate-800">
            <span class="text-slate-500 dark:text-slate-400">{{ $t('device_detail.info.last_checkin') }} <strong class="font-semibold text-slate-800 dark:text-slate-200" :title="timestampTitle(lastCheckinTimestamp(device))">{{ fmtRelative(lastCheckinTimestamp(device)) }}</strong></span>
            <span v-if="device.protection_health" :class="device.protection_health.overall === 'healthy' ? 'badge-green' : 'badge-red'">
              {{ $t(`device_detail.protection.overall.${device.protection_health.overall}`) }}
            </span>
          </div>
        </section>
      </div>

      <DeviceOperationStatus :device-id="id" kind="lock" />
      <DeviceOperationStatus v-if="device.platform === 'android'" :device-id="id" kind="screen_time" />
      <!-- Permanent cleanup is intentionally separate from teacher unenroll. -->
      <section
        v-if="isDev && device.enrollment_status === 'removed'"
        class="space-y-2 rounded-md border border-rose-200 bg-rose-50 p-3 shadow-sm dark:border-rose-900/50 dark:bg-rose-950/20 md:p-4"
      >
        <div>
          <h3 class="text-xs font-semibold text-rose-700 dark:text-rose-300 uppercase tracking-wider">
            {{ $t('device_detail.purge.title') }}
          </h3>
          <p class="mt-1 text-sm text-rose-700/80 dark:text-rose-300/80">
            {{ $t('device_detail.purge.description') }}
          </p>
        </div>
        <OverflowMenu :label="$t('refinement.actions_for', { name: deviceTitle })" :items="[{ id: 'delete', label: $t('device_detail.purge.button'), destructive: true, disabled: purging }]" @select="purgeDevice" />
      </section>

      <RemoteDevControls v-if="isDev && device.platform === 'android' && device.enrollment_status !== 'removed'" :key="device.id" :device-id="device.id" :blocked="!!device.dev_portal_blocked" />
      <!-- Dev-only: dev portal access control -->
      <section
        v-if="isDev && device.platform === 'android'"
        class="space-y-2 rounded-md border border-slate-200 bg-white p-3 shadow-sm dark:border-slate-800 dark:bg-slate-900"
      >
        <div class="flex items-center justify-between gap-2 border-b border-slate-100 pb-2 dark:border-slate-800">
          <div>
            <h3 class="compact-heading">
              {{ $t('device_detail.dev_portal.title') }}
            </h3>
            <p class="mt-1 text-xs text-slate-400">
              {{ $t('device_detail.dev_portal.description') }}
            </p>
          </div>
          <button
            @click="toggleDevPortalBlock"
            :disabled="togglingDevPortal"
            class="text-xs font-semibold px-3 py-1.5 rounded-md border transition-colors disabled:opacity-50"
            :class="device.dev_portal_blocked
              ? 'text-emerald-600 dark:text-emerald-400 border-emerald-300 dark:border-emerald-700 hover:bg-emerald-50 dark:hover:bg-emerald-900/20'
              : 'text-rose-600 dark:text-rose-400 border-rose-300 dark:border-rose-700 hover:bg-rose-50 dark:hover:bg-rose-900/20'"
          >
            {{ togglingDevPortal
              ? $t('device_detail.dev_portal.saving')
              : (device.dev_portal_blocked
                  ? $t('device_detail.dev_portal.unblock')
                  : $t('device_detail.dev_portal.block')) }}
          </button>
        </div>
        <p
          class="text-sm font-medium"
          :class="device.dev_portal_blocked ? 'text-rose-600 dark:text-rose-400' : 'text-emerald-600 dark:text-emerald-400'"
        >
          {{ device.dev_portal_blocked
            ? $t('device_detail.dev_portal.blocked_status')
            : $t('device_detail.dev_portal.allowed_status') }}
        </p>
      </section>

      <div class="grid items-start gap-3 lg:grid-cols-2">
        <section
          v-if="device.platform === 'android'"
          class="min-w-0 rounded-md border border-slate-200 bg-white p-4 shadow-sm dark:border-slate-800 dark:bg-slate-900"
        >
          <div class="flex flex-wrap items-start justify-between gap-2 border-b border-slate-100 pb-3 dark:border-slate-800">
            <div>
              <h2 class="compact-heading">
                {{ $t('device_detail.protection.title') }}
              </h2>
              <p class="mt-1 text-xs text-slate-400" :title="timestampTitle(device.protection_health_reported_at)">{{ device.protection_health_reported_at ? $t('device_detail.protection.reported', { time: fmtRelative(device.protection_health_reported_at) }) : $t('device_detail.protection.not_reported') }}</p>
            </div>
            <span v-if="protectionIssues.length" class="badge-red">{{ protectionIssueLabel(protectionIssues.length) }}</span>
          </div>

          <div v-if="!device.protection_health" class="pt-3 text-sm text-slate-500 dark:text-slate-400">
            {{ $t('device_detail.protection.compatibility') }}
          </div>
          <div v-else class="grid gap-3 pt-3">
            <div v-if="protectionIssues.length" class="rounded-md border border-rose-200 bg-rose-50/70 p-3 dark:border-rose-800/40 dark:bg-rose-900/10">
              <p class="text-xs font-semibold uppercase tracking-wider text-rose-700 dark:text-rose-400">{{ $t('device_detail.protection.issues_title') }}</p>
              <div class="mt-2 space-y-2">
                <div v-for="check in protectionIssues" :key="check.key" class="flex gap-2">
                  <span class="mt-1 h-2 w-2 shrink-0 rounded-full bg-rose-500" aria-hidden="true"></span>
                  <div class="min-w-0">
                    <p class="text-xs font-semibold text-slate-800 dark:text-slate-100">{{ check.label }}</p>
                    <p class="text-sm font-bold text-rose-700 dark:text-rose-400">{{ check.value }}</p>
                    <p v-if="check.key === 'android_profile_count' && device.protection_health.android_profile_count !== undefined && device.protection_health.android_profile_count > 1" class="mt-1 text-xs leading-4 text-rose-700/80 dark:text-rose-300/80">
                      {{ $t('device_detail.protection.android_profile_warning') }}
                    </p>
                  </div>
                </div>
              </div>
            </div>

            <div class="rounded-md border border-emerald-200 bg-emerald-50/60 p-3 dark:border-emerald-800/40 dark:bg-emerald-900/10">
              <p class="text-xs font-semibold text-emerald-700 dark:text-emerald-400">✓ {{ $t('device_detail.protection.active_count', { count: healthyProtectionChecks.length }) }}</p>
              <div class="mt-2 flex flex-wrap gap-1.5">
                <span v-for="check in healthyProtectionChecks" :key="check.key" class="inline-flex max-w-full items-center gap-1 rounded-full border border-emerald-200 bg-white/70 px-2 py-1 text-xs text-emerald-800 dark:border-emerald-800/50 dark:bg-slate-900/40 dark:text-emerald-300" :title="`${check.label}: ${check.value}`">
                  <span aria-hidden="true">✓</span>
                  <span class="truncate">{{ check.label }}</span>
                  <span class="text-emerald-700/70 dark:text-emerald-300/70">· {{ check.value }}</span>
                </span>
              </div>
            </div>
          </div>
        </section>
        <IncidentSummary :device-id="id" />
      </div>

      <div class="grid items-start gap-3 lg:grid-cols-2">
        <VpnRecoveryPanel v-if="device.platform === 'android' && device.enrollment_status === 'enrolled'" :device-id="device.id" :health="device.protection_health?.vpn_recovery" :reported-at="device.protection_health_reported_at" :dev="isDev" />
        <DnsRetryPanel v-if="showDnsRetry && device.enrollment_status === 'enrolled'" :device-id="device.id" :degraded="true" :dev="isDev" />
        <!-- Remote management -->
        <section class="rounded-md border border-slate-200 bg-white p-4 shadow-sm dark:border-slate-800 dark:bg-slate-900">
          <div class="flex items-center justify-between gap-2 border-b border-slate-100 pb-3 dark:border-slate-800">
            <h2 class="compact-heading">{{ $t('device_detail.remote.title') }}</h2>
            <span v-if="device.platform === 'android'" class="text-xs font-semibold">{{ $t(`secure_lock.${androidLockStatus}`) }}</span>
            <span v-else-if="device.locked_until && isCurrentlyLocked(device.locked_until)" class="badge-red">{{ $t('device_detail.remote.locked') }}</span>
          </div>
          <p v-if="device.platform === 'android'" class="mt-2 text-xs text-slate-500">{{ $t('secure_lock.health_explanation') }}</p>
          <template v-if="device.locked_until && (device.platform === 'android' || isCurrentlyLocked(device.locked_until))">
            <div class="mt-3 flex items-center gap-2 rounded-md border border-rose-100 bg-rose-50 px-3 py-2 text-xs font-medium text-rose-700 dark:border-rose-800/30 dark:bg-rose-900/10 dark:text-rose-400">
              <svg xmlns="http://www.w3.org/2000/svg" class="h-4 w-4 shrink-0" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M12 15v2m-6 4h12a2 2 0 002-2v-6a2 2 0 00-2-2H6a2 2 0 00-2 2v6a2 2 0 002 2zm10-10V7a4 4 0 00-8 0v4h8z" />
              </svg>
              <span v-if="device.platform === 'android'">{{ $t('device_detail.remote.until_unlocked') }}</span>
              <span v-else>{{ $t('device_detail.remote.locked_until', { time: fmtDate(device.locked_until) }) }}</span>
            </div>
            <button @click="unlockDevice" :disabled="locking" class="btn-secondary mt-2 w-full py-1.5 text-xs">
              {{ locking ? $t('device_detail.remote.unlocking') : $t('device_detail.remote.unlock') }}
            </button>
          </template>
          <template v-else>
            <div class="mt-3 space-y-2">
              <select
                v-if="device.platform !== 'android'"
                v-model="lockDuration"
                class="w-full rounded-md border border-slate-300 bg-white px-2.5 py-1.5 text-xs text-slate-900 shadow-sm outline-none transition-shadow focus:border-blue-500 focus:ring-2 focus:ring-brand-500/50 dark:border-slate-600 dark:bg-slate-800 dark:text-white"
              >
                <option :value="0">{{ $t('device_detail.remote.until_unlocked') }}</option>
                <option :value="15">{{ $t('device_detail.remote.durations.m15') }}</option>
                <option :value="30">{{ $t('device_detail.remote.durations.m30') }}</option>
                <option :value="60">{{ $t('device_detail.remote.durations.h1') }}</option>
                <option :value="120">{{ $t('device_detail.remote.durations.h2') }}</option>
                <option :value="240">{{ $t('device_detail.remote.durations.h4') }}</option>
              </select>
              <p v-if="device.platform === 'android'" class="text-xs text-slate-500">{{ $t('device_detail.remote.until_unlocked') }}</p>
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
                  <svg xmlns="http://www.w3.org/2000/svg" class="h-4 w-4" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                    <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M4 16v1a3 3 0 003 3h10a3 3 0 003-3v-1m-4-8l-4-4m0 0L8 8m4-4v12" />
                  </svg>
                </button>
                <input type="file" ref="fileInput" class="hidden" accept="image/png,image/jpeg,image/gif,image/webp" @change="handleFileUpload" :disabled="uploadingLockImage" />
              </div>
              <button
                @click="lockDevice"
                :disabled="locking"
                class="btn-primary w-full bg-rose-600 py-1.5 text-xs hover:bg-rose-700"
              >{{ locking ? $t('device_detail.remote.locking') : $t('device_detail.remote.lock_device') }}</button>
            </div>
          </template>
        </section>
      </div>

      <div class="grid items-start gap-4 xl:grid-cols-2">
      <!-- Android server-verified Play Integrity (separate trust source) -->
      <section
        v-if="device.platform === 'android'"
        class="order-2 rounded-md border border-slate-200 bg-white p-4 shadow-sm dark:border-slate-800 dark:bg-slate-900"
      >
        <div class="flex items-center justify-between gap-2 border-b border-slate-100 pb-3 dark:border-slate-800">
          <h2 class="compact-heading">{{ $t('device_detail.integrity.title') }}</h2>
          <span v-if="integrity" :class="integrityBadge">{{ integrityStateLabel(integrity.state) }}</span>
        </div>

        <div v-if="!integrity" class="pt-3 text-sm text-slate-500 dark:text-slate-400">
          {{ $t('device_detail.integrity.never_ran') }}
        </div>
        <dl v-else class="grid grid-cols-2 gap-x-4 gap-y-2 pt-3 text-sm sm:grid-cols-3 xl:grid-cols-5">
          <div>
            <dt class="compact-label">{{ $t('device_detail.integrity.app_label') }}</dt>
            <dd class="mt-0.5 font-semibold" :class="integrity.app_recognition_verdict === 'PLAY_RECOGNIZED' ? 'text-emerald-700 dark:text-emerald-400' : 'text-rose-700 dark:text-rose-400'">
              {{ appRecognitionLabel(integrity.app_recognition_verdict) }}
            </dd>
          </div>
          <div>
            <dt class="compact-label">{{ $t('device_detail.integrity.device_label') }}</dt>
            <dd class="mt-0.5 font-semibold" :class="integrityStateColor(integrity.state)">
              {{ $t(`device_detail.integrity.states.${integrity.state}`, integrity.state) }}
            </dd>
          </div>
          <div>
            <dt class="compact-label">{{ $t('device_detail.integrity.last_verified') }}</dt>
            <dd class="mt-0.5 font-medium text-slate-900 dark:text-slate-100" :title="timestampTitle(integrity.last_success_at)">
              {{ fmtRelative(integrity.last_success_at) }}
            </dd>
          </div>
          <div v-if="integrity.last_error_category || integrity.last_attempted_at">
            <dt class="compact-label">{{ $t('device_detail.integrity.error_category') }}</dt>
            <dd class="mt-0.5 text-sm" :class="integrity.last_error_category ? 'text-amber-700 dark:text-amber-400' : 'text-slate-900 dark:text-slate-100'">
              {{ integrityErrorLabel(integrity.last_error_category) }}
            </dd>
          </div>
          <div v-if="integrity.last_attempted_at">
            <dt class="compact-label">{{ $t('device_detail.integrity.last_attempted') }}</dt>
            <dd class="mt-0.5 font-medium text-slate-900 dark:text-slate-100" :title="timestampTitle(integrity.last_attempted_at)">{{ fmtRelative(integrity.last_attempted_at) }}</dd>
          </div>
        </dl>
        <p
          v-if="integrity?.state === 'untrusted'"
          class="mt-3 text-xs text-rose-600 dark:text-rose-400"
        >{{ $t('device_detail.integrity.untrusted_note') }}</p>
        <p
          v-else-if="integrity?.state === 'unavailable'"
          class="mt-3 text-xs text-amber-600 dark:text-amber-400"
        >{{ $t('device_detail.integrity.unavailable_note') }}</p>
      </section>


      <!-- Android screen time -->
      <section
        v-if="device.platform === 'android'"
        class="card order-1 min-w-0 xl:col-span-2"
        :aria-busy="screenTimeLoading || screenTimeRefreshing"
      >
        <div class="flex flex-wrap items-center justify-between gap-2 border-b border-slate-100 pb-3 dark:border-slate-800">
          <div class="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1">
            <h2 class="compact-heading">{{ $t('device_detail.screen_time.title') }}</h2>
            <span v-if="screenTime?.snapshot" class="text-xs text-slate-400" :title="screenTimeSnapshotTitle">{{ screenTimeSnapshotFreshness }}</span>
            <span v-if="screenTimeRefreshing" class="text-xs font-medium text-brand-600 dark:text-blue-400">· {{ $t('device_detail.screen_time.refreshing') }}</span>
          </div>
          <button type="button" class="btn-secondary px-3 py-1.5 text-xs" :disabled="requestingScreenTime || !!screenTime?.pending_request" @click="requestScreenTimeFromUi">
            {{ requestingScreenTime ? $t('device_detail.screen_time.requesting') : $t('device_detail.screen_time.refresh') }}
          </button>
        </div>

        <div v-if="screenTimeRequestFailed" class="mt-3 flex flex-wrap items-center justify-between gap-2 rounded-md border border-amber-200 bg-amber-50 px-3 py-2 text-xs text-amber-800 dark:border-amber-800/50 dark:bg-amber-950/20 dark:text-amber-200" role="alert">
          <span>{{ $t('device_detail.screen_time.err_request') }}</span>
          <button type="button" class="btn-secondary px-2.5 py-1 text-xs" :disabled="requestingScreenTime" @click="requestScreenTimeFromUi">{{ $t('device_detail.screen_time.retry') }}</button>
        </div>

        <div v-if="screenTimeLoading && !screenTime" class="mt-3 flex items-center gap-2 rounded-md border border-dashed border-slate-200 px-3 py-3 text-sm text-slate-500 dark:border-slate-700 dark:text-slate-400" role="status">
          <span class="skeleton h-2 w-2 rounded-full"></span>
          {{ requestingScreenTime ? $t('device_detail.screen_time.requesting_current') : $t('device_detail.screen_time.loading') }}
        </div>
        <div v-else class="mt-3 space-y-3">
          <div v-if="screenTimeState !== 'idle' && screenTimeState !== 'completed'" class="flex flex-wrap items-center gap-x-2 gap-y-1 rounded-md border px-3 py-2 text-sm" :class="screenTimeStateClass">
            <span class="font-semibold">{{ $t(`device_detail.screen_time.states.${screenTimeState}`) }}</span>
            <span v-if="screenTime?.pending_request" class="text-xs opacity-75">{{ $t('device_detail.screen_time.expires', { time: fmtDate(screenTime.pending_request.expires_at) }) }}</span>
          </div>

          <div v-if="screenTime?.snapshot" class="space-y-3">
            <div class="flex flex-wrap items-end gap-x-8 gap-y-2">
              <div v-if="!screenTimeChartItems.length">
                <p class="text-3xl font-bold tabular-nums text-slate-900 dark:text-white">{{ fmtDuration(screenTime.snapshot.total_foreground_ms) }}</p>
                <p class="text-xs text-slate-400">{{ $t('device_detail.screen_time.total_usage') }}</p>
              </div>
              <div>
                <p class="text-xl font-semibold tabular-nums text-slate-900 dark:text-white">{{ sortedScreenTimeEntries.length }}</p>
                <p class="text-xs text-slate-400">{{ $t('device_detail.screen_time.apps_used') }}</p>
              </div>
              <span v-if="screenTime.snapshot.device_timezone" class="badge-gray sm:ml-auto">{{ screenTime.snapshot.device_timezone }}</span>
            </div>
            <div v-if="screenTimeChartItems.length" class="grid min-w-0 items-start gap-3 xl:grid-cols-[minmax(0,1.15fr)_minmax(18rem,0.85fr)]">
              <div class="min-w-0">
                <ScreenTimePie
                  :items="screenTimeChartItems"
                  :labels="screenTimeChartLabels"
                  :selected-id="selectedScreenTimeChartId"
                  :format-duration="fmtDuration"
                  @select="selectScreenTimeChartItem"
                />
                <div class="mt-3 flex flex-wrap items-center justify-between gap-2 border-t border-slate-200 pt-2 text-xs dark:border-slate-700">
                  <p aria-live="polite" class="min-w-0 break-words font-medium text-slate-600 dark:text-slate-300">
                    <template v-if="selectedScreenTimeChartItem">
                      {{ $t('device_detail.screen_time.analytics.selected') }}: {{ selectedScreenTimeChartItem.label }}
                    </template>
                    <template v-else>{{ $t('device_detail.screen_time.analytics.all_apps') }}</template>
                  </p>
                  <button v-if="selectedScreenTimeChartItem" type="button" class="btn-secondary px-2.5 py-1 text-xs" @click="clearScreenTimeChartSelection">
                    {{ $t('device_detail.screen_time.analytics.clear') }} · {{ $t('device_detail.screen_time.analytics.all_apps') }}
                  </button>
                </div>
              </div>

              <div class="max-h-80 min-w-0 overflow-auto rounded-md border border-slate-200 dark:border-slate-800">
                <table class="w-full table-fixed text-left text-sm">
                  <thead class="sticky top-0 bg-slate-50 text-xs uppercase tracking-wider text-slate-500 dark:bg-slate-800/95 dark:text-slate-400">
                    <tr><th class="px-3 py-2">{{ $t('device_detail.screen_time.app') }}</th><th class="px-3 py-2 text-right">{{ $t('device_detail.screen_time.foreground') }}</th></tr>
                  </thead>
                  <tbody class="divide-y divide-slate-100 dark:divide-slate-800/50">
                    <tr v-for="entry in visibleScreenTimeEntries" :key="entry.package_name">
                      <td class="px-3 py-2"><p class="truncate font-medium text-slate-800 dark:text-slate-200" :title="screenTimeEntryLabel(entry)">{{ screenTimeEntryLabel(entry) }}</p><p v-if="screenTimeEntryLabel(entry) !== entry.package_name" class="truncate text-xs text-slate-400" :title="entry.package_name">{{ entry.package_name }}</p></td>
                      <td class="px-3 py-2 text-right font-semibold text-slate-700 dark:text-slate-300">{{ fmtDuration(entry.foreground_ms) }}</td>
                    </tr>
                  </tbody>
                </table>
                <p v-if="!visibleScreenTimeEntries.length" class="p-3 text-sm text-slate-500" role="status">{{ $t('device_detail.screen_time.analytics.empty') }}</p>
              </div>
            </div>
            <p v-else class="text-sm text-slate-500 dark:text-slate-400">{{ $t('device_detail.screen_time.no_usage') }}</p>
          </div>
          <p v-else-if="requestingScreenTime" class="rounded-md border border-dashed border-slate-200 px-3 py-3 text-sm text-slate-500 dark:border-slate-700 dark:text-slate-400">{{ $t('device_detail.screen_time.requesting_current') }}</p>
          <p v-else-if="!screenTime?.pending_request" class="text-sm text-slate-500 dark:text-slate-400">{{ $t('device_detail.screen_time.empty') }}</p>
        </div>
      </section>
      <BrowsingActivityPanel
        v-if="device.platform === 'android'"
        :device-id="id"
        :limited-visibility="browsingVisibilityLimited"
        class="order-2 xl:col-span-2"
      />
      <UserSwitchPanel
        v-if="device.platform === 'android'"
        :summary="userSwitchHistory"
        :loading="userSwitchLoading"
        :error="userSwitchError"
        :now="relativeNow"
        class="order-3"
        @retry="fetchUserSwitchHistory"
      />
      </div>


      <!-- iOS management status (MDM-installed profiles, inventory, apps) -->
      <section
        v-if="device && device.platform === 'ios'"
        class="space-y-3 rounded-md border border-slate-200 bg-white p-4 shadow-sm dark:border-slate-800 dark:bg-slate-900"
      >
        <div class="flex flex-wrap items-start justify-between gap-2 border-b border-slate-100 pb-2 dark:border-slate-800">
          <div>
            <h3 class="text-xs font-semibold text-slate-500 dark:text-slate-400 uppercase tracking-wider">
              {{ $t('device_detail.ios.title') }}
            </h3>
            <p class="mt-1 text-xs text-slate-400">{{ $t('device_detail.ios.description') }}</p>
          </div>
          <span :class="iosMdmBadge">{{ iosMdmLabel }}</span>
        </div>

        <div class="grid grid-cols-1 gap-2 sm:grid-cols-2 lg:grid-cols-3">
          <div class="rounded-md border px-4 py-3">
            <p class="text-xs font-semibold text-slate-700 dark:text-slate-200">{{ $t('device_detail.ios.last_mdm_contact') }}</p>
            <p class="mt-1 text-sm font-medium text-slate-900 dark:text-slate-100" :title="timestampTitle(device.ios?.last_mdm_contact)">
              {{ fmtRelative(device.ios?.last_mdm_contact) }}
            </p>
          </div>
          <div class="rounded-md border px-4 py-3">
            <p class="text-xs font-semibold text-slate-700 dark:text-slate-200">{{ $t('device_detail.ios.os_version') }}</p>
            <p class="mt-1 text-sm font-medium text-slate-900 dark:text-slate-100">{{ device.ios?.os_version ?? $t('device_detail.info.none') }}</p>
          </div>
          <div class="rounded-md border px-4 py-3">
            <p class="text-xs font-semibold text-slate-700 dark:text-slate-200">{{ $t('device_detail.info.model') }}</p>
            <p class="mt-1 text-sm font-medium text-slate-900 dark:text-slate-100">{{ device.ios?.model ?? $t('device_detail.info.none') }}</p>
          </div>
          <div class="rounded-md border px-4 py-3">
            <p class="text-xs font-semibold text-slate-700 dark:text-slate-200">{{ $t('device_detail.ios.battery') }}</p>
            <p class="mt-1 text-sm font-medium text-slate-900 dark:text-slate-100">{{ iosBatteryLabel }}</p>
          </div>
          <div class="rounded-md border px-4 py-3">
            <p class="text-xs font-semibold text-slate-700 dark:text-slate-200">{{ $t('device_detail.ios.available_storage') }}</p>
            <p class="mt-1 text-sm font-medium text-slate-900 dark:text-slate-100">{{ iosStorageLabel }}</p>
          </div>
          <div class="rounded-md border px-4 py-3">
            <p class="text-xs font-semibold text-slate-700 dark:text-slate-200">{{ $t('device_detail.ios.inventory_timestamp') }}</p>
            <p class="mt-1 text-sm font-medium text-slate-900 dark:text-slate-100" :title="timestampTitle(device.ios?.inventory_timestamp)">
              {{ device.ios?.inventory_timestamp ? fmtRelative(device.ios.inventory_timestamp) : iosStateLabel(device.ios?.inventory_state) }}
            </p>
          </div>
          <div class="rounded-md border px-4 py-3">
            <p class="text-xs font-semibold text-slate-700 dark:text-slate-200">{{ $t('device_detail.ios.profiles_state') }}</p>
            <p class="mt-1 text-sm font-medium text-slate-900 dark:text-slate-100">{{ iosStateLabel(device.ios?.profiles_state) }}</p>
          </div>
          <div class="rounded-md border px-4 py-3">
            <p class="text-xs font-semibold text-slate-700 dark:text-slate-200">{{ $t('device_detail.ios.apps_state') }}</p>
            <p class="mt-1 text-sm font-medium text-slate-900 dark:text-slate-100">
              {{ iosAppsRefreshing ? $t('device_detail.ios.refreshing') : iosStateLabel(device.ios?.apps_state) }}
            </p>
          </div>
          <div class="rounded-md border px-4 py-3">
            <p class="text-xs font-semibold text-slate-700 dark:text-slate-200">{{ $t('device_detail.ios.dns_state') }}</p>
            <p class="mt-1 text-sm font-medium text-slate-900 dark:text-slate-100">
              {{ iosStateLabel(device.ios?.dns_state) }}
              <span v-if="device.ios?.dns_last_activity" class="block text-xs font-normal text-slate-500" :title="timestampTitle(device.ios.dns_last_activity)">{{ fmtRelative(device.ios.dns_last_activity) }}</span>
            </p>
          </div>
          <div
            class="rounded-md border px-4 py-3"
            :class="privateRelayAttemptIsRecent ? 'border-amber-200 bg-amber-50 dark:border-amber-800/40 dark:bg-amber-900/10' : ''"
          >
            <p class="text-xs font-semibold text-slate-700 dark:text-slate-200">{{ $t('device_detail.ios.private_relay') }}</p>
            <p
              class="mt-1 text-sm font-bold"
              :class="privateRelayAttemptIsRecent ? 'text-amber-700 dark:text-amber-400' : 'text-slate-700 dark:text-slate-300'"
            >
              {{
                privateRelayAttemptState === 'recent'
                  ? $t('device_detail.ios.private_relay_recent_attempt_detected')
                  : privateRelayAttemptState === 'previous'
                    ? $t('device_detail.ios.private_relay_attempt_detected_previously')
                    : $t('device_detail.ios.private_relay_no_attempt_detected')
              }}
            </p>
            <p
              v-if="device.last_private_relay_attempt_at"
              class="mt-1 text-xs"
              :class="privateRelayAttemptIsRecent ? 'text-amber-700 dark:text-amber-400' : 'text-slate-500 dark:text-slate-400'"
            >
              {{ $t('device_detail.ios.private_relay_last_detected', { time: fmtDate(device.last_private_relay_attempt_at) }) }}
            </p>
          </div>
        </div>

        <IOSCompliancePanel :key="device.id" :device-id="device.id" />

        <IOSProfileIntegrityPanel :key="device.id" :device-id="device.id" />

        <div class="flex flex-wrap gap-2">
          <button class="btn-secondary" :disabled="iosWorking" @click="refreshIOSStatus">
            {{ iosWorking ? $t('device_detail.ios.working') : $t('device_detail.ios.refresh_status') }}
          </button>
          <button class="btn-secondary" :disabled="iosAppsWorking || iosAppsRefreshing" @click="refreshIOSApps">
            {{ iosAppsWorking
              ? $t('device_detail.ios.working')
              : (iosAppsRefreshing ? $t('device_detail.ios.refreshing') : $t('device_detail.ios.refresh_apps')) }}
          </button>
        </div>

        <DeviceOperationStatus :device-id="id" kind="ios_inventory" />
        <DeviceOperationStatus :device-id="id" kind="ios_status" />
        <p v-if="inventoryReadError" role="status" class="text-xs text-amber-700">{{ $t('device_detail.ios.err_apps') }}</p>
        <p v-if="inventoryUnconfirmed" role="status" class="text-xs text-amber-700">{{ $t('device_operations.observation_ended') }}</p>
        <p v-if="inventoryCapturedAt" class="text-xs text-slate-500">{{ new Date(inventoryCapturedAt).toLocaleString() }}</p>
        <div v-if="iosAppsVisible">
          <p class="text-xs font-semibold text-slate-500 dark:text-slate-400 uppercase tracking-wider mb-2">{{ $t('device_detail.ios.apps_title') }}</p>
          <p
            v-if="iosAppsRefreshing && iosApps.length"
            class="mb-2 text-xs text-slate-500 dark:text-slate-400"
            role="status"
          >{{ $t('device_detail.ios.showing_cached_apps') }}</p>
          <div v-if="iosAppsLoading" class="skeleton h-16 w-full rounded-md"></div>
          <div v-else-if="!iosApps.length" class="text-sm text-slate-500 dark:text-slate-400">
            {{ iosAppsRefreshing
              ? $t('device_detail.ios.refreshing')
              : (iosInfo?.apps_state === 'success' ? $t('device_detail.ios.apps_empty') : $t('device_detail.ios.apps_none')) }}
          </div>
          <ul v-else class="divide-y divide-slate-100 dark:divide-slate-800 border border-slate-200 dark:border-slate-800 rounded-md">
            <li v-for="app in iosApps" :key="app.bundle_id" class="flex items-center justify-between gap-3 px-4 py-2 text-sm">
              <span class="font-medium text-slate-900 dark:text-slate-100">
                {{ app.name }}
                <span class="text-xs text-slate-400">{{ app.bundle_id }}</span>
              </span>
              <span class="text-xs text-slate-500 dark:text-slate-400">{{ app.version ?? $t('device_detail.info.none') }}</span>
            </li>
          </ul>
        </div>
      </section>

      <div class="grid items-start gap-4 xl:grid-cols-[minmax(0,1.1fr)_minmax(0,0.9fr)]">
        <!-- DNS statistics -->
        <IOSRelayPanel v-if="device?.platform === 'ios'" :device-id="device.id" />

        <section v-if="dnsStats" class="rounded-md border border-slate-200 bg-white p-4 shadow-sm dark:border-slate-800 dark:bg-slate-900">
          <div class="flex items-center justify-between gap-2 border-b border-slate-100 pb-3 dark:border-slate-800">
            <h2 class="compact-heading">{{ $t('device_detail.stats.title') }}</h2>
          </div>
          <div class="mt-3 grid grid-cols-3 divide-x divide-slate-200 rounded-md border border-slate-200 dark:divide-slate-800 dark:border-slate-800">
            <div class="px-2 py-2.5 text-center sm:px-3">
              <p class="text-lg font-bold tabular-nums text-slate-900 dark:text-white">{{ dnsStats.total.toLocaleString() }}</p>
              <p class="compact-label mt-0.5">{{ $t('device_detail.stats.total') }}</p>
            </div>
            <div class="px-2 py-2.5 text-center sm:px-3">
              <p class="text-lg font-bold tabular-nums text-rose-600 dark:text-rose-400">{{ dnsStats.blocked.toLocaleString() }}</p>
              <p class="compact-label mt-0.5">{{ $t('device_detail.stats.blocked') }}</p>
            </div>
            <div class="px-2 py-2.5 text-center sm:px-3">
              <p class="text-lg font-bold tabular-nums text-slate-900 dark:text-white">{{ blockRate }}%</p>
              <p class="compact-label mt-0.5">{{ $t('device_detail.stats.rate') }}</p>
            </div>
          </div>

          <div v-if="dnsStats.top_domains.length" class="mt-3 overflow-hidden rounded-md border border-slate-200 dark:border-slate-800">
            <div class="flex flex-wrap items-center justify-between gap-2 border-b border-slate-100 bg-slate-50 px-3 py-2 dark:border-slate-800 dark:bg-slate-800/50">
              <p class="text-[10px] font-semibold uppercase tracking-wider text-slate-500 dark:text-slate-400">{{ $t('device_detail.stats.top_domains') }}</p>
              <button
                v-if="dnsStats.top_domains.length > DNS_OVERVIEW_LIMIT || dnsDomainsExpanded"
                type="button"
                class="text-xs font-semibold text-brand-700 hover:text-brand-800 dark:text-blue-400 dark:hover:text-brand-200"
                @click="dnsDomainsExpanded = !dnsDomainsExpanded"
              >{{ dnsDomainsExpanded ? $t('device_detail.stats.show_less') : $t('device_detail.stats.view_all_domains') }}</button>
            </div>
            <div class="overflow-x-auto">
              <table class="w-full text-left text-xs">
                <thead class="border-b border-slate-100 text-[10px] uppercase tracking-wider text-slate-500 dark:border-slate-800 dark:text-slate-400">
                  <tr>
                    <th class="px-3 py-2">{{ $t('device_detail.stats.domain') }}</th>
                    <th class="px-3 py-2 text-right">{{ $t('device_detail.stats.queries') }}</th>
                    <th class="px-3 py-2 text-right">{{ $t('device_detail.stats.blocked') }}</th>
                    <th class="px-3 py-2 text-right">{{ $t('device_detail.stats.rate') }}</th>
                  </tr>
                </thead>
                <tbody class="divide-y divide-slate-100 dark:divide-slate-800/50">
                  <tr v-for="d in visibleTopDomains" :key="d.domain" class="hover:bg-slate-50 dark:hover:bg-slate-800/40">
                    <td class="max-w-[16rem] truncate px-3 py-2 font-medium text-slate-700 dark:text-slate-300" :title="d.domain">{{ d.domain }}</td>
                    <td class="px-3 py-2 text-right tabular-nums text-slate-700 dark:text-slate-300">{{ d.count.toLocaleString() }}</td>
                    <td class="px-3 py-2 text-right tabular-nums" :class="d.blocked_count ? 'text-rose-600 dark:text-rose-400' : 'text-slate-500 dark:text-slate-400'">{{ d.blocked_count.toLocaleString() }}</td>
                    <td class="px-3 py-2 text-right tabular-nums text-slate-600 dark:text-slate-300">{{ d.count ? ((d.blocked_count / d.count) * 100).toFixed(1) : '0.0' }}%</td>
                  </tr>
                </tbody>
              </table>
            </div>
          </div>
        </section>

        <p v-if="dnsFeedResource.error.value || dnsFeedResource.snapshot.value && dnsFeedResource.stale.value" role="status" class="text-xs text-amber-700">{{ $t('app.data_stale') }}</p>
        <p v-if="dnsStatsResource.error.value || dnsStatsResource.snapshot.value && dnsStatsResource.stale.value" role="status" class="text-xs text-amber-700">{{ $t('home.analytics.incomplete') }}</p>
        <!-- Recent DNS logs stay useful without expanding the overview by 100 rows. -->
        <section class="rounded-md border border-slate-200 bg-white p-4 shadow-sm dark:border-slate-800 dark:bg-slate-900">
          <div class="flex items-center justify-between gap-2 border-b border-slate-100 pb-3 dark:border-slate-800">
            <h2 class="compact-heading">{{ $t('device_detail.logs.title') }}</h2>
            <span class="text-xs text-slate-400">{{ $t('device_detail.logs.recent') }}</span>
          </div>
          <div v-if="dnsLogs.length === 0" class="mt-3 rounded-md border border-dashed border-slate-200 px-3 py-4 text-center text-sm text-slate-500 dark:border-slate-700 dark:text-slate-400">{{ $t('device_detail.logs.empty') }}</div>
          <div v-else class="mt-3 overflow-x-auto rounded-md border border-slate-200 dark:border-slate-800">
            <table class="w-full min-w-[28rem] text-left text-xs">
              <thead class="border-b border-slate-200 bg-slate-50 text-[10px] uppercase tracking-wider text-slate-500 dark:border-slate-700/50 dark:bg-slate-800/50 dark:text-slate-400">
                <tr>
                  <th class="px-3 py-2">{{ $t('device_detail.logs.columns.time') }}</th>
                  <th class="px-3 py-2">{{ $t('device_detail.logs.columns.domain') }}</th>
                  <th class="px-3 py-2">{{ $t('device_detail.logs.columns.status') }}</th>
                </tr>
              </thead>
              <tbody class="divide-y divide-slate-100 dark:divide-slate-800/50">
                <tr v-for="l in visibleDnsLogs" :key="l.id" class="hover:bg-slate-50 dark:hover:bg-slate-800/40">
                  <td class="whitespace-nowrap px-3 py-2 text-slate-500 dark:text-slate-400">{{ formatDeviceLogTime(l.queried_at) }}</td>
                  <td class="max-w-[15rem] truncate px-3 py-2 font-medium text-slate-700 dark:text-slate-300" :title="l.domain">{{ l.domain }}</td>
                  <td class="px-3 py-2">
                    <div v-if="l.blocked" class="flex flex-wrap items-center gap-1.5">
                      <span class="badge-red">{{ $t('device_detail.logs.blocked') }}</span>
                      <span v-if="l.block_categories?.length" class="badge-yellow" :title="l.block_categories.map(category => $t(`blocks.categories.names.${category}`)).join(', ')">{{ $t(`blocks.categories.names.${l.block_categories[0]}`) }}</span>
                      <span v-else-if="l.block_reason === 'manual'" class="badge-gray">{{ $t('device_detail.logs.manual') }}</span>
                    </div>
                    <span v-else class="badge-green">{{ $t('device_detail.logs.allowed') }}</span>
                  </td>
                </tr>
              </tbody>
            </table>
          </div>
          <div v-if="dnsLogs.length > DNS_OVERVIEW_LIMIT || dnsCursor !== null || dnsLogsExpanded" class="mt-2 flex flex-wrap justify-center gap-2">
            <button v-if="!dnsLogsExpanded" type="button" class="btn-secondary px-3 py-1.5 text-xs" @click="expandDnsLogs">{{ $t('device_detail.logs.view_all') }}</button>
            <button v-else-if="dnsCursor !== null" type="button" class="btn-secondary px-3 py-1.5 text-xs" @click="loadMoreDns">{{ $t('device_detail.logs.load_more') }}</button>
            <button v-if="dnsLogsExpanded" type="button" class="px-3 py-1.5 text-xs font-semibold text-slate-500 hover:text-slate-800 dark:text-slate-400 dark:hover:text-slate-200" @click="dnsLogsExpanded = false">{{ $t('device_detail.logs.collapse') }}</button>
          </div>
        </section>
      </div>
    </template>
  </div>
</template>

<script setup lang="ts">
import RemoteDevControls from '../components/RemoteDevControls.vue'
import IOSRelayPanel from '../components/IOSRelayPanel.vue'
import OverflowMenu from '../components/OverflowMenu.vue'
import IncidentSummary from '../components/IncidentSummary.vue'
import { ref, computed, onMounted, onUnmounted, watch, toRaw } from 'vue'
import {acquireRefreshResource, useRefreshResource, useObservationWindow, currentResourceKey} from '../composables/useRefreshResource'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import api from '../api'
import { deviceLockRequest, secureLockStatus, type SecureLockHealth } from '../secureLock'
import ScreenTimePie from '../components/charts/ScreenTimePie.vue'
import BrowsingActivityPanel from '../components/BrowsingActivityPanel.vue'
import {isBrowsingVisibilityLimited} from '../browsingVisibility'
import UserSwitchPanel from '../components/UserSwitchPanel.vue'
import VpnRecoveryPanel from '../components/VpnRecoveryPanel.vue'
import DnsRetryPanel from '../components/DnsRetryPanel.vue'
import DeviceDeveloper from '../components/DeviceDeveloper.vue'
import type {VpnRecoveryHealth} from '../vpnRecovery'
import {dnsRetryAvailable} from '../dnsRetry'
import {
  buildScreenTimeChartItems,
  screenTimeDurationParts,
  screenTimeEntriesForSelection,
  screenTimeEntryLabel,
  sortScreenTimeEntries,
  type ScreenTimeEntry,
} from '../components/charts/screenTimeChartMath'
import { useWsStore } from '../stores/ws'
import { useAuthStore } from '../stores/auth'
import { useToast } from '../composables/useToast'
import { useConfirm } from '../composables/useConfirm'
import IOSProfileIntegrityPanel from '../components/IOSProfileIntegrityPanel.vue'
import IOSCompliancePanel from '../components/IOSCompliancePanel.vue'
import {useDeviceOperations, submitDeviceOperation, recoverDeviceOperationSubmission} from '../composables/useDeviceOperations'
import DeviceOperationStatus from '../components/DeviceOperationStatus.vue'
import { iosBatteryPercentage } from '../iosFormatting'
import { deviceDisplayName } from '../deviceDisplay'
import {
  formatDeviceDate,
  formatDeviceDateTime,
  formatDeviceLogTime,
  formatRelativeTime,
  type RelativeTimeLabels,
} from '../deviceDetailFormatting'
import { visibleOverviewItems } from '../deviceDetailCollections'
import { privateRelayAttemptStateFor } from '../privateRelayAttempt'
import { shouldAutoRequestScreenTime } from '../screenTimeRefresh'

import {
  isUserSwitchSummaryForDevice,
  mergeUserSwitchLiveSummary,
  normalizeUserSwitchHistory,
  type UserSwitchHistory,
} from '../userSwitches'

const route = useRoute()
const router = useRouter()
const id = route.params.id as string
const toast = useToast()
const confirm = useConfirm()
const { t } = useI18n()

interface Device {
  id: string; student_id: string; udid: string; platform: string
  name: string | null; model: string | null; os_version: string | null
  last_checkin: string | null; last_management_checkin: string | null; last_dns_at: string | null
  last_private_relay_attempt_at: string | null
  last_ip: string | null; last_asn: string | null
  last_ip_type: string | null; enrollment_status: 'enrolled' | 'removed'
  management_status: 'online' | 'offline'
  dns_status: 'active' | 'silent' | 'degraded' | 'unknown'
  vpn_suspected: boolean
  enrolled_at: string
  dev_portal_blocked?: boolean
  locked_until: string | null
  lock_revision: number
  command_delivery?: 'sent' | 'pending_reconciliation'
  protection_health: ProtectionHealth | null
  protection_health_reported_at: string | null
  integrity: DeviceIntegrity | null
  ios?: IOSDeviceStatus | null
}
interface ProtectionHealth {
  accessibility?: 'enabled' | 'disabled' | 'not_setup' | 'unknown'
  secure_lock?: SecureLockHealth
  vpn_recovery?: VpnRecoveryHealth
  vpn: 'active' | 'inactive' | 'unknown'
  device_admin: 'active' | 'inactive'
  notifications: 'allowed' | 'denied' | 'not_required'
  notification_access?: 'allowed' | 'denied' | 'unknown'
  android_profile_count?: number
  full_screen_intent: 'allowed' | 'denied' | 'not_required'
  private_dns: 'off' | 'opportunistic' | 'hostname' | 'unknown'
  usage_access?: 'allowed' | 'denied' | 'unknown'
  dns_protection?: 'monitored' | 'degraded'
  overlay_permission?: 'allowed' | 'denied' | 'unknown'
  overall: 'healthy' | 'degraded'
}
interface DeviceIntegrity {
  state: 'trusted' | 'untrusted' | 'unavailable' | 'unknown'
  app_recognition_verdict?: string | null
  device_integrity_verdicts?: string[]
  version_code?: number
  last_attempted_at?: string | null
  last_success_at?: string | null
  last_error_category?: string
  last_error_message?: string
}
interface IOSProfile {
  identifier: string
  display_name: string
  state: 'current' | 'missing' | 'outdated' | 'unknown'
  desired_revision: number
  observed_payload_identifier?: string | null
  observed_payload_uuid?: string | null
  observed_payload_version?: number | null
}
interface IOSDeviceStatus {
  mdm_state: string
  last_mdm_contact: string | null
  os_version?: string | null
  model?: string | null
  battery_level?: number | null
  available_storage?: number
  profiles: IOSProfile[]
  inventory_timestamp: string | null
  installed_apps_timestamp: string | null
  inventory_state: 'not_requested' | 'pending' | 'success' | 'failed'
  profiles_state: 'not_requested' | 'pending' | 'success' | 'failed'
  apps_state: 'not_requested' | 'pending' | 'success' | 'failed'
  dns_state: 'not_requested' | 'waiting' | 'healthy' | 'missing'
  dns_last_activity?: string | null
  management_removed: boolean
}
interface IOSApp { bundle_id: string; name: string; version: string | null; captured_at: string }
interface Alert { id: string; device_id: string; type: string; score: number }
interface DNSLog { id: number; domain: string; blocked: boolean; queried_at: string; block_reason?: 'manual' | 'category'; block_categories?: string[] }
interface DomainStat { domain: string; count: number; blocked_count: number }
interface DNSStats { total: number; blocked: number; top_domains: DomainStat[] }
interface ScreenTimeRequest { id: string; status: string; expires_at: string; requested_at: string }
interface ScreenTimeSnapshot { request_id: string; captured_at: string; completed_at?: string | null; device_timezone?: string; total_foreground_ms: number; entries: ScreenTimeEntry[] }
interface ScreenTimeResult { request_id: string; device_id: string; status: 'completed' | 'permission_denied' | 'failed' | 'expired'; failure_code?: string; completed_at?: string }
interface ScreenTimeRead { pending_request: ScreenTimeRequest | null; snapshot: ScreenTimeSnapshot | null; latest_result: ScreenTimeResult | null }

const DNS_PAGE = 100
const DNS_OVERVIEW_LIMIT = 5

const loading = ref(true)
const device = ref<Device | null>(null)
const dnsStats = ref<DNSStats | null>(null)
const studentName = ref('')
const alerts = ref<Alert[]>([])
const userSwitchHistory = ref<UserSwitchHistory | null>(null)
const userSwitchLoading = ref(false)
const userSwitchError = ref(false)
const dnsLogs = ref<DNSLog[]>([])
const dnsCursor = ref<number | null>(null)
const dnsLogsExpanded = ref(false)
const dnsDomainsExpanded = ref(false)
const screenTime = ref<ScreenTimeRead | null>(null)
const screenTimeLoading = ref(false)
const requestingScreenTime = ref(false)
const screenTimeDelivery = ref<'immediate' | 'pending_reconciliation' | null>(null)
const screenTimeDisconnected = ref(false)
const screenTimeRequestFailed = ref(false)
const screenTimeAutoRefreshAttempted = ref(false)
const selectedScreenTimeChartId = ref<string | null>(null)
const purging = ref(false)

const locking = ref(false)
const uploadingLockImage = ref(false)
const lockDuration = ref(0)
const androidLockStatus = computed(() => secureLockStatus(
  device.value?.locked_until != null, device.value?.lock_revision ?? 0,
  device.value?.protection_health?.secure_lock, device.value?.protection_health_reported_at ?? null,
  relativeNow.value,
))
const lockMessage = ref('')
const lockImageUrl = ref('')
const fileInput = ref<HTMLInputElement | null>(null)

const wsStore = useWsStore()
const auth = useAuthStore()
const isDev = computed(() => auth.effectiveRole === 'dev' && !auth.impersonateUser)

let dnsRaf: number | null = null
let screenTimeResource: ReturnType<typeof acquireRefreshResource<ScreenTimeRead>> | null = null
let stopScreenSnapshot: (() => void) | undefined
let stopScreenError: (() => void) | undefined
let stopScreenLoading: (() => void) | undefined
let relativeClock: ReturnType<typeof setInterval> | null = null
let lastFlush = performance.now()
const dnsBuffer: (DNSLog & { device_id: string })[] = []

function flushDns() {
  if (dnsBuffer.length === 0) {
    dnsRaf = null
    return
  }
  dnsLogs.value = [...new Map([...dnsBuffer, ...dnsLogs.value].map(row => [row.id, row])).values()]
  if (dnsLogs.value.length > 50) {
    dnsLogs.value = dnsLogs.value.slice(0, 50)
  }
  wsStore.pendingCount = Math.max(0, wsStore.pendingCount - dnsBuffer.length)
  dnsBuffer.length = 0
  dnsRaf = null
}

// Subscribe to device-specific DNS and alert events from the shared WebSocket store.
function handleWsDns(data: unknown) {
  const log = data as DNSLog & { device_id: string }
  if (log.device_id === id) {
    dnsBuffer.unshift(log)
    if (dnsBuffer.length > 50) dnsBuffer.length = 50

    if (!dnsRaf) {
      const loop = (time: number) => {
        if (time - lastFlush >= 500) {
          flushDns()
          lastFlush = time
        } else {
          dnsRaf = requestAnimationFrame(loop)
        }
      }
      dnsRaf = requestAnimationFrame(loop)
    }
  }
}

function handleWsAlert(data: unknown) {
  const a = data as Alert
  if (a.device_id === id && !alerts.value.find(x => x.id === a.id)) {
    alerts.value.unshift(a)
  }
}

function handleWsDeviceHealth(data: unknown) {
  const update = data as {
    device_id: string
    protection_health: ProtectionHealth
    protection_health_reported_at: string
  }
  if (device.value && update.device_id === id) {
    device.value.protection_health = update.protection_health
    device.value.protection_health_reported_at = update.protection_health_reported_at
  }
}

function handleWsAlertResolved(data: unknown) {
  const resolved = data as { id: string; device_id: string }
  if (resolved.device_id === id) {
    alerts.value = alerts.value.filter(a => a.id !== resolved.id)
  }
}

function handleWsUserSwitch(data: unknown) {
  if (!isUserSwitchSummaryForDevice(data, id)) return
  const merged = mergeUserSwitchLiveSummary(userSwitchHistory.value, data)
  if (merged) userSwitchHistory.value = merged
  userSwitchResource?.refresh()
}

function handleWsScreenTime(data: unknown) {
  const result = data as { device_id?: string }
  if (result.device_id === id) void fetchScreenTime(false)
}

wsStore.on('dns_log', handleWsDns, {device: id})
wsStore.on('alert', handleWsAlert)
wsStore.on('device_health', handleWsDeviceHealth, {device: id})
wsStore.on('alert_resolved', handleWsAlertResolved)
wsStore.on('screen_time_result', handleWsScreenTime, {device: id})
wsStore.on('android_user_switch', handleWsUserSwitch, {device: id})
onUnmounted(() => {
  viewDisposed = true
  wsStore.off('dns_log', handleWsDns)
  wsStore.off('alert', handleWsAlert)
  wsStore.off('device_health', handleWsDeviceHealth)
  wsStore.off('alert_resolved', handleWsAlertResolved)
  wsStore.off('screen_time_result', handleWsScreenTime)
  wsStore.off('android_user_switch', handleWsUserSwitch)
  if (dnsRaf !== null) {
    cancelAnimationFrame(dnsRaf)
    dnsRaf = null
  }
  if (relativeClock !== null) {
    clearInterval(relativeClock)
    relativeClock = null
  }
  stopIOSAppsPolling()
  stopScreenTimePolling()
})

const isCurrentlyLocked = (iso: string | null) => {
  if (!iso) return false
  const dt = new Date(iso)
  return dt > new Date()
}

const protectionChecks = computed(() => {
  const health = device.value?.protection_health
  if (!health) return []
  return [
    { key: 'accessibility', label: t('secure_lock.accessibility'),
      value: t(`secure_lock.accessibility_${health.accessibility ?? 'unknown'}`),
      healthy: health.accessibility !== 'disabled' },
    { key: 'vpn', label: t('device_detail.protection.checks.vpn'), value: t(`device_detail.protection.states.${health.vpn}`), healthy: health.vpn === 'active' },
    { key: 'device_admin', label: t('device_detail.protection.checks.device_admin'), value: t(`device_detail.protection.states.${health.device_admin}`), healthy: health.device_admin === 'active' },
    { key: 'notifications', label: t('device_detail.protection.checks.notifications'), value: t(`device_detail.protection.states.${health.notifications}`), healthy: health.notifications !== 'denied' },
    {
      key: 'android_profile_count',
      label: t('device_detail.protection.checks.android_profiles'),
      value: health.android_profile_count === undefined
        ? t('device_detail.protection.not_reported')
        : health.android_profile_count === 1
          ? t('device_detail.protection.no_additional_profiles')
          : health.android_profile_count === 2
            ? t('device_detail.protection.one_additional_profile')
            : t('device_detail.protection.additional_profiles', { count: health.android_profile_count - 1 }),
      healthy: health.android_profile_count === undefined || health.android_profile_count === 1,
    },
    {
      key: 'notification_access',
      label: t('device_detail.protection.checks.notification_access'),
      value: health.notification_access === 'denied'
        ? t('device_detail.protection.notification_access_required')
        : health.notification_access
          ? t(`device_detail.protection.states.${health.notification_access}`)
          : t('device_detail.protection.not_reported'),
      healthy: health.notification_access === undefined || health.notification_access === 'allowed',
    },
    { key: 'full_screen_intent', label: t('device_detail.protection.checks.full_screen_intent'), value: t(`device_detail.protection.states.${health.full_screen_intent}`), healthy: health.full_screen_intent !== 'denied' },
    { key: 'private_dns', label: t('device_detail.protection.checks.private_dns'), value: t(`device_detail.protection.states.${health.private_dns}`), healthy: health.private_dns === 'off' },
    { key: 'usage_access', label: t('device_detail.protection.checks.usage_access'), value: health.usage_access ? t(`device_detail.protection.states.${health.usage_access}`) : t('device_detail.protection.not_reported'), healthy: health.usage_access === undefined || health.usage_access === 'allowed' },
    { key: 'overlay_permission', label: t('device_detail.protection.checks.overlay_permission'), value: health.overlay_permission ? t(`device_detail.protection.states.${health.overlay_permission}`) : t('device_detail.protection.not_reported'), healthy: health.overlay_permission === undefined || health.overlay_permission === 'allowed' },
  ]
})

const protectionIssues = computed(() => protectionChecks.value.filter((check) => !check.healthy))
const healthyProtectionChecks = computed(() => protectionChecks.value.filter((check) => check.healthy))

const showDnsRetry = computed(() => dnsRetryAvailable(
  device.value?.platform,
  device.value?.dns_status,
  device.value?.protection_health?.dns_protection,
))

// Only signals that directly affect browser observability participate here.
// Other protection-health issues remain visible in their existing panel
// without implying that browsing activity coverage is incomplete.
const browsingVisibilityLimited = computed(() => {
  return isBrowsingVisibilityLimited(
    device.value?.protection_health,
    device.value?.dns_status,
  )
})

function protectionIssueLabel(count: number): string {
  return t(`device_detail.protection.${count === 1 ? 'issue' : 'issues'}`, { count })
}

const integrity = computed(() => device.value?.integrity ?? null)

const integrityBadge = computed(() => {
  const state = integrity.value?.state
  const map: Record<string, string> = {
    trusted: 'badge-green',
    untrusted: 'badge-red',
    unavailable: 'badge-yellow',
    unknown: 'badge-gray',
  }
  return map[state ?? ''] ?? 'badge-gray'
})

function integrityStateLabel(state: string): string {
  return t(`device_detail.integrity.states.${state}`, state)
}

function integrityStateColor(state: string): string {
  const map: Record<string, string> = {
    trusted: 'text-emerald-700 dark:text-emerald-400',
    untrusted: 'text-rose-700 dark:text-rose-400',
    unavailable: 'text-amber-700 dark:text-amber-400',
    unknown: 'text-slate-500 dark:text-slate-400',
  }
  const cls = map[state] ?? 'text-slate-500 dark:text-slate-400'
  return cls
}

function appRecognitionLabel(verdict?: string | null): string {
  if (!verdict) return t('device_detail.integrity.app_recognition.UNKNOWN')
  return t(`device_detail.integrity.app_recognition.${verdict}`)
}

function integrityErrorLabel(category?: string): string {
  if (!category) return t('device_detail.integrity.no_failure')
  return t(`device_detail.integrity.errors.${category}`, category)
}

const iosInfo = computed(() => device.value?.ios ?? null)
const deviceTitle = computed(() => (device.value ? deviceDisplayName(device.value) : id))
const relativeNow = ref(Date.now())
const relativeTimeLabels = computed<RelativeTimeLabels>(() => ({
  justNow: t('device_detail.relative.just_now'),
  minutesAgo: (minutes) => t('device_detail.relative.minutes', { minutes }),
  hoursAgo: (hours) => t('device_detail.relative.hours', { hours }),
  daysAgo: (days) => t('device_detail.relative.days', { days }),
  unavailable: t('device_detail.info.none'),
}))
const privateRelayAttemptState = computed(() => (
  privateRelayAttemptStateFor(device.value?.last_private_relay_attempt_at ?? null, relativeNow.value)
))
const privateRelayAttemptIsRecent = computed(() => privateRelayAttemptState.value === 'recent')

function fmtRelative(value: string | null | undefined): string {
  return formatRelativeTime(value, relativeNow.value, relativeTimeLabels.value)
}

function timestampTitle(value: string | null | undefined): string | undefined {
  if (!value || !Number.isFinite(new Date(value).getTime())) return undefined
  return formatDeviceDateTime(value)
}

function lastCheckinTimestamp(value: Device): string | null {
  return value.last_management_checkin ?? value.last_checkin
}

function iosStateLabel(state?: string | null): string {
  if (!state) return t('device_detail.info.none')
  return t(`device_detail.ios.states_by_field.${state}`, state)
}

const iosMdmBadge = computed(() => {
  const state = device.value?.ios?.mdm_state
  if (state === 'removed') return 'badge-gray'
  return 'badge-green'
})

const iosMdmLabel = computed(() => {
  const state = device.value?.ios?.mdm_state
  if (state === 'removed') return t('device_detail.ios.states.removed')
  return t('device_detail.ios.states.enrolled')
})

const iosBatteryLabel = computed(() => {
  const level = device.value?.ios?.battery_level
  const percentage = iosBatteryPercentage(level)
  if (percentage === null) return t('device_detail.info.none')
  return `${percentage}%`
})

const iosStorageLabel = computed(() => {
  const gb = device.value?.ios?.available_storage
  if (gb === undefined || gb === null) return t('device_detail.info.none')
  return `${gb.toFixed(1)} GB`
})

const iosWorking = ref(false)
const iosAppsWorking = ref(false)
const inventoryObservation = useObservationWindow()
const iosAppsRefreshing = inventoryObservation.active
const operations = useDeviceOperations(id)
watch(() => operations.snapshot.value?.operations.filter(o => o.kind === 'screen_time').map(o => `${o.operation_id}:${o.version}:${o.state}`).join(','), value => {
  if (value && screenTimeResource) screenTimeResource.refresh()
})
watch(() => operations.snapshot.value?.operations.filter(o => ['lock','ios_status','ios_profile_repair'].includes(o.kind)).map(o => `${o.operation_id}:${o.version}:${o.state}`).join(','), value => {
  if (value) deviceResource.refresh()
})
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

async function refreshIOSStatus() {
  iosWorking.value = true
  try {
    await submitDeviceOperation(id, 'ios_status', `/teacher/devices/${encodeURIComponent(id)}/ios/refresh`)
    operations.fenceRead(); operations.observe(60_000)
    toast.add(t('device_detail.ios.status_queued'), 'info')
  } catch {
    toast.add(t('device_detail.ios.err_action'))
  } finally {
    iosWorking.value = false
  }
}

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
  if (completed?.snapshot && completed.snapshot.revision !== requestedInventoryRevision && completed.snapshot.revision !== inventoryResource?.snapshot.value?.revision && (inventoryResource?.snapshot.value || inventoryResource?.error.value)) void loadIOSApps(completed.snapshot.revision)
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

const screenTimeState = computed(() => {
  if (screenTime.value?.pending_request) {
    if (screenTimeDisconnected.value || screenTimeDelivery.value === 'pending_reconciliation') return 'reconnecting'
    return 'waiting'
  }
  const status = screenTime.value?.latest_result?.status
  if (status === 'permission_denied' || status === 'failed' || status === 'expired' || status === 'completed') return status
  return 'idle'
})

const screenTimeRefreshing = computed(() => requestingScreenTime.value || Boolean(screenTime.value?.pending_request))

const screenTimeSnapshotFreshness = computed(() => {
  const snapshot = screenTime.value?.snapshot
  if (!snapshot) return ''
  if (snapshot.completed_at) {
    return t('device_detail.screen_time.updated', { time: fmtRelative(snapshot.completed_at) })
  }
  return t('device_detail.screen_time.captured', { time: formatDeviceDateTime(snapshot.captured_at) })
})

const screenTimeSnapshotTitle = computed(() => {
  const snapshot = screenTime.value?.snapshot
  return timestampTitle(snapshot?.completed_at ?? snapshot?.captured_at)
})

const screenTimeStateClass = computed(() => {
  if (screenTimeState.value === 'completed') return 'border-emerald-200 bg-emerald-50 text-emerald-700 dark:border-emerald-800/40 dark:bg-emerald-900/10 dark:text-emerald-400'
  if (screenTimeState.value === 'waiting' || screenTimeState.value === 'reconnecting') return 'border-blue-200 bg-blue-50 text-blue-700 dark:border-blue-800/40 dark:bg-blue-900/10 dark:text-blue-400'
  return 'border-amber-200 bg-amber-50 text-amber-700 dark:border-amber-800/40 dark:bg-amber-900/10 dark:text-amber-400'
})

const sortedScreenTimeEntries = computed(() => sortScreenTimeEntries(screenTime.value?.snapshot?.entries ?? []))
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
const selectedScreenTimeChartItem = computed(() => (
  screenTimeChartItems.value.find((item) => item.id === selectedScreenTimeChartId.value) ?? null
))
const visibleScreenTimeEntries = computed(() => screenTimeEntriesForSelection(
  sortedScreenTimeEntries.value,
  screenTimeChartItems.value,
  selectedScreenTimeChartId.value,
))
const screenTimeSnapshotKey = computed(() => {
  const snapshot = screenTime.value?.snapshot
  return snapshot ? `${snapshot.request_id}:${snapshot.captured_at}` : null
})

watch(screenTimeSnapshotKey, (nextSnapshotKey, previousSnapshotKey) => {
  if (nextSnapshotKey !== previousSnapshotKey) selectedScreenTimeChartId.value = null
})

function selectScreenTimeChartItem(id: string): void {
  if (screenTimeChartItems.value.some((item) => item.id === id)) selectedScreenTimeChartId.value = id
}

function clearScreenTimeChartSelection(): void {
  selectedScreenTimeChartId.value = null
}

async function lockDevice() {
  if (!device.value) return
  if (!(await confirm.show(t('device_detail.script.confirm_lock'), 'Lock'))) return
  locking.value = true
  try {
    const { data } = await submitDeviceOperation(id, 'lock', `/teacher/devices/${id}/lock`,
      deviceLockRequest(device.value.platform, lockDuration.value, lockMessage.value, lockImageUrl.value))
    operations.fenceRead(); operations.observe(60_000)
    deviceResource.fenceRead()
    if (!data.data) return
    device.value.locked_until = data.data.locked_until
    device.value.lock_revision = data.data.lock_revision
    lockMessage.value = ''
    lockImageUrl.value = ''
    toast.add(
      device.value.platform === 'android' || data.data.command_delivery === 'pending_reconciliation'
        ? t('device_detail.script.lock_pending')
        : t('device_detail.script.lock_sent'),
      device.value.platform === 'android' || data.data.command_delivery === 'pending_reconciliation' ? 'info' : 'success',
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
  if (!(await confirm.show(t('device_detail.script.confirm_unlock'), 'Unlock'))) return
  locking.value = true
  try {
    const { data } = await submitDeviceOperation(id, 'lock', `/teacher/devices/${id}/unlock`)
    operations.fenceRead(); operations.observe(60_000)
    deviceResource.fenceRead()
    if (!data.data) return
    device.value.locked_until = data.data.locked_until
    device.value.lock_revision = data.data.lock_revision
    toast.add(
      data.data.command_delivery === 'pending_reconciliation'
        ? t('device_detail.script.unlock_pending')
        : t('device_detail.script.unlock_sent'),
      data.data.command_delivery === 'pending_reconciliation' ? 'info' : 'success',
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

const blockRate = computed(() => {
  if (!dnsStats.value || dnsStats.value.total === 0) return '0'
  return ((dnsStats.value.blocked / dnsStats.value.total) * 100).toFixed(1)
})

const visibleTopDomains = computed(() => visibleOverviewItems(
  dnsStats.value?.top_domains ?? [],
  DNS_OVERVIEW_LIMIT,
  dnsDomainsExpanded.value,
))
const visibleDnsLogs = computed(() => visibleOverviewItems(
  dnsLogs.value,
  DNS_OVERVIEW_LIMIT,
  dnsLogsExpanded.value,
))

function expandDnsLogs(): void {
  dnsLogsExpanded.value = true
}

function stopScreenTimePolling() {
  stopScreenSnapshot?.(); stopScreenError?.(); stopScreenLoading?.(); screenTimeResource?.release(); screenTimeResource = null
}
async function fetchScreenTime(_showError = true): Promise<boolean> {
  if (viewDisposed || document.hidden) return false
  if (!screenTimeResource) {
    screenTimeResource = acquireRefreshResource(currentResourceKey('device-screen-time', id), {
      async read(signal) {
        const response = await api.get(`/teacher/devices/${id}/screen-time`, {signal})
        const value = response.data?.data as ScreenTimeRead
        if (!value || !('pending_request' in value) || !('snapshot' in value) || !('latest_result' in value) ||
          value.pending_request && (typeof value.pending_request.id !== 'string' || !Number.isFinite(Date.parse(value.pending_request.expires_at))) ||
          value.snapshot && (!Array.isArray(value.snapshot.entries) || !Number.isFinite(value.snapshot.total_foreground_ms))) throw new Error('Invalid screen-time snapshot')
        return value
      },
    })
    stopScreenSnapshot = watch(screenTimeResource.snapshot, value => {
      if (value?.snapshot?.request_id !== screenTime.value?.snapshot?.request_id && value?.snapshot) screenTimeRequestFailed.value = false
      screenTime.value = value
      if (!value?.pending_request) screenTimeDelivery.value = null
    }, {immediate: true})
    stopScreenError = watch(screenTimeResource.error, value => { screenTimeDisconnected.value = Boolean(value) }, {immediate: true})
    stopScreenLoading = watch(screenTimeResource.loading, value => { screenTimeLoading.value = value }, {immediate: true})
  }
  await screenTimeResource.readNow()
  return screenTimeResource.snapshot.value !== null && !screenTimeResource.error.value
}

async function requestScreenTime(options: { silent?: boolean } = {}): Promise<void> {
  if (requestingScreenTime.value || screenTime.value?.pending_request) return
  const silent = options.silent ?? false
  requestingScreenTime.value = true
  screenTimeRequestFailed.value = false
  try {
    const response = await submitDeviceOperation(id, 'screen_time', `/teacher/devices/${id}/screen-time/requests`)
    screenTimeDelivery.value = response.data.data?.delivery ?? 'pending_reconciliation'
    operations.fenceRead(); operations.observe(60_000)
    screenTimeResource?.fenceRead()
  userSwitchResource?.fenceRead()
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
    if (!loaded && !screenTime.value?.pending_request) screenTimeRequestFailed.value = true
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
  const snapshotServerObservedAt = screenTime.value?.snapshot?.completed_at ?? null
  if (!shouldAutoRequestScreenTime(
    snapshotServerObservedAt,
    Boolean(screenTime.value?.pending_request),
    screenTimeAutoRefreshAttempted.value,
  )) return

  screenTimeAutoRefreshAttempted.value = true
  await requestScreenTime({ silent: true })
}

function fmtDuration(milliseconds: number): string {
  const {hours, minutes, lessThanMinute} = screenTimeDurationParts(milliseconds)
  if (lessThanMinute) return t('device_detail.screen_time.duration_less_than_minute')
  if (hours > 0) return t('device_detail.screen_time.duration_hours', { hours, minutes })
  return t('device_detail.screen_time.duration_minutes', { minutes })
}

let userSwitchResource: ReturnType<typeof acquireRefreshResource<UserSwitchHistory>> | undefined
let stopUserSwitchWatch: (() => void) | undefined
async function fetchUserSwitchHistory(showError = true): Promise<void> {
  if (device.value?.platform !== 'android') return
  if (!userSwitchResource) {
    userSwitchResource = acquireRefreshResource(currentResourceKey('user-switches', id), {
      async read(signal) {
        const response = await api.get(`/teacher/devices/${encodeURIComponent(id)}/user-switches`, {params: {limit: 20}, signal})
        const raw = response.data?.data
        if (!raw || !Array.isArray(raw.events) || typeof raw.switch_count_30d !== 'number' || typeof raw.dropped_count !== 'number') throw new Error('Invalid user-switch history')
        return normalizeUserSwitchHistory(raw)
      },
    })
    stopUserSwitchWatch = watch([userSwitchResource.snapshot, userSwitchResource.loading, userSwitchResource.error], ([value, loading, error]) => {
      userSwitchHistory.value = value
      userSwitchLoading.value = loading
      userSwitchError.value = error !== null
    }, {immediate: true})
  }
  await userSwitchResource.readNow(showError)
}
onUnmounted(() => {stopUserSwitchWatch?.(); userSwitchResource?.release()})

async function load(initialDevice: Device) {
  loading.value = true
  try {
    device.value = structuredClone(toRaw(initialDevice))
    if (device.value.platform === 'android') {
      await Promise.all([fetchScreenTime(false), fetchUserSwitchHistory(false)])
      void maybeAutoRefreshScreenTime()
    }
    if (device.value.platform === 'ios') {
      await loadIOSApps()
      void startIOSAppsRefresh({ silent: true })
    }

    const sRes = await api.get(`/teacher/students/${device.value.student_id}`)
    const student = sRes.data.data as { name?: string | null; surname?: string | null }
    studentName.value = [student.name, student.surname].filter(Boolean).join(' ') || device.value.student_id


  } catch (e: any) {
    toast.add(t('device_detail.script.err_load'))
  } finally {
    loading.value = false
  }
}

async function fetchDnsPage(cursor: number | null, signal?: AbortSignal): Promise<{ items: DNSLog[]; next_cursor: number | null }> {
  const params = new URLSearchParams({ device_id: id, limit: String(DNS_PAGE) })
  if (cursor !== null) params.set('before', String(cursor))
  const { data } = await api.get(`/teacher/dns-logs?${params}`, {signal})
   const page = data.data
   if (!page || !Array.isArray(page.items) || page.items.some((row: DNSLog) => !Number.isSafeInteger(row.id) || typeof row.domain !== 'string') || (page.next_cursor !== null && !Number.isSafeInteger(page.next_cursor))) throw new Error('Invalid DNS page')
   return { items: page.items as DNSLog[], next_cursor: page.next_cursor as number | null }
}

const togglingDevPortal = ref(false)

async function toggleDevPortalBlock() {
  if (!device.value) return
  const next = !device.value.dev_portal_blocked
  if (next && !(await confirm.show(t('device_detail.dev_portal.confirm_block'), t('device_detail.dev_portal.confirm_block_btn')))) return
  togglingDevPortal.value = true
  try {
    const { data } = await api.put(`/teacher/devices/${id}`, { dev_portal_blocked: next })
    device.value.dev_portal_blocked = data.data.dev_portal_blocked
    toast.add(next ? t('device_detail.dev_portal.blocked') : t('device_detail.dev_portal.unblocked'))
  } catch (e: any) {
    toast.add(t('device_detail.dev_portal.err'))
  } finally {
    togglingDevPortal.value = false
  }
}

async function purgeDevice() {
  if (!device.value) return
  if (!(await confirm.show(
    t('device_detail.purge.confirm', { name: deviceTitle.value }),
    t('device_detail.purge.button'),
  ))) return
  purging.value = true
  try {
    await api.post(`/teacher/devices/${encodeURIComponent(id)}/purge`)
    toast.add(t('device_detail.purge.success'))
    await router.push('/students')
  } catch {
    toast.add(t('device_detail.purge.error'))
  } finally {
    purging.value = false
  }
}

async function loadMoreDns() {
  if (!dnsCursor.value) return
  dnsLogsExpanded.value = true
  try {
    const { items, next_cursor } = await fetchDnsPage(dnsCursor.value)
    dnsLogs.value = [...dnsLogs.value, ...items]
    dnsCursor.value = next_cursor
  } catch (e: any) {
    toast.add(t('device_detail.script.err_load_more'))
  }
}

function fmtDate(iso: string): string {
  return new Date(iso).toLocaleString()
}

function dnsStatusBadge(status: string): string {
  const map: Record<string, string> = {
    active: 'badge-green',
    silent: 'badge-yellow',
    degraded: 'badge-orange',
    unknown: 'badge-gray',
  }
  return map[status] ?? 'badge-gray'
}

function dnsStatusLabel(status: string): string {
  return t(`app.dns_status.${status}`, status)
}

function ipTypeLabel(ipType: string | null): string {
  return ipType ? t(`app.ip_types.${ipType}`, ipType) : t('device_detail.info.none')
}

const deviceResource = useRefreshResource(currentResourceKey('device-detail', id), {
  async read(signal) {
    const response = await api.get(`/teacher/devices/${id}`, {signal})
    const value = response.data?.data
    if (!value || value.id !== id || !['android', 'ios'].includes(value.platform)) throw new Error('Invalid device snapshot')
    return value as Device
  },
})
const dnsFeedResource = useRefreshResource(currentResourceKey('device-dns-feed', id), {read: signal => fetchDnsPage(null, signal)})
const dnsStatsResource = useRefreshResource(currentResourceKey('device-dns-statistics', id), {
  async read(signal) {
    const response = await api.get(`/teacher/dns-stats?device_id=${id}`, {signal})
    const value = response.data?.data
    if (!value || !Number.isSafeInteger(value.total) || !Number.isSafeInteger(value.blocked) || !Array.isArray(value.top_domains)) throw new Error('Invalid DNS statistics')
    return value as DNSStats
  },
  coalesceMs: 1000,
})
let deviceInitialized = false
function initializeVisibleDevice() {
  if (document.hidden || viewDisposed || deviceInitialized || !deviceResource.snapshot.value) return
  deviceInitialized = true
  void load(deviceResource.snapshot.value)
}
watch(deviceResource.snapshot, value => {
  device.value = structuredClone(toRaw(value))
  initializeVisibleDevice()
})
watch(dnsStatsResource.snapshot, value => { dnsStats.value = value })
watch(dnsFeedResource.snapshot, page => {
  if (!page) { dnsLogs.value = []; dnsCursor.value = null; return }
  const first = dnsLogs.value.length === 0
  dnsLogs.value = [...new Map([...page.items, ...dnsLogs.value].map(row => [row.id, row])).values()].sort((a, b) => b.id - a.id).slice(0, Math.max(DNS_PAGE, dnsLogs.value.length))
  if (first) dnsCursor.value = page.next_cursor
})
function reconcileDeviceReads() {
  screenTimeResource?.fenceRead()
  userSwitchResource?.fenceRead()
  dnsBuffer.length = 0
  deviceResource.fenceRead(); dnsFeedResource.fenceRead(); dnsStatsResource.fenceRead()
}
function refreshDeviceDnsStats() { dnsStatsResource.refresh() }
wsStore.on('dns_statistics', refreshDeviceDnsStats, {device: id})
wsStore.on('reconcile', reconcileDeviceReads)
wsStore.on('resync_required', reconcileDeviceReads)
document.addEventListener('visibilitychange', initializeVisibleDevice)
onUnmounted(() => {
  wsStore.off('dns_statistics', refreshDeviceDnsStats)
  wsStore.off('reconcile', reconcileDeviceReads); wsStore.off('resync_required', reconcileDeviceReads)
  document.removeEventListener('visibilitychange', initializeVisibleDevice)
})

onMounted(() => {
  relativeClock = setInterval(() => { relativeNow.value = Date.now() }, 60_000)
  initializeVisibleDevice()
})
</script>
