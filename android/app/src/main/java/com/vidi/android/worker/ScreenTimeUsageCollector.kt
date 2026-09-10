package com.vidi.android.worker

import android.app.usage.UsageStatsManager
import android.app.usage.UsageEvents
import android.content.Context
import android.content.Intent
import android.content.pm.ApplicationInfo
import android.content.pm.PackageManager
import android.os.Build
import com.vidi.android.data.api.ScreenTimeEntryBody
import java.time.Instant

internal data class RawScreenTimeUsage(
    val packageName: String,
    val foregroundMs: Long,
)

internal data class RawScreenTimeEvent(
    val packageName: String,
    val className: String?,
    val timestampMs: Long,
    val eventType: Int,
)

internal fun interface UsageEventsSource {
    fun query(beginTimeMillis: Long, endTimeMillis: Long): List<RawScreenTimeEvent>
}

internal interface UsageStatsPackageMetadata {
    fun excludedPackages(): Set<String>

    fun labelFor(packageName: String): String?
    fun categoryFor(packageName: String): Int? = null
}

internal object ScreenTimeUsageProcessor {
    const val MAX_APPS = 200

    fun process(
        usage: Iterable<RawScreenTimeUsage>,
        excludedPackages: Set<String>,
        labelFor: (String) -> String?,
        maxForegroundMs: Long = Long.MAX_VALUE,
        categoryFor: (String) -> Int? = { null },
    ): List<ScreenTimeEntryBody> {
        val totals = linkedMapOf<String, Long>()
        for (row in usage) {
            if (row.foregroundMs <= 0L || row.packageName.isBlank()) continue
            if (row.packageName in excludedPackages || isPermissionController(row.packageName)) continue
            val current = totals[row.packageName] ?: 0L
            totals[row.packageName] = saturatedAdd(current, row.foregroundMs, maxForegroundMs)
        }

        return totals.map { (packageName, foregroundMs) ->
            ScreenTimeEntryBody(
                package_name = packageName,
                app_label = boundedText(labelFor(packageName), 256),
                foreground_ms = foregroundMs,
                app_category = categoryFor(packageName)?.takeIf { it in 0..255 },
            )
        }
            .filter { it.foreground_ms > 0L }
            .sortedWith(
                compareByDescending<ScreenTimeEntryBody> { it.foreground_ms }
                    .thenBy { it.package_name },
            )
            .take(MAX_APPS)
    }

    private fun saturatedAdd(current: Long, increment: Long, limit: Long): Long {
        if (limit <= 0L) return 0L
        if (current >= limit || increment >= limit - current) return limit
        return current + increment
    }

    internal fun isPermissionController(packageName: String): Boolean {
        val normalized = packageName.lowercase()
        return normalized == "com.android.permissioncontroller" ||
            normalized == "com.google.android.permissioncontroller" ||
            normalized.contains("permissioncontroller") ||
            normalized.endsWith(".packageinstaller")
    }

    internal fun boundedText(value: String?, maxBytes: Int): String? {
        val cleaned = value
            ?.replace('\u0000', ' ')
            ?.replace('\r', ' ')
            ?.replace('\n', ' ')
            ?.trim()
            ?.takeIf(String::isNotEmpty)
            ?: return null
        val result = StringBuilder()
        var bytes = 0
        cleaned.codePoints().forEach { codePoint ->
            val rendered = String(Character.toChars(codePoint))
            val nextBytes = rendered.toByteArray(Charsets.UTF_8).size
            if (bytes + nextBytes <= maxBytes) {
                result.append(rendered)
                bytes += nextBytes
            }
        }
        return result.toString().trim().takeIf(String::isNotEmpty)
    }
}

internal object ScreenTimeEventProcessor {
    @Suppress("DEPRECATION")
    private const val FOREGROUND_EVENT = UsageEvents.Event.MOVE_TO_FOREGROUND

    @Suppress("DEPRECATION")
    private const val BACKGROUND_EVENT = UsageEvents.Event.MOVE_TO_BACKGROUND

    private const val DEVICE_SHUTDOWN_EVENT = 19

    fun aggregate(
        events: Iterable<RawScreenTimeEvent>,
        rangeStartMs: Long,
        rangeEndMs: Long,
    ): List<RawScreenTimeUsage> {
        require(rangeEndMs > rangeStartMs) { "screen-time range must be positive" }
        val activeClasses = mutableMapOf<String, MutableSet<String>>()
        val foregroundStartedAt = mutableMapOf<String, Long>()
        val totals = mutableMapOf<String, Long>()

        fun closePackage(packageName: String, timestampMs: Long) {
            val startedAt = foregroundStartedAt.remove(packageName) ?: return
            val boundedStart = maxOf(startedAt, rangeStartMs)
            val boundedEnd = minOf(timestampMs, rangeEndMs)
            if (boundedEnd > boundedStart) {
                totals[packageName] = (totals[packageName] ?: 0L) + (boundedEnd - boundedStart)
            }
        }

        for (event in events.sortedBy(RawScreenTimeEvent::timestampMs)) {
            if (event.timestampMs >= rangeEndMs) break
            when (event.eventType) {
                FOREGROUND_EVENT -> {
                    if (event.packageName.isBlank()) continue
                    val classes = activeClasses.getOrPut(event.packageName) { mutableSetOf() }
                    if (classes.isEmpty()) foregroundStartedAt[event.packageName] = event.timestampMs
                    classes.add(event.className.orEmpty())
                }
                BACKGROUND_EVENT -> {
                    val classes = activeClasses[event.packageName] ?: continue
                    if (event.className == null) classes.clear() else classes.remove(event.className)
                    if (classes.isEmpty()) {
                        closePackage(event.packageName, event.timestampMs)
                        activeClasses.remove(event.packageName)
                    }
                }
                DEVICE_SHUTDOWN_EVENT -> {
                    activeClasses.keys.toList().forEach { closePackage(it, event.timestampMs) }
                    activeClasses.clear()
                }
            }
        }
        activeClasses.keys.forEach { closePackage(it, rangeEndMs) }
        return totals.map { (packageName, foregroundMs) ->
            RawScreenTimeUsage(packageName, foregroundMs)
        }
    }
}

