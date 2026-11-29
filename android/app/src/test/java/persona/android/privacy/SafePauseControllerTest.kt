package persona.android.privacy

import android.app.NotificationManager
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
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config
import persona.android.capsule.CapsuleKeeper
import persona.android.capsule.CapsuleKeeperService
import persona.platform.phonetools.control.PrivacySafePauseStore

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [34])
class SafePauseControllerTest {
    private lateinit var context: Context
    private var controller: SafePauseControllerImpl? = null

    @Before
    fun setUp() {
        context = ApplicationProvider.getApplicationContext()
        PrivacySafePauseStore.resetForTest(context)
        CapsuleKeeper.setInstanceForTest(null)
    }

    @After
    fun tearDown() {
        controller?.disposeForTest()
        controller = null
        CapsuleKeeper.setInstanceForTest(null)
        PrivacySafePauseStore.resetForTest(context)
    }

    @Test
    fun pauseDisablesBothServicesHidesOverlaysRefreshesTileAndPersistsState() {
        var phoneControlDisabled = 0
        var capsuleKeeperDisabled = 0
        var capsuleHidden = 0
        var taskOverlayHidden = 0
        var reminderCleared = 0
        var tileRefreshes = 0
        var phoneEnabled = true
        var keeperEnabled = true

        val sut = SafePauseControllerImpl(
            context = context,
            disablePhoneControl = {
                phoneControlDisabled += 1
                phoneEnabled = false
                true
            },
            disableCapsuleKeeper = {
                capsuleKeeperDisabled += 1
                keeperEnabled = false
                true
            },
            hideCapsule = { capsuleHidden += 1 },
            hideTaskOverlay = { taskOverlayHidden += 1 },
            clearKeeperReminder = { reminderCleared += 1 },
            refreshTile = { tileRefreshes += 1 },
            openAccessibilitySettings = {},
            checkPhoneControlEnabled = { phoneEnabled },
            checkCapsuleKeeperEnabled = { keeperEnabled },
            clock = { 9_000_000L },
        )
        controller = sut

        assertTrue(sut.status.value.anyAccessibilityEnabled)
        assertFalse(sut.status.value.paused)

        val after = sut.pause()
        assertTrue(after.paused)
        assertEquals(9_000_000L, after.pausedAtMillis)
        assertFalse(after.anyAccessibilityEnabled)
        assertTrue(PrivacySafePauseStore.isPaused(context))
        assertEquals(1, phoneControlDisabled)
        assertEquals(1, capsuleKeeperDisabled)
        assertEquals(1, capsuleHidden)
        assertEquals(1, taskOverlayHidden)
        assertEquals(1, reminderCleared)
        assertTrue(tileRefreshes >= 1)
    }

    @Test
    fun capsuleKeeperSuppressesRestoreAndRecoverWhilePaused() {
        // Mark keeper as previously wanted by the user.
        context.getSharedPreferences("capsule-keeper", Context.MODE_PRIVATE)
            .edit().putBoolean("wanted", true).apply()
        Settings.Secure.putString(
            context.contentResolver,
            Settings.Secure.ENABLED_ACCESSIBILITY_SERVICES,
            "",
        )

        PrivacySafePauseStore.setPaused(context, paused = true, nowMillis = 42L)

        // restore() must strictly short-circuit without touching Settings.Secure.
        assertFalse(CapsuleKeeper.restore(context))
        assertEquals(
            "",
            Settings.Secure.getString(
                context.contentResolver,
                Settings.Secure.ENABLED_ACCESSIBILITY_SERVICES,
            ).orEmpty(),
        )

        // recover() must strictly no-op and must not post any reminder notification.
        CapsuleKeeper.recover(context)
        val nm = context.getSystemService(NotificationManager::class.java)
        assertEquals(0, shadowOf(nm).size())
    }

    @Test
    fun capsuleKeeperRequestDisableSelfHandlesNullAndLiveInstance() {
        assertFalse(CapsuleKeeper.requestDisableSelf())

        var disabled = false
        val keeper = CapsuleKeeperService()
        val previous = CapsuleKeeper.disableSelfInvoker
        try {
            CapsuleKeeper.disableSelfInvoker = { target ->
                assertEquals(keeper, target)
                disabled = true
            }
            CapsuleKeeper.setInstanceForTest(keeper)
            assertTrue(CapsuleKeeper.requestDisableSelf())
            assertTrue(disabled)
        } finally {
            CapsuleKeeper.disableSelfInvoker = previous
        }
    }

    @Test
    fun resumeAndOpenAccessibilitySettingsClearsPauseAndLaunchesStandardIntent() {
        var openedIntent: Intent? = null
        var tileRefreshes = 0

        val sut = SafePauseControllerImpl(
            context = context,
            disablePhoneControl = { true },
            disableCapsuleKeeper = { true },
            hideCapsule = {},
            hideTaskOverlay = {},
            clearKeeperReminder = {},
            refreshTile = { tileRefreshes += 1 },
            openAccessibilitySettings = { openedIntent = PrivacySafePauseStore.accessibilitySettingsIntent() },
            checkPhoneControlEnabled = { false },
            checkCapsuleKeeperEnabled = { false },
            clock = { 100L },
        )
        controller = sut

        sut.pause()
        assertTrue(sut.status.value.paused)

        val beforeResumeRefreshes = tileRefreshes
        val resumed = sut.resumeAndOpenAccessibilitySettings()
        assertFalse(resumed.paused)
        assertFalse(PrivacySafePauseStore.isPaused(context))
        assertEquals(Settings.ACTION_ACCESSIBILITY_SETTINGS, openedIntent?.action)
        assertTrue((openedIntent!!.flags and Intent.FLAG_ACTIVITY_NEW_TASK) != 0)
        assertTrue(tileRefreshes > beforeResumeRefreshes)
    }

    @Test
    fun manualAccessibilityReconnectAutomaticallyClearsPausedStateAndRefreshesTile() {
        var phoneEnabled = false
        var tileRefreshes = 0

        val sut = SafePauseControllerImpl(
            context = context,
            disablePhoneControl = { true },
            disableCapsuleKeeper = { true },
            hideCapsule = {},
            hideTaskOverlay = {},
            clearKeeperReminder = {},
            refreshTile = { tileRefreshes += 1 },
            openAccessibilitySettings = {},
            checkPhoneControlEnabled = { phoneEnabled },
            checkCapsuleKeeperEnabled = { false },
            clock = { 200L },
        )
        controller = sut

        sut.pause()
        assertTrue(sut.status.value.paused)

        val refreshesBefore = tileRefreshes
        phoneEnabled = true
        PrivacySafePauseStore.onAccessibilityServiceConnected(context)

        assertFalse(PrivacySafePauseStore.isPaused(context))
        assertFalse(sut.status.value.paused)
        assertTrue(sut.status.value.phoneControlAccessibilityEnabled)
        assertTrue(tileRefreshes > refreshesBefore)
    }
}
