package com.vidi.android.worker

import android.content.Context
import android.content.res.ColorStateList
import android.graphics.Bitmap
import android.graphics.Color
import android.graphics.Matrix
import android.graphics.Rect
import android.graphics.Typeface
import android.graphics.drawable.GradientDrawable
import android.graphics.drawable.RippleDrawable
import android.view.Gravity
import android.view.View
import android.view.ViewGroup
import android.widget.ArrayAdapter
import android.widget.Button
import android.widget.FrameLayout
import android.widget.ImageView
import android.widget.LinearLayout
import android.widget.ScrollView
import android.widget.Spinner
import android.widget.TextView
import com.vidi.android.R

/** Lightweight native views: attaching the blocker never waits for artwork or animation. */
internal class AppBlockScreen(
    context: Context,
    appLabel: String,
    packageName: String,
    reasonMessage: String,
    availabilityMessage: String?,
) : ScrollView(context) {
    private val backgroundColor = Color.rgb(10, 14, 26)
    private val surfaceColor = Color.rgb(17, 24, 39)
    private val mutedColor = Color.rgb(174, 185, 204)
    private val accentColor = Color.rgb(59, 130, 246)
    val controls = LinearLayout(context).apply { orientation = LinearLayout.VERTICAL }
    val status = label("", 14f, mutedColor).apply {
        visibility = View.GONE
        accessibilityLiveRegion = View.ACCESSIBILITY_LIVE_REGION_POLITE
        setPadding(dp(16), dp(14), dp(16), dp(14))
        background = rounded(Color.rgb(24, 37, 57), 14)
    }
    val requestButton = action(R.string.access_request, primary = true)
    val homeButton = action(R.string.app_block_go_home, primary = false)
    private val photo = ImageView(context).apply {
        scaleType = ImageView.ScaleType.MATRIX
        importantForAccessibility = View.IMPORTANT_FOR_ACCESSIBILITY_NO
        addOnLayoutChangeListener { _, _, _, _, _, _, _, _, _ -> positionPhoto() }
    }
    private val hero = FrameLayout(context)

    init {
        isFillViewport = true
        isVerticalScrollBarEnabled = false
        setBackgroundColor(backgroundColor)
        isFocusableInTouchMode = true
        isClickable = true
        val page = LinearLayout(context).apply { orientation = LinearLayout.VERTICAL }
        hero.addView(photo, FrameLayout.LayoutParams(-1, -1))
        hero.addView(View(context).apply {
            background = GradientDrawable(GradientDrawable.Orientation.TOP_BOTTOM,
                intArrayOf(Color.TRANSPARENT, 0x330A0E1A, backgroundColor))
            importantForAccessibility = View.IMPORTANT_FOR_ACCESSIBILITY_NO
        }, FrameLayout.LayoutParams(-1, dp(88), Gravity.BOTTOM))
        page.addView(hero, LinearLayout.LayoutParams(-1, 0))
        val panel = FrameLayout(context).apply {
            background = rounded(surfaceColor, 28).apply {
                cornerRadii = floatArrayOf(dp(28).toFloat(), dp(28).toFloat(), dp(28).toFloat(), dp(28).toFloat(), 0f, 0f, 0f, 0f)
            }
        }
        controls.setPadding(dp(24), dp(28), dp(24), dp(24))
        controls.addView(label(context.getString(R.string.app_block_title), 30f, Color.WHITE, bold = true).apply {
            gravity = Gravity.CENTER
        }, row())
        val app = LinearLayout(context).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(dp(16), dp(14), dp(16), dp(14))
            background = rounded(Color.rgb(25, 35, 52), 16)
        }
        val displayName = appLabel.takeUnless { it.isBlank() || it == packageName }
            ?: context.getString(R.string.app_block_unknown_app)
        app.addView(label(displayName, 18f, Color.WHITE, bold = true).apply {
            gravity = Gravity.CENTER
        }, row())
        controls.addView(app, row(20))
        controls.addView(label(reasonMessage, 15f, mutedColor).apply {
            gravity = Gravity.CENTER
            setLineSpacing(dp(3).toFloat(), 1f)
        }, row(18))
        if (!availabilityMessage.isNullOrBlank()) {
            controls.addView(label(availabilityMessage, 14f, Color.rgb(147, 197, 253)), row(8))
        }
        controls.addView(status, row(18))
        controls.addView(requestButton, row(24))
        controls.addView(homeButton, row(10))
        panel.addView(controls, FrameLayout.LayoutParams(-1, -2, Gravity.TOP or Gravity.CENTER_HORIZONTAL))
        page.addView(panel, LinearLayout.LayoutParams(-1, -2).apply { topMargin = -dp(24); weight = 1f })
        addView(page, LayoutParams(-1, -2))
        setOnApplyWindowInsetsListener { _, insets ->
            val bars = insets.getInsets(android.view.WindowInsets.Type.systemBars() or android.view.WindowInsets.Type.displayCutout())
            setPadding(bars.left, 0, bars.right, bars.bottom)
            insets
        }
    }

    override fun onSizeChanged(w: Int, h: Int, oldw: Int, oldh: Int) {
        super.onSizeChanged(w, h, oldw, oldh)
        // The visible photo is 44% of the viewport even after the panel's 24dp overlap.
        hero.layoutParams = (hero.layoutParams as LinearLayout.LayoutParams).apply { height = (h * 0.44f).toInt() + dp(24) }
        controls.layoutParams = (controls.layoutParams as FrameLayout.LayoutParams).apply {
            width = minOf(w, dp(600))
        }
    }

    fun setPhoto(bitmap: Bitmap) {
        photo.setImageBitmap(bitmap)
        positionPhoto()
    }

    private fun positionPhoto() {
        val image = photo.drawable ?: return
        if (photo.width == 0 || photo.height == 0) return
        val scale = maxOf(photo.width.toFloat() / image.intrinsicWidth, photo.height.toFloat() / image.intrinsicHeight)
        photo.imageMatrix = Matrix().apply {
            setScale(scale, scale)
            // Keep the face and sign in view on portrait screens, cropping mostly the legs.
            postTranslate((photo.width - image.intrinsicWidth * scale) / 2f,
                (photo.height - image.intrinsicHeight * scale) * 0.15f)
        }
    }

    fun reveal(view: View) {
        post {
            val bounds = Rect(0, 0, view.width, view.height)
            offsetDescendantRectToMyCoords(view, bounds)
            smoothScrollTo(0, (bounds.top - dp(24)).coerceAtLeast(0))
        }
    }

    fun showStatus(message: String) {
        status.text = message
        status.visibility = View.VISIBLE
    }

    fun action(textRes: Int, primary: Boolean): Button = Button(context).apply {
        text = context.getString(textRes)
        isAllCaps = false
        textSize = 16f
        typeface = Typeface.create("sans-serif-medium", Typeface.NORMAL)
        setTextColor(Color.WHITE)
        minHeight = dp(54)
        minimumHeight = dp(54)
        setPadding(dp(16), dp(12), dp(16), dp(12))
        background = RippleDrawable(ColorStateList.valueOf(0x33FFFFFF),
            rounded(if (primary) accentColor else Color.rgb(25, 35, 52), 16), null)
        stateListAnimator = null
    }

    fun fieldLabel(textRes: Int) = label(context.getString(textRes), 13f, mutedColor, bold = true)

    fun choice(arrayRes: Int, labelRes: Int): Spinner = Spinner(context).apply {
        adapter = object : ArrayAdapter<String>(context, android.R.layout.simple_spinner_dropdown_item,
            context.resources.getStringArray(arrayRes)) {
            override fun getView(position: Int, convertView: View?, parent: ViewGroup): View =
                style(super.getView(position, convertView, parent))
            override fun getDropDownView(position: Int, convertView: View?, parent: ViewGroup): View =
                style(super.getDropDownView(position, convertView, parent))
            private fun style(view: View) = (view as TextView).apply {
                setTextColor(Color.WHITE)
                setBackgroundColor(Color.rgb(25, 35, 52))
                setPadding(dp(16), dp(16), dp(16), dp(16))
                textSize = 16f
                minHeight = dp(54)
            }
        }
        contentDescription = context.getString(labelRes)
        background = rounded(Color.rgb(25, 35, 52), 12)
        clipToOutline = true
        minimumHeight = dp(54)
    }

    fun row(top: Int = 0) = LinearLayout.LayoutParams(-1, -2).apply { topMargin = dp(top) }
    fun dp(value: Int): Int = (value * resources.displayMetrics.density + 0.5f).toInt()
    private fun rounded(color: Int, radius: Int) = GradientDrawable().apply {
        setColor(color)
        cornerRadius = dp(radius).toFloat()
    }
    private fun label(value: String, size: Float, color: Int, bold: Boolean = false) = TextView(context).apply {
        text = value
        textSize = size
        setTextColor(color)
        if (bold) typeface = Typeface.create("sans-serif-medium", Typeface.NORMAL)
    }
}
