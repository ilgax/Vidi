package com.vidi.android.worker

import android.content.ComponentName
import android.content.Context
import android.content.pm.PackageManager
import android.media.MediaMetadata
import android.media.session.MediaController
import android.media.session.MediaSession
import android.media.session.MediaSessionManager
import android.media.session.PlaybackState
import android.util.Log
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.asCoroutineDispatcher
import kotlinx.coroutines.channels.BufferOverflow
import java.util.concurrent.Executors
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.collect
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch

/**
 * Observes every active MediaSession exposed to Vidi's approved notification
 * listener. There is no package allowlist or denylist: all sessions Android
 * reports are tracked, and each active controller is identified separately so
 * simultaneous sessions (including same-package sessions) coexist.
 *
 * Callbacks only enqueue cheap events; persistence and upload scheduling run on
 * a single consumer coroutine, never on the callback thread.
 */
class MediaSessionCollector(
    context: Context,
    private val runtime: MediaActivityRuntime,
    private val scope: CoroutineScope,
    private val listenerComponent: ComponentName,
    private val checkpointIntervalMs: Long = MEDIA_ACTIVITY_CHECKPOINT_INTERVAL_MS,
) {
    private val appContext = context.applicationContext
    private val mediaSessionManager =
        appContext.getSystemService(Context.MEDIA_SESSION_SERVICE) as? MediaSessionManager
    private val labelCache = mutableMapOf<String, String>()
    private val identityIndex = MediaSessionIdentityIndex<MediaSession.Token>()
    private val bindings = mutableMapOf<String, ControllerBinding>()
    private val lastMetadata = mutableMapOf<String, MediaMetadataFields>()
    private val lastPlaybackState = mutableMapOf<String, Int>()
    private val checkpointCadence = MediaCheckpointCadence(initiallyEnrolled = false)
    private var eventChannel = Channel<SessionEvent>(Channel.UNLIMITED)
    private var consumerJob: Job? = null
    private var checkpointJob: Job? = null
    private var enrollmentJob: Job? = null
    private var started = false
    private var artworkJob: Job? = null
    private val artworkProcessor = MediaArtworkProcessor(appContext)
    private val artworkRequests = Channel<ArtworkRequest>(16, BufferOverflow.DROP_OLDEST)
    private data class ArtworkRequest(val epoch: Long, val identity: com.vidi.android.data.local.EnrollmentIdentity, val key: String, val title: String?, val packageName: String, val metadata: MediaMetadata?)

    private data class ControllerBinding(
        val token: MediaSession.Token,
        val controller: MediaController,
        val callback: MediaController.Callback,
    )

    private sealed interface SessionEvent {
        data class Artwork(val epoch: Long, val key: String, val title: String?, val packageName: String, val metadata: MediaMetadata?) : SessionEvent
        data class Added(
            val key: String,
            val packageName: String,
            val appName: String,
            val metadata: MediaMetadataFields,
            val playing: Boolean,
        ) : SessionEvent

        data class Playback(
            val key: String,
            val playing: Boolean,
            val endReason: String,
        ) : SessionEvent

        data class Metadata(
            val key: String,
            val fields: MediaMetadataFields,
        ) : SessionEvent

        data class Removed(val key: String) : SessionEvent

        data object Checkpoint : SessionEvent
    }

    private val sessionsChangedListener =
        MediaSessionManager.OnActiveSessionsChangedListener { controllers ->
            onActiveSessionsChanged(controllers)
        }

    fun start() {
        val manager = mediaSessionManager ?: return
        if (started) return
        started = true
        if (eventChannel.isClosedForSend) {
            eventChannel = Channel(Channel.UNLIMITED)
        }
        artworkJob = scope.launch(artworkDispatcher) {
            for (request in artworkRequests) {
                try {
                    if (runtime.currentEnrollment() != request.identity || request.epoch != runtime.assetObservationEpoch) continue
                    val icon = artworkProcessor.appIcon(request.packageName)
                    runtime.enrichAssets(request.identity, request.key, request.title, null, icon, request.epoch)
                    if (runtime.hasPendingUploads()) MediaActivityUploadScheduler.enqueue(appContext)
                    val artwork = artworkProcessor.artwork(request.metadata)
                    runtime.enrichAssets(request.identity, request.key, request.title, artwork, null, request.epoch)
                    if (runtime.hasPendingUploads()) MediaActivityUploadScheduler.enqueue(appContext)
                } catch (_: Exception) { /* Image failures never affect playback. */ }
            }
        }
        MediaAssetUploadWorker.enqueue(appContext)
        consumerJob = scope.launch {
            for (event in eventChannel) {
                try {
                    handleEvent(event)
                } catch (exception: Exception) {
                    Log.w(TAG, "Media activity event failed", exception)
                }
            }
        }
        runCatching {
            manager.addOnActiveSessionsChangedListener(sessionsChangedListener, listenerComponent)
        }.onFailure {
            Log.w(TAG, "MediaSession listener registration failed", it)
        }
        onActiveSessionsChanged(getActiveSessions(manager))
        // Checkpointing follows real PLAYING transitions and enrollment; an idle or
        // unenrolled collector never schedules a timer and never periodically
        // writes DataStore. A fresh enrollment resyncs live sessions so
        // observation restarts from the new enrollment point without leaking
        // earlier media.
        enrollmentJob = scope.launch {
            var previous: Boolean? = null
            runtime.enrollment.collect { enrolled ->
                updateCheckpointCadence(checkpointCadence.onEnrollmentChanged(enrolled))
                if (enrolled) {
                    if (previous == false) resyncActiveSessions()
                    updateCheckpointCadence(
                        checkpointCadence.syncPlayingSessions(
                            lastPlaybackState
                                .filterValues { it == PlaybackState.STATE_PLAYING }
                                .keys,
                        ),
                    )
                }
                previous = enrolled
            }
        }
    }

    fun stop() {
        if (!started) return
        started = false
        artworkJob?.cancel()
        artworkJob = null
        checkpointJob?.cancel()
        checkpointJob = null
        checkpointCadence.reset()
        enrollmentJob?.cancel()
        enrollmentJob = null
        runCatching {
            mediaSessionManager?.removeOnActiveSessionsChangedListener(sessionsChangedListener)
        }
        for (key in bindings.keys.toList()) {
            unbind(key)
        }
        lastMetadata.clear()
        lastPlaybackState.clear()
        identityIndex.clear()
        eventChannel.close()
        consumerJob = null
    }

    private suspend fun handleEvent(event: SessionEvent) {
        when (event) {
            is SessionEvent.Added -> runtime.onSessionAdded(
                event.key,
                event.packageName,
                event.appName,
                event.metadata,
                event.playing,
            )

            is SessionEvent.Playback ->
                runtime.onPlaybackChanged(event.key, event.playing, event.endReason)

            is SessionEvent.Metadata -> runtime.onMetadataChanged(event.key, event.fields)

            is SessionEvent.Removed -> runtime.onSessionRemoved(event.key)

            is SessionEvent.Checkpoint -> runtime.checkpoint()
            is SessionEvent.Artwork -> {
                val identity = runtime.currentEnrollment()
                if (identity != null && event.epoch == runtime.assetObservationEpoch) {
                    artworkRequests.trySend(ArtworkRequest(event.epoch, identity, event.key, event.title, event.packageName, event.metadata))
                }
            }
        }
        if (runtime.hasPendingUploads()) {
            MediaActivityUploadScheduler.enqueue(appContext)
        }
    }

    private fun onActiveSessionsChanged(controllers: List<MediaController>?) {
        if (!started) return
        val current = controllers.orEmpty()
        val seen = mutableSetOf<String>()
        for (controller in current) {
            val key = sessionKeyFor(controller)
            seen += key
            if (bindings.containsKey(key)) {
                // Re-inspect state and metadata in case callbacks were missed.
                reInspect(key, controller)
                continue
            }
            bindController(key, controller.sessionToken, controller)
        }
        for (key in bindings.keys.toList()) {
            if (key !in seen) {
                Log.d(TAG, "controller removed key=$key")
                unbind(key)
            }
        }
    }

    private fun bindController(key: String, token: MediaSession.Token, controller: MediaController) {
        val packageName = controller.packageName ?: return
        val callback = object : MediaController.Callback() {
            override fun onPlaybackStateChanged(state: PlaybackState?) {
                dispatchPlayback(key, state)
            }

            override fun onMetadataChanged(metadata: MediaMetadata?) {
                dispatchMetadata(key, metadata)
            }

            override fun onSessionDestroyed() {
                Log.d(TAG, "controller destroyed key=$key")
                unbind(key)
            }
        }
        runCatching { controller.registerCallback(callback) }
            .onFailure { Log.w(TAG, "MediaSession callback registration failed", it) }
        bindings[key] = ControllerBinding(token, controller, callback)
        val metadata = mediaMetadataFields(controller.metadata)
        lastMetadata[key] = metadata
        val stateCode = controller.playbackState?.state ?: PlaybackState.STATE_NONE
        lastPlaybackState[key] = stateCode
        updateCheckpointCadence(
            checkpointCadence.onSessionPlaying(key, stateCode == PlaybackState.STATE_PLAYING),
        )
        Log.d(TAG, "controller discovered key=$key package=$packageName")
        eventChannel.trySend(
            SessionEvent.Added(
                key = key,
                packageName = packageName,
                appName = appLabel(packageName),
                metadata = metadata,
                playing = stateCode == PlaybackState.STATE_PLAYING,
            ),
        )
        dispatchArtwork(key, controller.metadata)
    }

    private fun dispatchArtwork(key: String, metadata: MediaMetadata?) {
        val packageName = bindings[key]?.controller?.packageName ?: return
        eventChannel.trySend(SessionEvent.Artwork(runtime.assetObservationEpoch, key, lastMetadata[key]?.title, packageName, metadata))
    }

    // A refresh can arrive between binding and the first callback; re-read the
    // controller so a missed transition cannot strand an open interval.
    private fun reInspect(key: String, controller: MediaController) {
        val metadata = mediaMetadataFields(controller.metadata)
        if (lastMetadata[key] != metadata) {
            dispatchMetadataFields(key, metadata)
        }
        dispatchArtwork(key, controller.metadata)
        val stateCode = controller.playbackState?.state ?: PlaybackState.STATE_NONE
        if (lastPlaybackState[key] != stateCode) {
            dispatchState(key, stateCode)
        }
    }

    private fun dispatchPlayback(key: String, state: PlaybackState?) {
        val stateCode = state?.state ?: PlaybackState.STATE_NONE
        if (lastPlaybackState[key] == stateCode &&
            stateCode == PlaybackState.STATE_PLAYING
        ) {
            // Position-only callbacks: elapsed accounting still happens at the
            // next real transition or checkpoint.
            return
        }
        dispatchState(key, stateCode)
    }

    private fun dispatchState(key: String, stateCode: Int) {
        lastPlaybackState[key] = stateCode
        val playing = stateCode == PlaybackState.STATE_PLAYING
        updateCheckpointCadence(checkpointCadence.onSessionPlaying(key, playing))
        Log.d(TAG, "playback ${if (playing) "started" else "stopped"} key=$key state=$stateCode")
        eventChannel.trySend(
            SessionEvent.Playback(
                key = key,
                playing = playing,
                endReason = if (playing) "" else MediaMetadataPolicy.endReasonFor(stateCode),
            ),
        )
    }

    private fun dispatchMetadata(key: String, metadata: MediaMetadata?) {
        dispatchMetadataFields(key, mediaMetadataFields(metadata))
        dispatchArtwork(key, metadata)
    }

    private fun dispatchMetadataFields(key: String, fields: MediaMetadataFields) {
        if (lastMetadata[key] == fields) return
        val previousTitle = lastMetadata[key]?.title
        if (fields.title != null && fields.title != previousTitle) {
            Log.d(TAG, "metadata title changed key=$key")
        }
        lastMetadata[key] = fields.copy(title = fields.title ?: previousTitle)
        eventChannel.trySend(SessionEvent.Metadata(key, fields))
    }

    private fun unbind(key: String) {
        val binding = bindings.remove(key) ?: return
        lastMetadata.remove(key)
        lastPlaybackState.remove(key)
        identityIndex.release(key)
        updateCheckpointCadence(checkpointCadence.onSessionRemoved(key))
        runCatching { binding.controller.unregisterCallback(binding.callback) }
        eventChannel.trySend(SessionEvent.Removed(key))
    }

    private fun getActiveSessions(manager: MediaSessionManager): List<MediaController> =
        runCatching { manager.getActiveSessions(listenerComponent) }
            .onFailure { Log.w(TAG, "MediaSession enumeration failed", it) }
            .getOrDefault(emptyList())

    private fun sessionKeyFor(controller: MediaController): String {
        val token = controller.sessionToken
        identityIndex.keyFor(token)?.let { return it }
        return identityIndex.allocate(token)
    }

    // Re-establishes live sessions after enrollment, restarting observation
    // from this point without depending on a future state callback.
    private fun resyncActiveSessions() {
        if (!started) return
        for ((key, binding) in bindings) {
            val packageName = binding.controller.packageName ?: continue
            val metadata = mediaMetadataFields(binding.controller.metadata)
            lastMetadata[key] = metadata
            val stateCode = binding.controller.playbackState?.state ?: PlaybackState.STATE_NONE
            lastPlaybackState[key] = stateCode
            updateCheckpointCadence(
                checkpointCadence.onSessionPlaying(key, stateCode == PlaybackState.STATE_PLAYING),
            )
            eventChannel.trySend(
                SessionEvent.Added(
                    key = key,
                    packageName = packageName,
                    appName = appLabel(packageName),
                    metadata = metadata,
                    playing = stateCode == PlaybackState.STATE_PLAYING,
                ),
            )
            dispatchArtwork(key, binding.controller.metadata)
        }
    }

    private fun updateCheckpointCadence(action: MediaCheckpointCadenceAction) {
        when (action) {
            MediaCheckpointCadenceAction.START -> {
                if (started && checkpointJob == null) {
                    checkpointJob = scope.launch {
                        while (isActive) {
                            delay(checkpointIntervalMs)
                            eventChannel.trySend(SessionEvent.Checkpoint)
                        }
                    }
                }
            }

            MediaCheckpointCadenceAction.STOP -> {
                checkpointJob?.cancel()
                checkpointJob = null
            }

            MediaCheckpointCadenceAction.NONE -> Unit
        }
    }

    private fun appLabel(packageName: String): String = labelCache.getOrPut(packageName) {
        runCatching {
            val flags = PackageManager.ApplicationInfoFlags.of(0)
            val info = appContext.packageManager.getApplicationInfo(packageName, flags)
            appContext.packageManager.getApplicationLabel(info).toString().trim()
        }.getOrNull()?.takeIf { it.isNotEmpty() } ?: packageName
    }

    private fun mediaMetadataFields(metadata: MediaMetadata?): MediaMetadataFields {
        if (metadata == null) return MediaMetadataFields()
        val displayTitle =
            MediaMetadataPolicy.normalizeText(metadata.getString(MediaMetadata.METADATA_KEY_DISPLAY_TITLE))
        val title = displayTitle
            ?: MediaMetadataPolicy.normalizeText(metadata.getString(MediaMetadata.METADATA_KEY_TITLE))
        val artist =
            MediaMetadataPolicy.normalizeText(metadata.getString(MediaMetadata.METADATA_KEY_ARTIST))
        val creator = artist
            ?: MediaMetadataPolicy.normalizeText(metadata.getString(MediaMetadata.METADATA_KEY_AUTHOR))
        val subtitle = MediaMetadataPolicy.normalizeText(
            metadata.getString(MediaMetadata.METADATA_KEY_DISPLAY_SUBTITLE),
        )
        val duration = metadata.getLong(MediaMetadata.METADATA_KEY_DURATION).takeIf { it > 0L }
        return MediaMetadataFields(
            title = title,
            creator = creator,
            subtitle = subtitle,
            durationMs = duration,
        )
    }

    companion object {
        private val artworkDispatcher = Executors.newSingleThreadExecutor { task ->
            Thread(task, "media-artwork").apply { isDaemon = true }
        }.asCoroutineDispatcher()
        private const val TAG = "MediaActivity"
    }
}