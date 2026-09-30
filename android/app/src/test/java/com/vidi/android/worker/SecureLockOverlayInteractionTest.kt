package com.vidi.android.worker

import android.app.Application
import android.content.Context
import android.view.MotionEvent
import android.view.View
import android.view.ViewGroup
import android.view.WindowManager
import android.widget.Button
import android.widget.ImageView
import android.widget.TextView
import com.vidi.android.data.local.StoredLockState
import com.vidi.android.ui.SecurityKeyOverrideActivity
import org.junit.Assert.*
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Robolectric
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.annotation.Config
import org.robolectric.shadow.api.Shadow
import org.robolectric.shadows.ShadowSettings
import org.robolectric.shadows.ShadowWindowManagerImpl

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [33], application = Application::class)
class SecureLockOverlayInteractionTest {
    @Test fun normalRenderedBlockerHasOnlyHiddenArtworkInteractionAndConsumesOtherTouches() {
        val context = RuntimeEnvironment.getApplication()
        ShadowSettings.setCanDrawOverlays(true)
        var downs = 0; var taps = 0
        val overlay = SecureLockOverlay(context, { null }, {}, { downs++ }, { taps++ })
        overlay.attach(StoredLockState(84, "indefinite", "Teacher message"))
        val wm = context.getSystemService(Context.WINDOW_SERVICE) as WindowManager
        val views = Shadow.extract<ShadowWindowManagerImpl>(wm).views
        val root = views.single()
        root.measure(View.MeasureSpec.makeMeasureSpec(1080, View.MeasureSpec.EXACTLY),
            View.MeasureSpec.makeMeasureSpec(1920, View.MeasureSpec.EXACTLY))
        root.layout(0, 0, 1080, 1920)
        val children = descendants(root)
        assertTrue(children.none { it is Button })
        for (forbidden in listOf("Admin access", "Unlock", "Security key", "Developer access", "recovery", "taps remaining")) {
            assertTrue(children.filterIsInstance<TextView>().none { it.text.toString().equals(forbidden, ignoreCase = true) })
        }
        val image = children.filterIsInstance<ImageView>().single()
        image.dispatchTouchEvent(MotionEvent.obtain(0, 0, MotionEvent.ACTION_DOWN, 20f, 20f, 0))
        assertEquals(1, downs)
        image.dispatchTouchEvent(MotionEvent.obtain(0, 20, MotionEvent.ACTION_UP, 20f, 20f, 0))
        org.robolectric.Shadows.shadowOf(android.os.Looper.getMainLooper()).idle()
        assertEquals(1, taps)
        assertTrue(root.dispatchTouchEvent(MotionEvent.obtain(30, 30, MotionEvent.ACTION_DOWN, 1f, 1f, 0)))
        overlay.remove()
    }

    @Test fun directActivityLaunchWithoutInMemoryGestureCapabilityFailsClosed() {
        val controller = Robolectric.buildActivity(SecurityKeyOverrideActivity::class.java).create()
        assertTrue(controller.get().isFinishing)
        controller.destroy()
    }

    private fun descendants(view: View): List<View> = listOf(view) +
        if (view is ViewGroup) (0 until view.childCount).flatMap { descendants(view.getChildAt(it)) } else emptyList()
}
