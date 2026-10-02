package com.vidi.android.worker

import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.os.Build
import android.util.Log
import com.vidi.android.data.api.ApiClient
import com.vidi.android.data.api.AppSnapshotBody
import com.vidi.android.data.api.AppSnapshotEntryBody
import java.security.MessageDigest
import kotlinx.coroutines.CancellationException

/**
 * Reports the launchable apps to Core, which turns changes between snapshots
 * into the teacher's app history. Only apps with a launcher entry are listed:
 * they are visible through the manifest's LAUNCHER query, so no
 * QUERY_ALL_PACKAGES declaration is needed. Uploads happen only when the list
 * changes, with a daily resend so a lost server state heals itself.
 */
object AppInventoryReporter {
    private const val TAG = "AppInventoryReporter"
    private const val PREFS = "vidi_app_inventory"
    private const val KEY_FINGERPRINT = "fingerprint"
    private const val KEY_DEVICE = "device_id"
    private const val KEY_UPLOADED_AT = "uploaded_at_ms"

    suspend fun reportIfChanged(context: Context, deviceId: String) {
        try {
            val apps = collect(context)
            val prefs = context.getSharedPreferences(PREFS, Context.MODE_PRIVATE)
            val fingerprint = AppInventoryPolicy.fingerprint(apps)
            val now = System.currentTimeMillis()
            if (!AppInventoryPolicy.shouldUpload(
                    fingerprint = fingerprint,
                    deviceId = deviceId,
                    lastFingerprint = prefs.getString(KEY_FINGERPRINT, null),
                    lastDeviceId = prefs.getString(KEY_DEVICE, null),
                    lastUploadedAtMs = prefs.getLong(KEY_UPLOADED_AT, 0L),
                    nowMs = now,
                )
            ) return
            val response = ApiClient.api.submitAppSnapshot(AppSnapshotBody(apps))
            if (response.isSuccessful) {
                prefs.edit()
                    .putString(KEY_FINGERPRINT, fingerprint)
                    .putString(KEY_DEVICE, deviceId)
                    .putLong(KEY_UPLOADED_AT, now)
                    .apply()
            } else {
                Log.w(TAG, "App snapshot rejected: ${response.code()}")
            }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (failure: Exception) {
            // The next heartbeat retries; app history is never worth failing it.
            Log.w(TAG, "App snapshot upload pending", failure)
        }
    }

    private fun collect(context: Context): List<AppSnapshotEntryBody> {
        val packageManager = context.packageManager
        val launcher = Intent(Intent.ACTION_MAIN).addCategory(Intent.CATEGORY_LAUNCHER)
        val activities = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
            packageManager.queryIntentActivities(launcher, PackageManager.ResolveInfoFlags.of(0L))
        } else {
            @Suppress("DEPRECATION")
            packageManager.queryIntentActivities(launcher, 0)
        }
        return activities
            .mapNotNull { it.activityInfo?.applicationInfo }
            .distinctBy { it.packageName }
            .filter { it.packageName != context.packageName }
            .map { info ->
                AppSnapshotEntryBody(
                    package_name = info.packageName,
                    label = AppInventoryPolicy.cleanLabel(packageManager.getApplicationLabel(info).toString()),
                    first_install_time_ms = firstInstallTime(packageManager, info.packageName),
                )
            }
            .let(AppInventoryPolicy::normalize)
    }

    private fun firstInstallTime(packageManager: PackageManager, packageName: String): Long? = try {
        val info = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
            packageManager.getPackageInfo(packageName, PackageManager.PackageInfoFlags.of(0L))
        } else {
            @Suppress("DEPRECATION")
            packageManager.getPackageInfo(packageName, 0)
        }
        info.firstInstallTime.takeIf { it > 0L }
    } catch (_: PackageManager.NameNotFoundException) {
        null
    }
}

internal object AppInventoryPolicy {
    const val MAX_APPS = 2000
    const val MAX_PACKAGE_LENGTH = 255
    const val MAX_LABEL_LENGTH = 256
    const val RESEND_INTERVAL_MS = 24L * 60 * 60 * 1000

    /** Sorted, de-duplicated and bounded to what Core accepts. */
    fun normalize(apps: List<AppSnapshotEntryBody>): List<AppSnapshotEntryBody> =
        apps
            .filter { it.package_name.isNotBlank() && it.package_name.length <= MAX_PACKAGE_LENGTH && it.package_name.trim() == it.package_name }
            .distinctBy { it.package_name }
            .sortedBy { it.package_name }
            .take(MAX_APPS)

    /** Single-line, trimmed and bounded; blank labels fall back to the package on the server. */
    fun cleanLabel(raw: String): String? =
        raw.replace(Regex("\\s+"), " ").trim().take(MAX_LABEL_LENGTH).trim().ifEmpty { null }

    /** Install times are excluded: only the set of apps and their names decide a resend. */
    fun fingerprint(apps: List<AppSnapshotEntryBody>): String {
        val digest = MessageDigest.getInstance("SHA-256")
        apps.forEach { app ->
            digest.update(app.package_name.toByteArray())
            digest.update(0)
            digest.update((app.label ?: "").toByteArray())
            digest.update(0)
        }
        return digest.digest().joinToString("") { "%02x".format(it) }
    }

    fun shouldUpload(
        fingerprint: String,
        deviceId: String,
        lastFingerprint: String?,
        lastDeviceId: String?,
        lastUploadedAtMs: Long,
        nowMs: Long,
    ): Boolean =
        fingerprint != lastFingerprint ||
            deviceId != lastDeviceId ||
            nowMs - lastUploadedAtMs !in 0 until RESEND_INTERVAL_MS
}
