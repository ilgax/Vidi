package com.vidi.android.worker

internal enum class MediaCheckpointCadenceAction {
    START,
    STOP,
    NONE,
}

/**
 * Event-driven checkpoint cadence. The single recurring checkpoint loop runs
 * only while the device is enrolled and at least one MediaSession is PLAYING;
 * an idle or unenrolled collector never schedules a timer and never
 * periodically writes DataStore. Additional simultaneous playing sessions reuse
 * the existing cadence.
 */
internal class MediaCheckpointCadence(initiallyEnrolled: Boolean = true) {
    private val playingSessions = linkedSetOf<String>()
    private var enrolled = initiallyEnrolled

    var isActive: Boolean = false
        private set

    fun onEnrollmentChanged(enrolled: Boolean): MediaCheckpointCadenceAction {
        this.enrolled = enrolled
        return reconcile()
    }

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

    /** Replaces the playing set with the observed sessions and reconciles once. */
    fun syncPlayingSessions(sessionKeys: Collection<String>): MediaCheckpointCadenceAction {
        val desired = sessionKeys.toSet()
        if (desired == playingSessions.toSet()) return MediaCheckpointCadenceAction.NONE
        playingSessions.clear()
        playingSessions.addAll(desired)
        return reconcile()
    }

    fun reset(): MediaCheckpointCadenceAction {
        playingSessions.clear()
        if (!isActive) return MediaCheckpointCadenceAction.NONE
        isActive = false
        return MediaCheckpointCadenceAction.STOP
    }

    private fun reconcile(): MediaCheckpointCadenceAction {
        val shouldRun = enrolled && playingSessions.isNotEmpty()
        if (shouldRun == isActive) return MediaCheckpointCadenceAction.NONE
        isActive = shouldRun
        return if (shouldRun) {
            MediaCheckpointCadenceAction.START
        } else {
            MediaCheckpointCadenceAction.STOP
        }
    }
}