package com.vidi.android.worker

internal enum class MediaCheckpointCadenceAction {
    START,
    STOP,
    NONE,
}

/**
 * Event-driven checkpoint cadence. The single recurring checkpoint loop runs
 * only while at least one MediaSession is PLAYING; an idle collector never
 * schedules a timer and never periodically writes DataStore. Additional
 * simultaneous playing sessions reuse the existing cadence.
 */
internal class MediaCheckpointCadence {
    private val playingSessions = linkedSetOf<String>()

    var isActive: Boolean = false
        private set

    fun onSessionPlaying(sessionKey: String, playing: Boolean): MediaCheckpointCadenceAction {
        val changed = if (playing) {
            playingSessions.add(sessionKey)
        } else {
            playingSessions.remove(sessionKey)
        }
        if (!changed) return MediaCheckpointCadenceAction.NONE
        return reconcile()
    }

    fun onSessionRemoved(sessionKey: String): MediaCheckpointCadenceAction {
        if (!playingSessions.remove(sessionKey)) return MediaCheckpointCadenceAction.NONE
        return reconcile()
    }

    fun reset(): MediaCheckpointCadenceAction {
        playingSessions.clear()
        if (!isActive) return MediaCheckpointCadenceAction.NONE
        isActive = false
        return MediaCheckpointCadenceAction.STOP
    }

    private fun reconcile(): MediaCheckpointCadenceAction {
        val shouldRun = playingSessions.isNotEmpty()
        if (shouldRun == isActive) return MediaCheckpointCadenceAction.NONE
        isActive = shouldRun
        return if (shouldRun) {
            MediaCheckpointCadenceAction.START
        } else {
            MediaCheckpointCadenceAction.STOP
        }
    }
}