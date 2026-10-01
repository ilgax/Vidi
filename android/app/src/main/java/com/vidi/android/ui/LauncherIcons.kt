package com.vidi.android.ui

import android.content.ComponentName
import android.content.Context
import android.content.pm.PackageManager

/**
 * Picks the launcher icon. Launcher icons cannot come from the server, so each
 * teacher icon ships as an `activity-alias` in the manifest and the teacher's
 * branding names it by key. Exactly one alias is enabled at a time.
 */
internal object LauncherIcons {
    const val DEFAULT_ALIAS = "com.vidi.android.LauncherDefault"

    /** Bundled teacher icons, by the key a teacher's branding uses. */
    val teacherAliases: Map<String, String> = mapOf(
        "umit_yilmaz" to "com.vidi.android.LauncherUmitYilmaz",
    )

    val allAliases: List<String> get() = listOf(DEFAULT_ALIAS) + teacherAliases.values

    /** Unknown keys, such as one a newer release bundles, keep the Vidi icon. */
    fun aliasFor(key: String?): String = key?.let(teacherAliases::get) ?: DEFAULT_ALIAS

    /**
     * The alias states to write so that only [target] stays enabled, enabling
     * it first so the app never lacks a launcher entry. Empty when nothing
     * changes: every switch can make the launcher redraw or drop a home-screen
     * shortcut, so it only happens when the icon really changes.
     */
    fun changes(target: String, enabled: (String) -> Boolean): List<Pair<String, Boolean>> {
        val enable = if (enabled(target)) emptyList() else listOf(target to true)
        val disable = allAliases.filter { it != target && enabled(it) }.map { it to false }
        return enable + disable
    }

    /** Shows the icon named by [key], or the Vidi icon for null or unknown keys. */
    fun apply(context: Context, key: String?) {
        val packageManager = context.packageManager
        fun enabled(alias: String): Boolean =
            when (packageManager.getComponentEnabledSetting(ComponentName(context, alias))) {
                PackageManager.COMPONENT_ENABLED_STATE_ENABLED -> true
                // Unchanged since install: the manifest enables only the default.
                PackageManager.COMPONENT_ENABLED_STATE_DEFAULT -> alias == DEFAULT_ALIAS
                else -> false
            }
        for ((alias, enable) in changes(aliasFor(key), ::enabled)) {
            packageManager.setComponentEnabledSetting(
                ComponentName(context, alias),
                if (enable) PackageManager.COMPONENT_ENABLED_STATE_ENABLED
                else PackageManager.COMPONENT_ENABLED_STATE_DISABLED,
                PackageManager.DONT_KILL_APP,
            )
        }
    }
}
