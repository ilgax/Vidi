package com.vidi.android.worker

import com.vidi.android.data.api.ScreenTimeEntryBody

/**
 * Removes user-selected apps from screen-time reports while stealth mode is
 * active. Real usage data is retained for everything else, so the report
 * stays plausible: only the hidden packages disappear.
 */
internal object ScreenTimeRedactionPolicy {
    fun redact(
        entries: List<ScreenTimeEntryBody>,
        hiddenPackages: Set<String>,
    ): List<ScreenTimeEntryBody> {
        if (hiddenPackages.isEmpty()) return entries
        return entries.filterNot { it.package_name in hiddenPackages }
    }
}
