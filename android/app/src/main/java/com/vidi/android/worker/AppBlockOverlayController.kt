package com.vidi.android.worker

import android.content.Context
import android.content.Intent
import android.graphics.Color
import android.graphics.PixelFormat
import android.os.Handler
import android.os.Looper
import android.provider.Settings
import android.util.Log
import android.view.Gravity
import android.view.KeyEvent
import android.view.View
import android.view.WindowManager
import android.widget.Button
import android.widget.LinearLayout
import android.widget.TextView
import com.vidi.android.R
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext

internal class AppBlockOverlayController(
    private val context: Context,
) {
    private val windowManager = context.getSystemService(Context.WINDOW_SERVICE) as WindowManager
    private var root: View? = null
    private var shownPackage: String? = null
    private var shownReason: String? = null

    suspend fun show(
        packageName: String,
        appLabel: String,
        reasonMessage: String,
        availabilityMessage: String? = null,
    ) = withContext(Dispatchers.Main.immediate) {
        showOnMain(packageName, appLabel, reasonMessage, availabilityMessage)
    }

    suspend fun hide() = withContext(Dispatchers.Main.immediate) {
        hideOnMain()
    }

    private fun showOnMain(
        packageName: String,
        appLabel: String,
        reasonMessage: String,
        availabilityMessage: String?,
    ) {
        if (!Settings.canDrawOverlays(context)) {
            hideOnMain()
            return
        }
        val displayKey = listOf(reasonMessage, availabilityMessage.orEmpty()).joinToString("\u0000")
        if (shownPackage == packageName && shownReason == displayKey && root != null) return
        hideOnMain()

        val content = LinearLayout(context).apply {
            orientation = LinearLayout.VERTICAL
            gravity = Gravity.CENTER
            setPadding(48, 48, 48, 48)
            setBackgroundColor(Color.rgb(18, 18, 18))
            isFocusableInTouchMode = true
            isClickable = true
            setOnKeyListener { _, keyCode, event ->
                keyCode == KeyEvent.KEYCODE_BACK && event.action == KeyEvent.ACTION_UP
            }
        }
        content.addView(TextView(context).apply {
            text = context.getString(R.string.app_block_title)
            setTextColor(Color.WHITE)
            textSize = 28f
            gravity = Gravity.CENTER
        }, centeredParams())
        content.addView(TextView(context).apply {
            text = appLabel.ifBlank { packageName }
            setTextColor(Color.WHITE)
            textSize = 22f
            gravity = Gravity.CENTER
        }, centeredParams())
        content.addView(TextView(context).apply {
            text = packageName
            setTextColor(Color.GRAY)
            textSize = 12f
            gravity = Gravity.CENTER
        }, centeredParams())
        content.addView(TextView(context).apply {
            text = reasonMessage
            setTextColor(Color.LTGRAY)
            textSize = 16f
            gravity = Gravity.CENTER
        }, centeredParams())
        if (!availabilityMessage.isNullOrBlank()) {
            content.addView(TextView(context).apply {
                text = availabilityMessage
                setTextColor(Color.LTGRAY)
                textSize = 14f
                gravity = Gravity.CENTER
            }, centeredParams())
        }
        content.addView(Button(context).apply {
            text = context.getString(R.string.app_block_go_home)
            setOnClickListener {
                context.startActivity(
                    Intent(Intent.ACTION_MAIN)
                        .addCategory(Intent.CATEGORY_HOME)
                        .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK),
                )
            }
        }, centeredParams())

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
            windowManager.addView(content, params)
        }.onSuccess {
                root = content
                shownPackage = packageName
                shownReason = displayKey
                content.requestFocus()
            }.onFailure { failure ->
                Log.e(
                    "AppBlockOverlay",
                    "Failed to attach blocker package=$packageName reason=$displayKey",
                    failure,
                )
            }
    }

    private fun hideOnMain() {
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

    private fun centeredParams(): LinearLayout.LayoutParams = LinearLayout.LayoutParams(
        LinearLayout.LayoutParams.MATCH_PARENT,
        LinearLayout.LayoutParams.WRAP_CONTENT,
    ).apply { gravity = Gravity.CENTER }
}
