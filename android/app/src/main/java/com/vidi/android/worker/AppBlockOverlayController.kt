package com.vidi.android.worker

import android.content.Context
import android.content.Intent
import android.graphics.Bitmap
import android.graphics.PixelFormat
import android.os.Handler
import android.os.Looper
import android.provider.Settings
import android.util.Log
import android.view.Gravity
import android.view.KeyEvent
import android.view.View
import android.view.WindowManager
import android.widget.EditText
import android.text.InputFilter
import android.widget.LinearLayout
import androidx.core.graphics.drawable.toBitmap
import coil.imageLoader
import coil.request.ImageRequest
import coil.request.SuccessResult
import com.vidi.android.R
import com.vidi.android.data.local.BrandingImages
import com.vidi.android.data.local.DeviceStore
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.async
import kotlinx.coroutines.launch
import kotlinx.coroutines.CancellationException
import com.vidi.android.data.api.ApiClient
import com.vidi.android.data.api.AppAccessSubmission
import com.vidi.android.data.api.AppAccessRequest
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext

internal class AppBlockOverlayController(
    private val context: Context,
    private val scope: CoroutineScope,
    private val deviceStore: DeviceStore,
) {
    private val windowManager = context.getSystemService(Context.WINDOW_SERVICE) as WindowManager
    private var root: View? = null
    private var shownPackage: String? = null
    private var shownReason: String? = null
    private var photoJob: kotlinx.coroutines.Job? = null
    private val photo = scope.async(Dispatchers.IO) {
        try {
            android.graphics.BitmapFactory.decodeResource(context.resources, R.drawable.app_block_hero)
        } catch (failure: Exception) {
            Log.w("AppBlockOverlay", "Unable to load local blocker artwork", failure)
            null
        }
    }

    /** The teacher's app block image, from the shared image cache when offline. */
    private suspend fun teacherPhoto(): Bitmap? {
        val url = BrandingImages.displayableUrl(deviceStore.appBlockImageUrlFlow.first())
            ?: return null
        val result = context.imageLoader.execute(
            ImageRequest.Builder(context).data(url).allowHardware(false).build(),
        )
        return (result as? SuccessResult)?.drawable?.toBitmap()
    }

    suspend fun show(
        packageName: String,
        appLabel: String,
        reasonMessage: String,
        availabilityMessage: String? = null,
        requestsAllowed: Boolean = false,
        request: AppAccessRequest? = null,
    ) = withContext(Dispatchers.Main.immediate) {
        showOnMain(packageName, appLabel, reasonMessage, availabilityMessage, requestsAllowed, request)
    }

    suspend fun hide() = withContext(Dispatchers.Main.immediate) {
        hideOnMain()
    }

    private fun showOnMain(
        packageName: String,
        appLabel: String,
        reasonMessage: String,
        availabilityMessage: String?,
        requestsAllowed: Boolean,
        request: AppAccessRequest?,
    ) {
        if (!Settings.canDrawOverlays(context)) {
            hideOnMain()
            return
        }
        val displayKey = listOf(reasonMessage, availabilityMessage.orEmpty(), requestsAllowed.toString(), request?.status.orEmpty()).joinToString("\u0000")
        if (shownPackage == packageName && shownReason == displayKey && root != null) return
        hideOnMain()

        val screen = AppBlockScreen(context, appLabel, packageName, availabilityMessage)
        screen.setOnKeyListener { _, keyCode, event ->
            keyCode == KeyEvent.KEYCODE_BACK && event.action == KeyEvent.ACTION_UP
        }
        screen.requestButton.visibility = if (requestsAllowed && request?.status != "pending") View.VISIBLE else View.GONE
        if (requestsAllowed && request?.status == "pending") {
            screen.showStatus(context.getString(R.string.access_pending))
        }
        screen.requestButton.setOnClickListener { showRequestForm(screen, packageName) }
        screen.homeButton.setOnClickListener {
            context.startActivity(Intent(Intent.ACTION_MAIN)
                .addCategory(Intent.CATEGORY_HOME).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK))
        }

        val params = WindowManager.LayoutParams(
            WindowManager.LayoutParams.MATCH_PARENT,
            WindowManager.LayoutParams.MATCH_PARENT,
            WindowManager.LayoutParams.TYPE_APPLICATION_OVERLAY,
            WindowManager.LayoutParams.FLAG_SECURE or
                WindowManager.LayoutParams.FLAG_LAYOUT_IN_SCREEN or
                WindowManager.LayoutParams.FLAG_LAYOUT_NO_LIMITS,
            PixelFormat.TRANSLUCENT,
        ).apply {
            gravity = Gravity.TOP or Gravity.START
            title = context.getString(R.string.app_block_title)
            softInputMode = WindowManager.LayoutParams.SOFT_INPUT_STATE_ALWAYS_HIDDEN
        }
        runCatching {
            windowManager.addView(screen, params)
        }.onSuccess {
                root = screen
                shownPackage = packageName
                shownReason = displayKey
                screen.requestFocus()
                // Attach the opaque blocker first. Loading is cached and never awaited by show().
                photoJob = scope.launch(Dispatchers.Main.immediate) {
                    (teacherPhoto() ?: photo.await())?.let { if (root === screen) screen.setPhoto(it) }
                }
            }.onFailure { failure ->
                Log.e(
                    "AppBlockOverlay",
                    "Failed to attach blocker package=$packageName reason=$displayKey",
                    failure,
                )
            }
    }

    private fun hideOnMain() {
        photoJob?.cancel()
        photoJob = null
        val current = root ?: return
        val packageName = shownPackage
        val reason = shownReason
        root = null
        shownPackage = null
        shownReason = null
        runCatching {
            windowManager.removeView(current)
        }.onFailure { failure ->
            Log.w(
                "AppBlockOverlay",
                "Failed to remove blocker package=$packageName reason=$reason",
                failure,
            )
        }
    }

    fun close() {
        if (Looper.myLooper() == Looper.getMainLooper()) {
            hideOnMain()
        } else {
            Handler(Looper.getMainLooper()).post(::hideOnMain)
        }
    }

    private fun showRequestForm(screen: AppBlockScreen, packageName: String) {
        screen.requestButton.visibility = View.GONE
        val form = LinearLayout(context).apply { orientation = LinearLayout.VERTICAL }
        val reason = screen.choice(R.array.access_reasons, R.string.access_reason)
        val duration = screen.choice(R.array.access_durations, R.string.access_duration)
        val message = EditText(context).apply {
            hint = context.getString(R.string.access_message)
            setTextColor(screen.palette.ink)
            setHintTextColor(screen.palette.muted)
            backgroundTintList = android.content.res.ColorStateList.valueOf(screen.palette.accent)
            filters = arrayOf(InputFilter.LengthFilter(280))
            inputType = android.text.InputType.TYPE_CLASS_TEXT or android.text.InputType.TYPE_TEXT_FLAG_MULTI_LINE or
                android.text.InputType.TYPE_TEXT_FLAG_CAP_SENTENCES
            minLines = 2
            maxLines = 3
            textSize = 16f
        }
        form.addView(screen.fieldLabel(R.string.access_reason), screen.row())
        form.addView(reason, screen.row(8))
        form.addView(message, screen.row(12))
        form.addView(screen.fieldLabel(R.string.access_duration), screen.row(16))
        form.addView(duration, screen.row(8))
        val submit = screen.action(R.string.access_submit, primary = true)
        val cancel = screen.action(R.string.access_cancel, primary = false)
        fun closeForm() {
            (context.getSystemService(Context.INPUT_METHOD_SERVICE) as android.view.inputmethod.InputMethodManager)
                .hideSoftInputFromWindow(message.windowToken, 0)
            screen.controls.removeView(form)
        }
        cancel.setOnClickListener {
            closeForm()
            screen.requestButton.visibility = View.VISIBLE
            screen.reveal(screen.requestButton)
        }
        form.addView(submit, screen.row(20))
        form.addView(cancel, screen.row(10))
        screen.controls.addView(form, screen.controls.indexOfChild(screen.homeButton), screen.row(24))
        screen.reveal(form)
        submit.setOnClickListener {
            submit.isEnabled = false
            cancel.isEnabled = false
            scope.launch(Dispatchers.Main.immediate) {
                try {
                    val response = ApiClient.api.requestAppAccess(AppAccessSubmission(
                        packageName,
                        listOf("schoolwork", "teacher", "break", "other")[reason.selectedItemPosition],
                        message.text.toString(),
                        listOf("10m", "30m", "1h", "day")[duration.selectedItemPosition],
                    ))
                    if (response.isSuccessful && response.body()?.data?.status == "pending") {
                        screen.showStatus(context.getString(R.string.access_pending))
                        closeForm()
                    } else {
                        screen.showStatus(context.getString(if (response.code() == 429) R.string.access_cooldown else R.string.access_error))
                    }
                } catch (cancelled: CancellationException) {
                    throw cancelled
                } catch (_: Exception) {
                    screen.showStatus(context.getString(R.string.access_error))
                } finally {
                    submit.isEnabled = true
                    cancel.isEnabled = true
                    if (root === screen) screen.reveal(screen.status)
                }
            }
        }
    }
}
