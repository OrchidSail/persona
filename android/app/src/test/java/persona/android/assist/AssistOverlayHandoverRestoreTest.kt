package persona.android.assist

import android.app.Activity
import android.app.Application
import android.content.Intent
import android.os.Looper
import android.service.voice.VoiceInteractionSession
import android.view.View
import android.view.WindowManager
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Robolectric
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config
import persona.feature.chat.AssistDraftBus
import persona.platform.phonetools.control.AssistOverlayHandoverBus

/**
 * The assistant overlay during a fullscreen phone control handover (A9): it hides in place and lets every touch through
 * while the bus is suspended, keeps its draft, ignores Back and system-dialog closes meanwhile, and comes back when the
 * last hold is released. Both entry points: the voice interaction session and the ACTION_ASSIST activity.
 */
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35])
class AssistOverlayHandoverRestoreTest {
    private val notTouchable = WindowManager.LayoutParams.FLAG_NOT_TOUCHABLE
    private val notFocusable = WindowManager.LayoutParams.FLAG_NOT_FOCUSABLE

    @Before fun clean() {
        AssistOverlayHandoverBus.clearAll()
        AssistDraftBus.clear()
    }

    @After fun tearDown() {
        AssistOverlayHandoverBus.clearAll()
        AssistDraftBus.clear()
    }

    private fun idle() = shadowOf(Looper.getMainLooper()).idle()

    @Test
    fun theSessionHidesInPlaceKeepsItsDraftAndComesBack() {
        val host = Robolectric.buildActivity(Activity::class.java).create().get()
        val session = PersonaVoiceInteractionSession(ApplicationProvider.getApplicationContext<Application>())
        session.windowOverrideForTest = host.window
        session.onCreate()
        val root = session.onCreateContentView()
        session.onShow(null, 0)
        idle()
        val controller = session.overlayControllerOrNull()!!
        controller.updateDraftText("Draft about tomorrow's plans")

        val before = VoiceInteractionSession.Insets()
        session.onComputeInsets(before)
        assertEquals(VoiceInteractionSession.Insets.TOUCHABLE_INSETS_FRAME, before.touchableInsets)

        AssistOverlayHandoverBus.suspendForFullscreen("task-a")
        idle()
        assertTrue(session.isSuspendedForHandover)
        assertEquals(View.GONE, root.visibility)
        assertTrue(host.window.attributes.flags and notTouchable != 0)
        assertTrue(host.window.attributes.flags and notFocusable != 0)
        val during = VoiceInteractionSession.Insets()
        session.onComputeInsets(during)
        assertEquals(VoiceInteractionSession.Insets.TOUCHABLE_INSETS_REGION, during.touchableInsets)
        assertTrue(during.touchableRegion.isEmpty)

        // Back and system-dialog closes belong to the app being handled; the session stays.
        session.onBackPressed()
        session.onCloseSystemDialogs()
        idle()
        assertTrue(session.isSuspendedForHandover)

        // A second hold keeps it suspended until both are released.
        AssistOverlayHandoverBus.suspendForFullscreen("task-b")
        AssistOverlayHandoverBus.releaseFullscreen("task-a")
        idle()
        assertTrue(session.isSuspendedForHandover)
        AssistOverlayHandoverBus.releaseFullscreen("task-b")
        idle()
        assertFalse(session.isSuspendedForHandover)
        assertEquals(View.VISIBLE, root.visibility)
        assertEquals(0, host.window.attributes.flags and (notTouchable or notFocusable))
        assertEquals("Draft about tomorrow's plans", controller.state.value.draftText)
        val after = VoiceInteractionSession.Insets()
        session.onComputeInsets(after)
        assertEquals(VoiceInteractionSession.Insets.TOUCHABLE_INSETS_FRAME, after.touchableInsets)

        session.onHide()
        session.onDestroy()
    }

    @Test
    fun aSessionShownDuringAHandoverStartsHiddenAndHidingItRestoresTheWindow() {
        AssistOverlayHandoverBus.suspendForFullscreen("task-a")
        val host = Robolectric.buildActivity(Activity::class.java).create().get()
        val session = PersonaVoiceInteractionSession(ApplicationProvider.getApplicationContext<Application>())
        session.windowOverrideForTest = host.window
        session.onCreate()
        val root = session.onCreateContentView()
        idle()
        assertFalse("not on screen yet", session.isSuspendedForHandover)

        session.onShow(null, 0)
        idle()
        assertTrue(session.isSuspendedForHandover)
        assertEquals(View.GONE, root.visibility)

        session.onHide()
        assertFalse(session.isSuspendedForHandover)
        assertEquals(0, host.window.attributes.flags and notTouchable)
        session.onDestroy()
    }

    @Test
    fun theAssistActivityStepsAsideAndComesBack() {
        val controller = Robolectric.buildActivity(AssistActivity::class.java, Intent(Intent.ACTION_ASSIST)).setup()
        val activity = controller.get()
        val content = activity.findViewById<View>(android.R.id.content)

        AssistOverlayHandoverBus.suspendForFullscreen("task-a")
        idle()
        assertEquals(View.GONE, content.visibility)
        assertTrue(activity.window.attributes.flags and notTouchable != 0)
        assertFalse(activity.isFinishing)

        AssistOverlayHandoverBus.releaseFullscreen("task-a")
        idle()
        assertEquals(View.VISIBLE, content.visibility)
        assertEquals(0, activity.window.attributes.flags and (notTouchable or notFocusable))
        val adjust = activity.window.attributes.softInputMode and WindowManager.LayoutParams.SOFT_INPUT_MASK_ADJUST
        assertEquals(WindowManager.LayoutParams.SOFT_INPUT_ADJUST_NOTHING, adjust)
        controller.destroy()
    }
}
