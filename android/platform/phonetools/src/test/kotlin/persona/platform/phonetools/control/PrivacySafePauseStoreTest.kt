package persona.platform.phonetools.control

import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.provider.Settings
import androidx.test.core.app.ApplicationProvider
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [34])
class PrivacySafePauseStoreTest {
    private lateinit var context: Context

    @Before
    fun setUp() {
        context = ApplicationProvider.getApplicationContext()
        PrivacySafePauseStore.resetForTest(context)
        PhoneControlAccessibilityService.setInstanceForTest(null)
    }

    @After
    fun tearDown() {
        PhoneControlAccessibilityService.setInstanceForTest(null)
        PrivacySafePauseStore.resetForTest(context)
    }

    @Test
    fun persistsPausedStateAcrossColdStartInitialize() {
        PrivacySafePauseStore.setPaused(context, paused = true, nowMillis = 1_732_850_000_000L)
        assertTrue(PrivacySafePauseStore.paused.value)
        assertEquals(1_732_850_000_000L, PrivacySafePauseStore.pausedAtMillis.value)

        // Simulate cold-start re-initialization reading back from SharedPreferences.
        PrivacySafePauseStore.initialize(context)
        assertTrue(PrivacySafePauseStore.isPaused(context))
        assertTrue(PrivacySafePauseStore.paused.value)
        assertEquals(1_732_850_000_000L, PrivacySafePauseStore.pausedAtMillis(context))
    }

    @Test
    fun onAccessibilityServiceConnectedClearsPausedAndNotifiesListeners() {
        var notifications = 0
        val listener = { notifications += 1 }
        PrivacySafePauseStore.registerListener(listener)

        PrivacySafePauseStore.setPaused(context, paused = true, nowMillis = 12345L)
        assertEquals(1, notifications)
        assertTrue(PrivacySafePauseStore.isPaused(context))

        PrivacySafePauseStore.onAccessibilityServiceConnected(context)
        assertFalse(PrivacySafePauseStore.isPaused(context))
        assertFalse(PrivacySafePauseStore.paused.value)
        assertEquals(0L, PrivacySafePauseStore.pausedAtMillis(context))
        assertEquals(2, notifications)
    }

    @Test
    fun phoneControlAccessibilityDisableSelfHandlesNullAndLiveInstance() {
        assertFalse(PhoneControlAccessibilityService.requestDisableSelf())

        var disabled = false
        val service = PhoneControlAccessibilityService()
        val previous = PhoneControlAccessibilityService.disableSelfInvoker
        try {
            PhoneControlAccessibilityService.disableSelfInvoker = { target ->
                assertEquals(service, target)
                disabled = true
            }
            PhoneControlAccessibilityService.setInstanceForTest(service)
            assertTrue(PhoneControlAccessibilityService.requestDisableSelf())
            assertTrue(disabled)
        } finally {
            PhoneControlAccessibilityService.disableSelfInvoker = previous
        }
    }

    @Test
    fun isAccessibilityServiceEnabledDetectsSecureSettingsAndIntentMatchesStandardAction() {
        val component = ComponentName(context, PhoneControlAccessibilityService::class.java)
        assertFalse(PrivacySafePauseStore.isAccessibilityServiceEnabled(context, component, liveBound = false))

        Settings.Secure.putString(
            context.contentResolver,
            Settings.Secure.ENABLED_ACCESSIBILITY_SERVICES,
            component.flattenToString(),
        )
        assertTrue(PrivacySafePauseStore.isAccessibilityServiceEnabled(context, component, liveBound = false))

        val intent = PrivacySafePauseStore.accessibilitySettingsIntent()
        assertEquals(Settings.ACTION_ACCESSIBILITY_SETTINGS, intent.action)
        assertTrue((intent.flags and Intent.FLAG_ACTIVITY_NEW_TASK) != 0)
    }
}
