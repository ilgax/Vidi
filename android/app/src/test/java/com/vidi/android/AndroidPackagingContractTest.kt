package com.vidi.android

import java.io.File
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class AndroidPackagingContractTest {
    @Test
    fun manifestKeepsCameraOptionalAndDeclaresRecoveryAndLauncherAssets() {
        val manifest = appFile("src/main/AndroidManifest.xml").readText()

        assertTrue(manifest.contains("android.hardware.camera"))
        assertTrue(manifest.contains("android:required=\"false\""))
        assertTrue(manifest.contains("android.permission.RECEIVE_BOOT_COMPLETED"))
        assertTrue(manifest.contains("android.intent.action.BOOT_COMPLETED"))
        assertTrue(manifest.contains("android.intent.action.USER_UNLOCKED"))
        assertTrue(manifest.contains("android:icon=\"@mipmap/ic_launcher\""))
        assertTrue(manifest.contains("android:roundIcon=\"@mipmap/ic_launcher_round\""))
        assertTrue(manifest.contains("android:label=\"@string/app_name\""))
        assertTrue(manifest.contains("android.permission.BIND_NOTIFICATION_LISTENER_SERVICE"))
        assertTrue(manifest.contains(".worker.VidiNotificationListenerService"))
        assertTrue(manifest.contains("android.service.notification.NotificationListenerService"))
    }

    @Test
    fun manifestUsesNarrowBrowserPackageVisibilityWithoutBroadInventoryAccess() {
        val manifest = appFile("src/main/AndroidManifest.xml").readText()

        assertTrue(manifest.contains("android.intent.action.VIEW"))
        assertTrue(manifest.contains("android.intent.category.BROWSABLE"))
        assertTrue(manifest.contains("android:scheme=\"http\""))
        assertTrue(manifest.contains("android:scheme=\"https\""))
        assertFalse(manifest.contains("android.permission.QUERY_ALL_PACKAGES"))
        assertFalse(manifest.contains("QUERY_ALL_PACKAGES"))
    }

    @Test
    fun browserDiscoveryUsesCategoryQueryAndServiceOwnedRefreshLifecycle() {
        val registry = appFile(
            "src/main/java/com/vidi/android/worker/BrowserPackageRegistry.kt",
        ).readText()
        val service = appFile(
            "src/main/java/com/vidi/android/worker/VidiVpnService.kt",
        ).readText()

        assertTrue(registry.contains("Intent.ACTION_VIEW"))
        assertTrue(registry.contains("Intent.CATEGORY_BROWSABLE"))
        assertTrue(registry.contains("PackageManager.MATCH_ALL.toLong()"))
        assertTrue(registry.contains("packageManager.queryIntentActivities"))
        assertTrue(registry.contains("PackageManager.ResolveInfoFlags.of(probe.flags)"))
        assertTrue(registry.contains("probe.toIntent()"))
        assertTrue(registry.contains("Uri.parse(uri)"))
        assertFalse(registry.contains("getInstalledApplications"))
        assertFalse(registry.contains("getInstalledPackages"))
        assertFalse(registry.contains("com.vivaldi.browser"))
        assertTrue(service.contains("registerBrowserPackageReceiver()"))
        assertTrue(service.contains("refreshBrowserPackagesAsync()"))
        assertTrue(service.contains("unregisterBrowserPackageReceiver()"))
        assertTrue(service.contains("scope.launch(Dispatchers.IO)"))
    }

    @Test
    fun localizationUsesTurkishFallbackAndMatchingEnglishKeys() {
        val fallback = appFile("src/main/res/values/strings.xml")
        val english = appFile("src/main/res/values-en/strings.xml")
        val turkish = appFile("src/main/res/values-tr/strings.xml")

        assertTrue(fallback.readText().contains("<string name=\"status_active\">Aktif</string>"))
        assertTrue(english.readText().contains("<string name=\"status_active\">Active</string>"))
        assertEquals(stringKeys(fallback), stringKeys(english))
        assertEquals(stringKeys(fallback), stringKeys(turkish))
        assertTrue(english.readText().contains("<string name=\"app_name\">Vidi</string>"))
        assertTrue(turkish.readText().contains("<string name=\"app_name\">Vidi</string>"))
        assertTrue(fallback.readText().contains("device_lock_channel_name"))
        assertTrue(fallback.readText().contains("device_lock_channel_description"))
        assertTrue(fallback.readText().contains("device_locked_title"))
        assertTrue(fallback.readText().contains("device_locked_fallback"))
        assertTrue(fallback.readText().contains("vpn_consent_denied"))
        assertTrue(fallback.readText().contains("protection_notification_blocking"))
        assertTrue(english.readText().contains("protection_notification_blocking"))
        assertTrue(turkish.readText().contains("protection_notification_blocking"))
    }

    @Test
    fun cleartextExceptionExistsOnlyInDebugNetworkResources() {
        val main = appFile("src/main/res/xml/network_security_config.xml").readText()
        val debug = appFile("src/debug/res/xml/network_security_config.xml").readText()
        val release = appFile("src/release/res/xml/network_security_config.xml").readText()

        assertFalse(main.contains("10.0.2.2"))
        assertTrue(debug.contains("10.0.2.2"))
        assertFalse(release.contains("10.0.2.2"))
        assertFalse(release.contains("cleartextTrafficPermitted=\"true\""))
    }

    @Test
    fun launcherAssetsUseTheSelectedAppIconAcrossApiLevels() {
        val adaptive = appFile("src/main/res/mipmap-anydpi-v26/ic_launcher.xml")
        val round = appFile("src/main/res/mipmap-anydpi-v26/ic_launcher_round.xml")
        val legacy = appFile("src/main/res/mipmap-anydpi/ic_launcher.xml")
        val legacyRound = appFile("src/main/res/mipmap-anydpi/ic_launcher_round.xml")
        val artwork = appFile("src/main/res/drawable/ic_launcher_artwork.xml")
        val appIcon = appFile("src/main/res/drawable-nodpi/app_icon.jpg")

        assertTrue(adaptive.isFile)
        assertTrue(round.isFile)
        assertTrue(legacy.isFile)
        assertTrue(legacyRound.isFile)
        assertTrue(adaptive.readText().contains("@drawable/ic_launcher_artwork"))
        assertTrue(round.readText().contains("@drawable/ic_launcher_artwork"))
        assertTrue(artwork.readText().contains("@drawable/app_icon"))
        assertTrue(artwork.readText().contains("android:top=\"10dp\""))
        assertTrue(artwork.readText().contains("android:bottom=\"18dp\""))
        assertTrue(artwork.readText().contains("android:left=\"14dp\""))
        assertTrue(artwork.readText().contains("android:right=\"14dp\""))
        assertTrue(appIcon.isFile)
        assertTrue(appIcon.length() <= 500 * 1024)
        assertTrue(appFile("src/main/res/drawable/ic_stat_vidi.xml").isFile)
    }

    @Test
    fun bundledFocusArtworkIsRepositorySizedAndSharedByEveryBuild() {
        val artwork = appFile("src/main/res/drawable-nodpi/focus_image.jpg")

        assertTrue(artwork.isFile)
        assertTrue(artwork.length() <= 500 * 1024)
        assertFalse(appFile("src/debug/res/drawable-nodpi/focus_image.jpg").exists())
    }

    @Test
    fun lifecycleSourcesKeepRevokeAsRepairAndGateCameraCompletion() {
        val vpn = appFile("src/main/java/com/vidi/android/worker/VidiVpnService.kt").readText()
        val enroll = appFile("src/main/java/com/vidi/android/ui/screens/EnrollScreen.kt").readText()
        val status = appFile("src/main/java/com/vidi/android/ui/screens/StatusScreen.kt").readText()
        val lockNotification = appFile("src/main/java/com/vidi/android/worker/LockNotification.kt").readText()
        val main = appFile("src/main/java/com/vidi/android/MainActivity.kt").readText()
        val boot = appFile("src/main/java/com/vidi/android/worker/BootCompletedReceiver.kt").readText()

        assertTrue(vpn.contains("HeartbeatWorker.triggerNow(applicationContext)"))
        assertTrue(vpn.contains(".setBlocking(VpnRoutingPolicy.BLOCKING_IO)"))
        assertFalse(vpn.contains(".setBlocking(false)"))
        assertTrue(vpn.contains("private var cachedDeviceId: String? = null"))
        assertFalse(vpn.contains("val dnsMsg = Message(dnsPayload)"))
        assertTrue(vpn.contains("vpn_repair_notification_revoke_text"))
        assertTrue(vpn.contains("cancel(VPN_REPAIR_NOTIFICATION_ID)"))
        assertFalse(vpn.contains("LockActivity"))
        assertFalse(vpn.contains("putExtra(\"until\", \"indefinite\")"))
        assertTrue(enroll.contains("DisposableEffect(cameraController)"))
        assertTrue(enroll.contains("cameraController.isActive()"))
        assertTrue(enroll.contains("cameraController.dispose()"))
        assertTrue(enroll.contains("navigationBarsPadding()"))
        assertFalse(status.contains("VPN consent denied"))
        assertFalse(lockNotification.contains("Device Lock"))
        assertFalse(lockNotification.contains("Device Locked"))
        assertFalse(lockNotification.contains("Your device has been locked by your teacher."))
        assertTrue(lockNotification.contains("setSmallIcon(R.drawable.ic_stat_vidi)"))
        assertFalse(lockNotification.contains("android.R.drawable.ic_lock_lock"))
        assertFalse(lockNotification.contains("VPN_REVOKE_LOCK_ID"))
        assertTrue(main.contains("deviceStore.lockStateFlow.first()"))
        assertTrue(main.contains("clearLockStateAtRevision(lockState.revision)"))
        assertFalse(main.contains("deviceStore.clearLockState()"))
        assertTrue(boot.contains("deviceStore.lockStateFlow.first()"))
        assertTrue(boot.contains("LockNotification.show"))
        assertTrue(boot.contains("clearLockStateAtRevision(cleanupRevision)"))
        assertFalse(boot.contains("startActivity"))
        assertTrue(status.contains("NotificationAccessChecker(context).isEnabled()"))
        assertTrue(status.contains("NotificationAccessPolicy.settingsIntent(context)"))
        assertTrue(status.contains("R.string.protection_notification_blocking"))

        val listener = appFile(
            "src/main/java/com/vidi/android/worker/VidiNotificationListenerService.kt",
        ).readText()
        assertTrue(listener.contains("onNotificationPosted"))
        assertTrue(listener.contains("cancelNotification(sbn.key)"))
        assertFalse(listener.contains("activeNotifications"))
        assertFalse(listener.contains("sbn.notification"))
        assertFalse(listener.contains("ApiClient"))
    }

    @Test
    fun mediaActivityUsesNotificationListenerSessionsWithoutPrivilegedPermissions() {
        val manifest = appFile("src/main/AndroidManifest.xml").readText()
        val collector = appFile(
            "src/main/java/com/vidi/android/worker/MediaSessionCollector.kt",
        ).readText()
        val listener = appFile(
            "src/main/java/com/vidi/android/worker/VidiNotificationListenerService.kt",
        ).readText()
        val worker = appFile(
            "src/main/java/com/vidi/android/worker/MediaActivityUploadWorker.kt",
        ).readText()
        val interceptor = appFile(
            "src/main/java/com/vidi/android/data/api/ApiClient.kt",
        ).readText()
        val bootIdentity = appFile(
            "src/main/java/com/vidi/android/worker/BootIdentity.kt",
        ).readText()
        val runtime = appFile(
            "src/main/java/com/vidi/android/worker/MediaActivityRuntime.kt",
        ).readText()

        assertFalse(manifest.contains("MEDIA_CONTENT_CONTROL"))
        assertFalse(manifest.contains("QUERY_ALL_PACKAGES"))
        assertTrue(collector.contains("getActiveSessions"))
        assertTrue(collector.contains("addOnActiveSessionsChangedListener"))
        assertTrue(collector.contains("registerCallback"))
        assertTrue(collector.contains("unregisterCallback"))
        assertTrue(listener.contains("onListenerConnected"))
        assertTrue(listener.contains("onListenerDisconnected"))
        assertTrue(listener.contains("MediaSessionCollector"))
        // Checkpoint cadence is transition-driven, never an idle timer.
        assertTrue(collector.contains("MediaCheckpointCadence"))
        assertTrue(collector.contains("initiallyEnrolled = false"))
        val startBody = collector.substringAfter("fun start()").substringBefore("fun stop()")
        assertFalse(startBody.contains("SessionEvent.Checkpoint"))
        // Session identity never relies on hash uniqueness.
        assertFalse(collector.contains("sessionToken.hashCode()"))
        assertTrue(collector.contains("MediaSessionIdentityIndex"))
        // A fresh enrollment resyncs live sessions instead of leaking earlier media.
        assertTrue(collector.contains("resyncActiveSessions"))
        // Uploads are bound to the captured enrollment and never deleted on a
        // batch-level failure.
        assertTrue(worker.contains("enrollment changed before send"))
        assertTrue(worker.contains("quarantineIntervals"))
        assertTrue(worker.contains("confirmed.enrollment.token"))
        assertFalse(worker.contains("removeActivities(chunks"))
        assertTrue(interceptor.contains("request.header(\"X-Device-ID\") != null"))
        // Monotonic media time is scoped to an explicit Android boot identity.
        assertTrue(bootIdentity.contains("Settings.Global.BOOT_COUNT"))
        assertTrue(runtime.contains("bootIdProvider"))
        assertTrue(runtime.contains("TrustedMediaProjection"))
        // No media package is special-cased.
        assertFalse(collector.contains("com.spotify"))
        assertFalse(collector.contains("youtube"))
    }

    @Test
    fun notificationAccessDetailIntentUsesFlattenedComponentName() {
        val source = appFile(
            "src/main/java/com/vidi/android/worker/NotificationAccess.kt",
        ).readText().replace("\r\n", "\n")

        assertTrue(
            source.contains(
                "putExtra(\n" +
                    "                Settings.EXTRA_NOTIFICATION_LISTENER_COMPONENT_NAME,\n" +
                    "                component.flattenToString(),",
            ),
        )
        assertFalse(
            source.contains(
                "Settings.EXTRA_NOTIFICATION_LISTENER_COMPONENT_NAME, component",
            ),
        )
    }

    @Test
    fun notificationCacheInvalidatesBeforeRebuildingPolicyState() {
        val source = appFile(
            "src/main/java/com/vidi/android/worker/NotificationSuppression.kt",
        ).readText()

        val flowStart = source.indexOf("deviceStore.appBlockPolicyFlow")
        val invalidation = source.indexOf("cachedInputs = null", flowStart)
        val rebuild = source.indexOf("cachedInputs = try", invalidation)
        val build = source.indexOf("buildInputs(policy, bypass)", rebuild)

        assertTrue(flowStart >= 0)
        assertTrue(source.contains("deviceStore.bypassBlockingFlow"))
        assertTrue(invalidation > flowStart)
        assertTrue(rebuild > invalidation)
        assertTrue(build > rebuild)

        assertFalse(
            source.contains(
                "if (trustedNow !is TrustedPolicyTime.Available) return null",
            ),
        )
    }

    @Test
    fun diagnosticUiTextIsDeveloperOnlyAndDoesNotAutoClose() {
        val diagnostic = appFile("src/main/java/com/vidi/android/ui/DiagnosticActivity.kt").readText()
        val api = appFile("src/main/java/com/vidi/android/data/api/VidiApi.kt").readText()
        val fallback = stringKeys(appFile("src/main/res/values/strings.xml"))
        val english = stringKeys(appFile("src/main/res/values-en/strings.xml"))
        val turkish = stringKeys(appFile("src/main/res/values-tr/strings.xml"))
        assertFalse(diagnostic.contains("R.string.diagnostic_"))
        assertFalse(diagnostic.contains("delay(2000); finish()"))
        assertTrue(diagnostic.contains("PatternScreen"))
        assertTrue(diagnostic.contains("DevPortalPatternPolicy.serialize"))
        assertFalse(diagnostic.contains("PinScreen"))
        assertFalse(api.contains("val passphrase: String, val pin: String"))
        assertFalse(fallback.any { it.startsWith("diagnostic_") })
        assertFalse(english.any { it.startsWith("diagnostic_") })
        assertFalse(turkish.any { it.startsWith("diagnostic_") })
    }

    @Test
    fun androidDevPortalUsesCredentialManagerPasskeys() {
        val manifest = appFile("src/main/AndroidManifest.xml").readText()
        val gradle = appFile("build.gradle.kts").readText()
        val diagnostic = appFile("src/main/java/com/vidi/android/ui/DiagnosticActivity.kt").readText()
        val api = appFile("src/main/java/com/vidi/android/data/api/VidiApi.kt").readText()

        assertTrue(manifest.contains("android:name=\"asset_statements\""))
        assertTrue(gradle.contains("androidx.credentials:credentials:1.3.0"))
        assertTrue(gradle.contains("VIDI_PASSKEY_ORIGIN"))
        val factors = appFile("src/main/java/com/vidi/android/ui/DevAuthFactors.kt").readText()
        assertTrue(factors.contains("CredentialManager.create(activity).getCredential"))
        assertTrue(factors.contains("GetPublicKeyCredentialOption"))
        assertTrue(factors.contains("preferImmediatelyAvailableCredentials = false"))
        assertTrue(diagnostic.contains("DevAuthOrchestrator.current"))
        assertTrue(api.contains("/api/mdm/devportal/transactions"))
        assertTrue(api.contains("X-Dev-Portal-Session"))
        assertFalse(api.contains("/api/auth/passkey/devportal/complete"))
    }

    @Test
    fun directBootPreArmsSecureLockWithoutCredentialState() {
        val manifest = appFile("src/main/AndroidManifest.xml").readText()
        val boot = appFile("src/main/java/com/vidi/android/worker/BootCompletedReceiver.kt").readText()
        val directBoot = appFile("src/main/java/com/vidi/android/worker/SecureLockDirectBoot.kt").readText()
        val service = appFile("src/main/java/com/vidi/android/worker/VidiAccessibilityService.kt").readText()

        val accessibilityService = manifest
            .substringAfter(".worker.VidiAccessibilityService")
            .substringBefore("</service>")
        assertTrue(accessibilityService.contains("android:directBootAware=\"true\""))
        assertFalse(accessibilityService.contains("android:process"))

        val lockedBoot = boot
            .substringAfter("Intent.ACTION_LOCKED_BOOT_COMPLETED")
            .substringBefore("return")
        assertTrue(lockedBoot.contains("SecureLockDirectBoot.onLockedBoot(context)"))
        assertFalse(lockedBoot.contains("DeviceStore"))
        assertFalse(lockedBoot.contains("EnforcementRuntime"))
        assertFalse(lockedBoot.contains("WorkManager"))

        val directBootCode = codeOnly(directBoot)
        assertTrue(directBootCode.contains("directBootSecureLockState"))
        assertFalse(directBootCode.contains("DeviceStore"))
        assertFalse(directBootCode.contains("WorkManager"))
        assertFalse(directBootCode.contains("ApiClient"))
        assertFalse(directBootCode.contains("HeartbeatWorker"))
        assertFalse(directBootCode.contains("ImageLoader"))

        assertTrue(service.contains("isUserUnlocked()"))
        assertTrue(service.contains("SecureLockDirectBoot.onAccessibilityChanged(this)"))
        assertFalse(codeOnly(service).contains("DeviceStore"))
        assertFalse(codeOnly(service).contains("WorkManager"))
    }

    @Test
    fun directBootHandoffHydratesMarkerBeforeAccessibilityAdoption() {
        val runtime = appFile("src/main/java/com/vidi/android/worker/EnforcementRuntime.kt").readText()

        val hydration = runtime.indexOf("initializeSecureLockHandoff(")
        val markerRead = runtime.indexOf("marker = SecureLockMarkerStore(context).read()")
        val listener = runtime.indexOf("SecureLockSurfaceHost.setChangedListener(::reconcileLock)")
        val adoption = runtime.indexOf("SecureLockSurfaceHost.accessibilityService?.let(::accessibilityConnected)")
        val deferred = runtime.indexOf("scope.launch(Dispatchers.Main.immediate)")

        assertTrue(hydration >= 0)
        assertTrue(markerRead > hydration)
        assertTrue(listener > markerRead)
        assertTrue(adoption > listener)
        // Hydration stays synchronous in the helper and is never deferred to
        // the credential DataStore coroutine or any scheduling assumption.
        assertTrue(deferred > adoption)
    }

    @Test
    fun foregroundPollingIsLeaseDrivenNotConstructionDriven() {
        val runtime = appFile("src/main/java/com/vidi/android/worker/EnforcementRuntime.kt").readText()
        val vpn = appFile("src/main/java/com/vidi/android/worker/VidiVpnService.kt").readText()

        assertFalse(runtime.contains("foreground.start()"))
        assertTrue(runtime.contains("needsUsageStatsForegroundTracking"))
        assertTrue(runtime.contains("foregroundTracking.set"))
        assertTrue(runtime.contains("appBlocking.hasActivePolicy()"))
        // DNS foreground evidence stays on the existing UsageEvents path.
        assertTrue(vpn.contains("foregroundSnapshot = enforcementRuntime.foreground::dnsSnapshot"))
    }

    @Test
    fun authoritativeUnenrollmentIsTheOnlySecureLockReleaseBranch() {
        val heartbeat = appFile("src/main/java/com/vidi/android/worker/HeartbeatWorker.kt").readText()

        val removedBranch = heartbeat
            .substringAfter("CheckinOutcome.DEVICE_REMOVED")
            .substringBefore("CheckinOutcome.RETRY")
        assertTrue(removedBranch.contains("clearForAuthoritativeUnenrollment"))
        assertTrue(removedBranch.contains("releaseSecureLock ="))
        assertTrue(removedBranch.contains("MonitoringShutdown"))

        val retryBranch = heartbeat.substringAfter("CheckinOutcome.RETRY")
        assertFalse(retryBranch.contains("clearForAuthoritativeUnenrollment"))
        assertFalse(retryBranch.contains("MonitoringShutdown"))
        assertFalse(retryBranch.contains("deviceStore.clear()"))
    }

    private fun stringKeys(file: File): Set<String> =
        Regex("<string\\s+name=\"([^\"]+)\"").findAll(file.readText())
            .map { it.groupValues[1] }
            .toSet()

    private fun codeOnly(source: String): String =
        source
            .replace(Regex("/\\*.*?\\*/", RegexOption.DOT_MATCHES_ALL), "")
            .replace(Regex("//[^\n]*"), "")

    private fun appFile(relativePath: String): File = File(androidRoot(), "app/$relativePath")

    private fun androidRoot(): File {
        var current = File(System.getProperty("user.dir") ?: ".").absoluteFile
        repeat(10) {
            if (File(current, "app/src/main/AndroidManifest.xml").isFile) {
                return current
            }
            if (File(current, "android/app/src/main/AndroidManifest.xml").isFile) {
                return File(current, "android")
            }
            current = current.parentFile ?: return@repeat
        }
        error("Android module root not found from ${System.getProperty("user.dir")}")
    }
}
