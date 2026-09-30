package com.vidi.android.ui

import java.util.Locale

internal data class StealthAppOption(
    val packageName: String,
    val displayName: String,
)

internal object StealthAppPickerPolicy {
    fun filter(
        apps: List<StealthAppOption>,
        query: String,
    ): List<StealthAppOption> {
        val normalizedQuery = normalize(query)
        if (normalizedQuery.isEmpty()) return apps

        return apps.filter { app ->
            normalize(app.displayName).contains(normalizedQuery) ||
                normalize(app.packageName).contains(normalizedQuery)
        }
    }

    /**
     * Lists the selected apps first, keeping the existing order within the
     * selected and unselected groups.
     */
    fun selectedFirst(
        apps: List<StealthAppOption>,
        selected: Set<String>,
    ): List<StealthAppOption> {
        val (chosen, rest) = apps.partition { it.packageName in selected }
        return chosen + rest
    }

    private fun normalize(value: String): String = value
        .filterNot(Char::isWhitespace)
        .lowercase(Locale.ROOT)
}
