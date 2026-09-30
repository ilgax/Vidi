package com.vidi.android.worker

import android.content.Context
import android.graphics.PixelFormat
import android.os.Handler
import android.os.Looper
import android.provider.Settings
import android.view.Gravity
import android.view.MotionEvent
import android.view.View
import android.view.WindowManager
import android.widget.ImageView
import android.widget.LinearLayout
import android.widget.TextView
import coil.ImageLoader
import coil.request.Disposable
import coil.request.ImageRequest
import com.vidi.android.R
import com.vidi.android.ui.theme.NativePalette
import com.vidi.android.data.local.StoredLockState

/** A single opaque, touch-consuming window; never an Activity or another service. */
internal class SecureLockOverlay(
    private val context: Context,
    private val accessibility: () -> VidiAccessibilityService?,
    private val changed: () -> Unit,
    private val artworkDown: () -> Unit = {},
    private val artworkTap: () -> Unit = {},
) {
    private val handler = Handler(Looper.getMainLooper())
    private var root: View? = null
    private var manager: WindowManager? = null
    private var owner: Context? = null
    private var kind = SecureLockSurface.NONE
    private var rendered: StoredLockState? = null
    private var imageRequest: Disposable? = null
    private val imageLoader by lazy { ImageLoader(context) }
    private var attachmentFailedFor: Context? = null

    fun active(): SecureLockSurface = if (root?.isAttachedToWindow == true) kind else SecureLockSurface.NONE

    fun attach(state: StoredLockState): SecureLockSurface {
        val service = accessibility()
        val preferred = preferredSecureLockSurface(service != null, Settings.canDrawOverlays(context))
        val desiredOwner = when (preferred) {
            SecureLockSurface.ACCESSIBILITY -> service
            SecureLockSurface.APPLICATION -> context
            else -> null
        }
        if (desiredOwner == null) { remove(); return SecureLockSurface.NONE }
        if ((owner === desiredOwner || (attachmentFailedFor === service && owner === context)) && root != null) {
            if (rendered != state) render(root as LinearLayout, state)
            return if (root!!.isAttachedToWindow) kind else SecureLockSurface.ATTACHING
        }
        // Android tears down the old service-owned window on disconnect. Remove
        // synchronously before replacement so two Secure Lock windows never coexist.
        remove()
        if (root != null) return active() // A failed removal must not create a second surface.
        if (add(desiredOwner, preferred, state)) {
            return if (root!!.isAttachedToWindow) kind else SecureLockSurface.ATTACHING
        }
        // A connected service whose token cannot attach is unavailable for this surface.
        if (service != null && Settings.canDrawOverlays(context) && add(context, SecureLockSurface.APPLICATION, state)) {
            return if (root!!.isAttachedToWindow) kind else SecureLockSurface.ATTACHING
        }
        return SecureLockSurface.NONE
    }

    fun capabilityChanged() { attachmentFailedFor = null }

    private fun add(windowContext: Context, surface: SecureLockSurface, state: StoredLockState): Boolean {
        val wm = windowContext.getSystemService(WindowManager::class.java)
        val view = LinearLayout(windowContext).apply {
            orientation = LinearLayout.VERTICAL
            gravity = Gravity.CENTER
            val pad = (28 * windowContext.resources.displayMetrics.density).toInt()
            setPadding(pad, pad, pad, pad)
            setBackgroundColor(NativePalette(windowContext).canvas)
            isClickable = true
            isFocusable = true
            setOnTouchListener { _, _ -> true }
        }
        val params = WindowManager.LayoutParams(
            WindowManager.LayoutParams.MATCH_PARENT, WindowManager.LayoutParams.MATCH_PARENT,
            if (surface == SecureLockSurface.ACCESSIBILITY) WindowManager.LayoutParams.TYPE_ACCESSIBILITY_OVERLAY
            else WindowManager.LayoutParams.TYPE_APPLICATION_OVERLAY,
            WindowManager.LayoutParams.FLAG_LAYOUT_IN_SCREEN or WindowManager.LayoutParams.FLAG_SECURE,
            PixelFormat.OPAQUE,
        ).apply { gravity = Gravity.TOP or Gravity.START; title = context.getString(R.string.device_locked_title) }
        view.addOnAttachStateChangeListener(object : View.OnAttachStateChangeListener {
            override fun onViewAttachedToWindow(v: View) { handler.post { if (root === v) changed() } }
            override fun onViewDetachedFromWindow(v: View) {
                handler.post {
                    if (root === v) { remove(); changed() }
                }
            }
        })
        root = view
        manager = wm
        owner = windowContext
        kind = surface
        render(view, state)
        return try {
            wm.addView(view, params)
            true
        } catch (_: RuntimeException) {
            attachmentFailedFor = windowContext
            remove()
            false
        }
    }

    private fun render(view: LinearLayout, state: StoredLockState) {
        imageRequest?.dispose()
        view.removeAllViews()
        rendered = state
        val image = ImageView(view.context).apply {
            setImageResource(R.drawable.focus_image)
            contentDescription = context.getString(R.string.content_desc_lock_image)
            adjustViewBounds = true
            scaleType = ImageView.ScaleType.FIT_CENTER
            isClickable = true
            setOnTouchListener { _, event ->
                if (event.actionMasked == MotionEvent.ACTION_DOWN) artworkDown()
                false
            }
            setOnClickListener { artworkTap() }
        }
        val size = (250 * context.resources.displayMetrics.density).toInt()
        view.addView(image, LinearLayout.LayoutParams(size, size))
        val palette = NativePalette(view.context)
        val density = view.context.resources.displayMetrics.density
        listOfNotNull(
            context.getString(R.string.focus_mode_active) to true,
            state.message?.takeIf { it.isNotBlank() }?.let { it to false },
            context.getString(R.string.locked_indefinitely) to false,
            context.getString(R.string.focus_instructions) to false,
        ).forEachIndexed { index, (text, title) ->
            view.addView(TextView(view.context).apply {
                this.text = text
                gravity = Gravity.CENTER
                if (title) {
                    textSize = 34f
                    typeface = palette.serif
                    setTextColor(palette.ink)
                } else {
                    textSize = 17f
                    setTextColor(if (index == 1 && !state.message.isNullOrBlank()) palette.ink else palette.muted)
                }
                setPadding(0, ((if (title) 28 else 12) * density).toInt(), 0, 0)
            })
        }
        // Image availability never gates attachment or enforcement.
        if (!state.imageUrl.isNullOrBlank()) {
            imageRequest = imageLoader.enqueue(ImageRequest.Builder(context).data(state.imageUrl)
                .placeholder(R.drawable.focus_image).error(R.drawable.focus_image).target(image).build())
        }
    }

    fun remove() {
        val old = root
        if (old != null) {
            try {
                manager?.removeViewImmediate(old)
            } catch (_: RuntimeException) {
                if (old.isAttachedToWindow) return
            }
        }
        root = null
        imageRequest?.dispose()
        imageRequest = null
        manager = null
        owner = null
        kind = SecureLockSurface.NONE
        rendered = null
    }
}
