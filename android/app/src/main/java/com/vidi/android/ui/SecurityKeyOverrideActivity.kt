package com.vidi.android.ui

import android.os.Bundle
import android.view.WindowManager
import android.widget.Toast
import androidx.activity.ComponentActivity
import androidx.activity.OnBackPressedCallback
import androidx.activity.compose.setContent
import androidx.compose.foundation.layout.*
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import androidx.core.view.WindowCompat
import androidx.core.view.WindowInsetsCompat
import androidx.core.view.WindowInsetsControllerCompat
import androidx.credentials.CredentialManager
import androidx.credentials.GetCredentialRequest
import androidx.credentials.GetPublicKeyCredentialOption
import androidx.credentials.PublicKeyCredential
import androidx.lifecycle.lifecycleScope
import com.vidi.android.R
import com.vidi.android.data.local.DeviceStore
import com.vidi.android.ui.theme.VidiTheme
import com.vidi.android.worker.EnforcementRuntime
import com.vidi.android.worker.LocalWebAuthnAttempt
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch

/** Ephemeral opaque handoff, accessible only using an in-memory gesture capability. */
class SecurityKeyOverrideActivity : ComponentActivity() {
    private var token = ""
    private var revision: Long? = null
    @Volatile private var started = false
    @Volatile private var drawn = false
    private var busy by mutableStateOf(false)
    private var ready by mutableStateOf(false)
    private val runtime get() = EnforcementRuntime.existing()

    internal fun contained(): Boolean = started && drawn && window.decorView.isAttachedToWindow &&
        !isFinishing && !isDestroyed

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        token = intent.getStringExtra("ceremony").orEmpty()
        if (savedInstanceState != null || token.isBlank() || runtime == null) { finish(); return }
        window.addFlags(WindowManager.LayoutParams.FLAG_SECURE)
        WindowCompat.setDecorFitsSystemWindows(window, false)
        WindowInsetsControllerCompat(window, window.decorView).hide(WindowInsetsCompat.Type.systemBars())
        onBackPressedDispatcher.addCallback(this, object : OnBackPressedCallback(true) {
            override fun handleOnBackPressed() { cancel() }
        })
        setContent {
            VidiTheme {
                Surface(modifier = Modifier.fillMaxSize()) {
                    Column(modifier = Modifier.fillMaxSize().systemBarsPadding().padding(32.dp),
                        verticalArrangement = Arrangement.Center, horizontalAlignment = Alignment.CenterHorizontally) {
                        Text(stringResource(R.string.security_key_override_title), style = MaterialTheme.typography.headlineMedium)
                        Spacer(Modifier.height(24.dp))
                        Text(stringResource(R.string.security_key_override_description), textAlign = TextAlign.Center)
                        Spacer(Modifier.height(24.dp))
                        Button(enabled = ready && !busy, onClick = ::authenticate) {
                            Text(stringResource(R.string.security_key_override_use))
                        }
                        TextButton(onClick = ::cancel) { Text(stringResource(R.string.security_key_override_cancel)) }
                    }
                }
            }
        }
        // Keep the existing overlay until our complete opaque frame has drawn.
        window.decorView.viewTreeObserver.addOnPreDrawListener(object : android.view.ViewTreeObserver.OnPreDrawListener {
            override fun onPreDraw(): Boolean {
                window.decorView.viewTreeObserver.removeOnPreDrawListener(this)
                window.decorView.viewTreeObserver.registerFrameCommitCallback {
                    runOnUiThread {
                        drawn = true
                        revision = runtime?.claimLocalOverride(token, this@SecurityKeyOverrideActivity)
                        ready = revision != null
                        if (!ready) cancel()
                    }
                }
                return true
            }
        })
    }

    override fun onStart() { super.onStart(); started = true }

    private fun authenticate() {
        if (busy) return
        val currentRevision = revision ?: return cancel()
        busy = true
        lifecycleScope.launch {
            try {
                val store = DeviceStore(this@SecurityKeyOverrideActivity)
                val identity = store.enrollmentIdentity() ?: error("No enrollment")
                val authorization = store.localLockAuthorization() ?: error("No authorization")
                val attempt = LocalWebAuthnAttempt(authorization.verifier)
                if (runtime?.localOverrideValid(token, currentRevision) != true) error("Ceremony lost")
                val result = CredentialManager.create(this@SecurityKeyOverrideActivity).getCredential(
                    this@SecurityKeyOverrideActivity,
                    GetCredentialRequest(listOf(GetPublicKeyCredentialOption(attempt.requestJson())),
                        preferImmediatelyAvailableCredentials = false),
                )
                val assertion = (result.credential as? PublicKeyCredential)?.authenticationResponseJson
                    ?: error("Wrong response type")
                if (runtime?.completeLocalOverride(token, currentRevision, identity, authorization, attempt, assertion) != true) {
                    error("Verification failed")
                }
                finish()
            } catch (cancelled: CancellationException) {
                cancel()
                throw cancelled
            } catch (_: Exception) {
                Toast.makeText(this@SecurityKeyOverrideActivity, R.string.security_key_override_failed, Toast.LENGTH_SHORT).show()
                cancel()
            } finally {
                busy = false
            }
        }
    }

    private fun cancel() { runtime?.cancelLocalOverride(token); finish() }

    override fun onWindowFocusChanged(hasFocus: Boolean) {
        super.onWindowFocusChanged(hasFocus)
        if (!hasFocus && ready && !busy) cancel()
    }

    override fun onStop() {
        started = false
        runtime?.cancelLocalOverride(token)
        super.onStop()
        finish()
    }

    override fun onDestroy() {
        runtime?.cancelLocalOverride(token)
        super.onDestroy()
    }
}
