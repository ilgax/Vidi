package com.vidi.android.ui.screens

import org.junit.Assert.*
import org.junit.Test

class LogsTest {
    @Test fun commandIsBoundedDumpOfOwnLog() {
        assertEquals(listOf("logcat", "-d", "-v", "time", "-t", "$APP_LOG_LINES"), appLogCommand(false))
        assertEquals("*:W", appLogCommand(true).last())
    }

    @Test fun bufferMarkersAndBlankLinesAreDropped() {
        val raw = "--------- beginning of main\n10-02 W/PasskeyFactor( 1): failed\n\n--------- beginning of crash\nnext\n"
        assertEquals(listOf("10-02 W/PasskeyFactor( 1): failed", "next"), cleanAppLog(raw))
    }

    @Test fun vpnStatusPrecedesAppLog() {
        assertEquals(listOf("== VPN ==", "tunnel", "", "== App log ==", "line"),
            combinedLogLines(listOf("tunnel"), listOf("line")))
        assertEquals("Loading…", combinedLogLines(emptyList(), null).last())
        assertEquals("No log entries.", combinedLogLines(emptyList(), emptyList()).last())
    }
}
