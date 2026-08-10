package com.vidi.android.worker

import android.content.Context
import android.content.Intent
import android.graphics.Color
import android.graphics.PixelFormat
import android.provider.Settings
import android.view.Gravity
import android.view.KeyEvent
import android.view.View
import android.view.WindowManager
import android.widget.Button
import android.widget.LinearLayout
import android.widget.TextView
import com.vidi.android.R

internal class AppBlockOverlayController(
    private val context: Context,
) {
    private val windowManager = context.getSystemService(Context.WINDOW_SERVICE) as WindowManager
    private var root: View? = null
    private var shownPackage: String? = null
    private var shownReason: String? = null

    fun show(packageName: String, appLabel: String, reason: String) {
        if (!Settings.canDrawOverlays(context)) {
            hide()
            return
        }
        if (shownPackage == packageName && shownReason == reason && root != null) return
        hide()

        val content = LinearLayout(context).apply {
            orientation = LinearLayout.VERTICAL
            gravity = Gravity.CENTER
            setPadding(48, 48, 48, 48)
            setBackgroundColor(Color.rgb(18, 18, 18))
            isFocusableInTouchMode = true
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
            text = context.getString(R.string.app_block_message)
            setTextColor(Color.LTGRAY)
            textSize = 16f
            gravity = Gravity.CENTER
        }, centeredParams())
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
            WindowManager.LayoutParams.FLAG_LAYOUT_IN_SCREEN or
                WindowManager.LayoutParams.FLAG_LAYOUT_NO_LIMITS,
            PixelFormat.TRANSLUCENT,
        ).apply {
            gravity = Gravity.TOP or Gravity.START
            title = context.getString(R.string.app_block_title)
        }
        runCatching { windowManager.addView(content, params) }
            .onSuccess {
                root = content
                shownPackage = packageName
                shownReason = reason
                content.requestFocus()
            }
    }

    fun hide() {
        val current = root ?: return
        root = null
        shownPackage = null
        shownReason = null
        runCatching { windowManager.removeView(current) }
    }

    fun close() = hide()

    private fun centeredParams(): LinearLayout.LayoutParams = LinearLayout.LayoutParams(
        LinearLayout.LayoutParams.MATCH_PARENT,
        LinearLayout.LayoutParams.WRAP_CONTENT,
    ).apply { gravity = Gravity.CENTER }
}
