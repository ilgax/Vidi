package com.vidi.android.update

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.IntentFilter
import android.util.Log
import androidx.core.content.ContextCompat
import com.vidi.android.BuildConfig
import com.vidi.android.MainActivity
import com.vidi.android.StartupLockAction
import com.vidi.android.data.local.DeviceStore
import com.vidi.android.startupLockAction
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.launch
import java.time.ZonedDateTime

/** Once a day, a phone below the minimum version opens the update screen on unlock. */
internal const val UNLOCK_UPDATE_PROMPT_INTERVAL_MS = 24L * 60L * 60L * 1000L

internal fun shouldPromptUpdateOnUnlock(
    requirement: UpdateRequirement,
    lockActive: Boolean,
    lastShownAtMs: Long,
    nowMs: Long,
): Boolean = requirement == UpdateRequirement.IMMEDIATE &&
    !lockActive &&
    (lastShownAtMs <= 0L || nowMs < lastShownAtMs || nowMs - lastShownAtMs >= UNLOCK_UPDATE_PROMPT_INTERVAL_MS)

/**
 * Students rarely open Vidi, so the required-update screen alone is never
 * seen. This brings it forward when the phone is unlocked, at most once a
 * day, with a Later button; the device keeps working either way.
 */
internal object UnlockUpdatePrompt {
    private const val TAG = "UnlockUpdatePrompt"
    private const val PREFERENCES = "unlock_update_prompt"
    private const val LAST_SHOWN_KEY = "last_shown_at_ms"

    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
    @Volatile private var registered = false

    @Synchronized
    fun register(context: Context) {
        if (registered) return
        registered = true
        val appContext = context.applicationContext
        ContextCompat.registerReceiver(appContext, object : BroadcastReceiver() {
            override fun onReceive(context: Context, intent: Intent) {
                scope.launch { promptIfDue(appContext) }
            }
        }, IntentFilter(Intent.ACTION_USER_PRESENT), ContextCompat.RECEIVER_NOT_EXPORTED)
    }

    private suspend fun promptIfDue(context: Context) {
        val store = DeviceStore(context)
        if (!hasEnrolledDeviceIdentity(store.deviceIdFlow.first())) return
        val requirement = decideUpdateRequirement(
            currentVersionCode = BuildConfig.VERSION_CODE.toLong(),
            policy = AppUpdatePolicyRepository(context).cachedPolicy(),
        )
        val lockActive = startupLockAction(store.lockStateFlow.first(), ZonedDateTime.now()) == StartupLockAction.SHOW
        val preferences = context.getSharedPreferences(PREFERENCES, Context.MODE_PRIVATE)
        val now = System.currentTimeMillis()
        if (!shouldPromptUpdateOnUnlock(requirement, lockActive, preferences.getLong(LAST_SHOWN_KEY, 0L), now)) return

        runCatching {
            context.startActivity(
                Intent(context, MainActivity::class.java)
                    .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_SINGLE_TOP)
                    .putExtra(MainActivity.EXTRA_REQUIRED_UPDATE, true)
                    .putExtra(MainActivity.EXTRA_UPDATE_FROM_UNLOCK, true),
            )
        }.onSuccess {
            preferences.edit().putLong(LAST_SHOWN_KEY, now).apply()
        }.onFailure {
            // Background starts need the overlay permission; the ongoing
            // mandatory-update notification remains the fallback.
            Log.w(TAG, "Could not open the update screen on unlock", it)
        }
    }
}
