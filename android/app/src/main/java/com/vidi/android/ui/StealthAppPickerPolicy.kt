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

    private fun normalize(value: String): String = value
        .filterNot(Char::isWhitespace)
        .lowercase(Locale.ROOT)
}