internal class AndroidUsageEventsSource(
    context: Context,
) : UsageEventsSource {
    private val usageStatsManager = context.getSystemService(UsageStatsManager::class.java)

    override fun query(beginTimeMillis: Long, endTimeMillis: Long): List<RawScreenTimeEvent> {
        val usageEvents = usageStatsManager.queryEvents(beginTimeMillis, endTimeMillis)
            ?: return emptyList()
        val result = mutableListOf<RawScreenTimeEvent>()
        val event = UsageEvents.Event()
        while (usageEvents.hasNextEvent()) {
            if (!usageEvents.getNextEvent(event)) break
            result.add(
                RawScreenTimeEvent(
                    packageName = event.packageName.orEmpty(),
                    className = event.className,
                    timestampMs = event.timeStamp,
                    eventType = event.eventType,
                ),
            )
        }
        return result
    }
}

internal class AndroidUsageStatsPackageMetadata(
    private val context: Context,
) : UsageStatsPackageMetadata {
    private val packageManager = context.packageManager

    override fun excludedPackages(): Set<String> {
        val homeIntent = Intent(Intent.ACTION_MAIN).addCategory(Intent.CATEGORY_HOME)
        return buildSet {
            add(context.packageName)
            add("com.android.systemui")
            queryPackages(homeIntent).forEach(::add)
        }
    }

    override fun labelFor(packageName: String): String? = try {
        packageManager.getApplicationLabel(applicationInfo(packageName)).toString()
    } catch (_: PackageManager.NameNotFoundException) {
        null
    } catch (_: SecurityException) {
        null
    }

    override fun categoryFor(packageName: String): Int? = try {
        applicationInfo(packageName).category.takeIf { it != ApplicationInfo.CATEGORY_UNDEFINED }
    } catch (_: PackageManager.NameNotFoundException) {
        null
    } catch (_: SecurityException) {
        null
    }

    private fun applicationInfo(packageName: String): ApplicationInfo =
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
            packageManager.getApplicationInfo(
                packageName,
                PackageManager.ApplicationInfoFlags.of(0L),
            )
        } else {
            @Suppress("DEPRECATION")
            packageManager.getApplicationInfo(packageName, 0)
        }

    private fun queryPackages(intent: Intent): Set<String> {
        val activities = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
            packageManager.queryIntentActivities(
                intent,
                PackageManager.ResolveInfoFlags.of(PackageManager.MATCH_ALL.toLong()),
            )
        } else {
            @Suppress("DEPRECATION")
            packageManager.queryIntentActivities(intent, PackageManager.MATCH_ALL)
        }
        return activities.mapNotNull { it.activityInfo?.packageName }.toSet()
    }
}

internal class ScreenTimeUsageCollector(
    private val usageEventsSource: UsageEventsSource,
    private val packageMetadata: UsageStatsPackageMetadata,
) {
    constructor(context: Context) : this(
        usageEventsSource = AndroidUsageEventsSource(context),
        packageMetadata = AndroidUsageStatsPackageMetadata(context),
    )

    fun collect(rangeStart: Instant, rangeEnd: Instant): List<ScreenTimeEntryBody> {
        require(rangeEnd.isAfter(rangeStart)) { "screen-time range must be positive" }
        val beginMillis = rangeStart.toEpochMilli()
        val endMillis = rangeEnd.toEpochMilli()
        val maxForegroundMs = endMillis - beginMillis
        val queryStartMillis = maxOf(0L, beginMillis - STATE_LOOKBACK_MS)
        val events = usageEventsSource.query(queryStartMillis, endMillis)
        val stats = ScreenTimeEventProcessor.aggregate(events, beginMillis, endMillis)
        return ScreenTimeUsageProcessor.process(
            usage = stats,
            excludedPackages = packageMetadata.excludedPackages(),
            labelFor = packageMetadata::labelFor,
            maxForegroundMs = maxForegroundMs,
            categoryFor = packageMetadata::categoryFor,
        )
    }

    private companion object {
        const val STATE_LOOKBACK_MS = 24L * 60L * 60L * 1_000L
    }
}
