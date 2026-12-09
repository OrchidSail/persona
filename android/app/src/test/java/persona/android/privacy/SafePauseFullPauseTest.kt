package persona.android.privacy

import android.content.Context
import androidx.test.core.app.ApplicationProvider
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.test.UnconfinedTestDispatcher
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import persona.android.capsule.CapsuleKeeper
import persona.core.contracts.api.SafePauseGrantState
import persona.core.contracts.api.SafePauseSwitch
import persona.core.contracts.api.SafePauseTapAction
import persona.core.contracts.api.TcpAdbRestoreOutcome
import persona.core.contracts.api.WirelessAdbPauseOutcome
import persona.platform.phonetools.control.PrivacySafePauseStore
import persona.platform.phonetools.control.SafePauseSwitches
import persona.platform.phonetools.control.SafePauseSwitches.Companion.ACCESSIBILITY_ENABLED
import persona.platform.phonetools.control.SafePauseSwitches.Companion.ADB_ENABLED
import persona.platform.phonetools.control.SafePauseSwitches.Companion.ADB_WIFI_ENABLED
import persona.platform.phonetools.control.SafePauseSwitches.Companion.DEVELOPMENT_SETTINGS_ENABLED
import persona.platform.phonetools.control.SafePauseSwitches.Companion.ENABLED_ACCESSIBILITY_SERVICES

/** Pause and restore with WRITE_SECURE_SETTINGS: every switch off, then exactly the ones that were on back on. */
@OptIn(ExperimentalCoroutinesApi::class)
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [34])
class SafePauseFullPauseTest {
    private lateinit var context: Context
    private var controller: SafePauseControllerImpl? = null
    private val own = "com.example.persona/persona.platform.phonetools.control.PhoneControlAccessibilityService"
    private val reader = "com.example.reader/.ReaderService"

    private var disableSelfCalls = 0
    private var openedSettings = 0
    private var tcpListening = 5555
    private var tcpOutcome = TcpAdbRestoreOutcome.Restored
    private val tcpRestores = mutableListOf<Int>()
    private val notices = mutableListOf<TcpAdbRestoreOutcome>()
    private var grantResult: (InMemoryPhone) -> SafePauseGrantState = { SafePauseGrantState.FailedNoLocalAdb }
    private var silentGrantPossible = false
    private val grantTimeouts = mutableListOf<Int>()
    private val reports = mutableListOf<SafePauseReport?>()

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
        PrivacySafePauseStore.resetForTest(context)
    }

    private fun phone(services: String = "$own:$reader", a11y: Int = 1, wifi: Int = 1, adb: Int = 1, dev: Int = 1, writable: Boolean = true) =
        InMemoryPhone(
            writable = writable,
            secure = mutableMapOf(ENABLED_ACCESSIBILITY_SERVICES to services, ACCESSIBILITY_ENABLED to a11y.toString()),
            global = mutableMapOf(ADB_WIFI_ENABLED to wifi, ADB_ENABLED to adb, DEVELOPMENT_SETTINGS_ENABLED to dev),
        )

    private fun controller(phone: InMemoryPhone) = SafePauseControllerImpl(
        context = context,
        disablePhoneControl = { disableSelfCalls += 1; true },
        disableCapsuleKeeper = { disableSelfCalls += 1; true },
        hideCapsule = {},
        hideTaskOverlay = {},
        clearKeeperReminder = {},
        refreshTile = {},
        refreshWidget = {},
        openAccessibilitySettings = { openedSettings += 1 },
        checkPhoneControlEnabled = { own in phone.secure[ENABLED_ACCESSIBILITY_SERVICES].orEmpty() },
        checkCapsuleKeeperEnabled = { false },
        disableWirelessAdb = { error("the fallback path must not run with the permission") },
        switches = SafePauseSwitches(phone) { setOf(own) },
        grantPermission = { timeout, onAwaiting ->
            grantTimeouts += timeout
            onAwaiting()
            grantResult(phone)
        },
        grantSilentlyPossible = { silentGrantPossible },
        listeningTcpPort = { tcpListening },
        restoreTcpAdb = { port -> tcpRestores += port; tcpOutcome },
        notifyTcpAdb = { _, outcome, _ -> notices += outcome },
        notifyPause = { _, report -> reports += report },
        ioDispatcher = UnconfinedTestDispatcher(),
        clock = { 1_000L },
    ).also { controller = it }

    @Test
    fun oneTapTurnsEverythingOffAndAnotherPutsBackExactlyWhatWasOnWithoutOpeningSettings() {
        val phone = phone()
        val sut = controller(phone)
        assertTrue(sut.status.value.canWriteSecureSettings)
        assertEquals(SafePauseTapAction.Pause, sut.status.value.tapAction)

        val paused = sut.tap()
        assertTrue(paused.paused)
        assertEquals("", phone.secure[ENABLED_ACCESSIBILITY_SERVICES])
        assertEquals("0", phone.secure[ACCESSIBILITY_ENABLED])
        assertEquals(0, phone.global[ADB_WIFI_ENABLED])
        assertEquals(0, phone.global[ADB_ENABLED])
        assertEquals(0, phone.global[DEVELOPMENT_SETTINGS_ENABLED])
        assertEquals(SafePauseSwitch.entries.toSet(), sut.status.value.switchesPaused)
        assertEquals(emptySet<SafePauseSwitch>(), sut.status.value.switchesOn)
        assertEquals(WirelessAdbPauseOutcome.DisabledViaSecureSettings, sut.status.value.wirelessAdbOutcome)
        assertEquals(SafePauseTapAction.Restore, sut.status.value.tapAction)
        assertEquals(0, disableSelfCalls)
        assertEquals(5555, PrivacySafePauseStore.snapshot(context)?.tcpAdbPort)

        sut.tap()
        assertFalse(sut.status.value.paused)
        assertEquals("$own:$reader", phone.secure[ENABLED_ACCESSIBILITY_SERVICES])
        assertEquals("1", phone.secure[ACCESSIBILITY_ENABLED])
        assertEquals(1, phone.global[ADB_WIFI_ENABLED])
        assertEquals(1, phone.global[ADB_ENABLED])
        assertEquals(1, phone.global[DEVELOPMENT_SETTINGS_ENABLED])
        assertEquals(0, openedSettings)
        assertEquals(null, PrivacySafePauseStore.snapshot(context))
        assertEquals(listOf(5555), tcpRestores)
        assertEquals(TcpAdbRestoreOutcome.Restored, sut.status.value.tcpAdbRestore)
        assertEquals(listOf(TcpAdbRestoreOutcome.Restored), notices)
        // The pause reported everything it turned off; the restore took the report away.
        assertEquals(listOf(SafePauseReport(SafePauseSwitch.entries.toSet(), emptySet(), true), null), reports)
    }

    @Test
    fun aSwitchTheSystemRefusesIsReportedAsStillOnNeverSilently() {
        val phone = phone().apply { locked += ADB_ENABLED }
        val sut = controller(phone)
        sut.pause()
        assertEquals(setOf(SafePauseSwitch.UsbDebugging), sut.status.value.switchesLeftOn)
        assertEquals(
            SafePauseReport(SafePauseSwitch.entries.toSet() - SafePauseSwitch.UsbDebugging, setOf(SafePauseSwitch.UsbDebugging), true),
            reports.single(),
        )
        sut.restore()
        assertEquals(emptySet<SafePauseSwitch>(), sut.status.value.switchesLeftOn)
    }

    @Test
    fun aPauseFromAnOlderVersionRestoresWirelessDebuggingAndOpensTheSettingsForAccessibility() {
        // An older version paused without recording anything and turned wireless debugging off; then the permission came.
        val phone = phone(services = "", a11y = 0, wifi = 0)
        PrivacySafePauseStore.setPaused(context, paused = true, nowMillis = 500L)
        PrivacySafePauseStore.setWirelessAdbOutcome(context, WirelessAdbPauseOutcome.DisabledViaLoopbackAdb)
        val sut = controller(phone)
        val status = sut.refresh()
        assertFalse(status.pauseRecorded)
        assertTrue(status.restoreOpensSettings)
        sut.tap()
        assertEquals(1, phone.global[ADB_WIFI_ENABLED])
        assertEquals(1, openedSettings)
        assertFalse(sut.status.value.paused)
    }

    @Test
    fun aTapPausesEvenWhenPersonasAccessibilityIsAlreadyOff() {
        val phone = phone(services = reader, wifi = 0)
        val sut = controller(phone)
        assertFalse(sut.status.value.anyAccessibilityEnabled)
        assertEquals(SafePauseTapAction.Pause, sut.status.value.tapAction)

        sut.tap()
        assertTrue(sut.status.value.paused)
        assertEquals("", phone.secure[ENABLED_ACCESSIBILITY_SERVICES])
        assertEquals(0, phone.global[ADB_ENABLED])
        assertEquals(0, openedSettings)

        sut.tap()
        // Wireless debugging was off before the pause, so it stays off.
        assertEquals(0, phone.global[ADB_WIFI_ENABLED])
        assertEquals(reader, phone.secure[ENABLED_ACCESSIBILITY_SERVICES])
        assertEquals(1, phone.global[ADB_ENABLED])
    }

    @Test
    fun onlyTheSelectedSwitchesGoOff() {
        val phone = phone()
        val sut = controller(phone)
        sut.setPauseSwitch(SafePauseSwitch.UsbDebugging, false)
        sut.setPauseSwitch(SafePauseSwitch.DeveloperOptions, false)

        sut.pause()
        assertEquals(setOf(SafePauseSwitch.Accessibility, SafePauseSwitch.WirelessDebugging), sut.status.value.switchesPaused)
        assertEquals(1, phone.global[ADB_ENABLED])
        assertEquals(1, phone.global[DEVELOPMENT_SETTINGS_ENABLED])

        // USB debugging stayed on, so the computer's connection never went away: nothing to bring back or announce.
        sut.restore()
        assertEquals(emptyList<Int>(), tcpRestores)
        assertEquals(TcpAdbRestoreOutcome.NotNeeded, sut.status.value.tcpAdbRestore)
    }

    @Test
    fun pausingAgainWhilePausedKeepsTheFirstSnapshot() {
        val phone = phone()
        val sut = controller(phone)
        sut.pause()
        sut.pause()
        sut.restore()
        assertEquals(1, phone.global[ADB_ENABLED])
        assertEquals("$own:$reader", phone.secure[ENABLED_ACCESSIBILITY_SERVICES])
    }

    @Test
    fun aComputerConnectionThatCannotComeBackIsToldInANotificationAndOnThePage() {
        tcpOutcome = TcpAdbRestoreOutcome.ManualRequired
        val sut = controller(phone())
        sut.pause()
        sut.restore()
        assertEquals(TcpAdbRestoreOutcome.ManualRequired, sut.status.value.tcpAdbRestore)
        assertEquals(5555, sut.status.value.tcpAdbPort)
        assertEquals(listOf(TcpAdbRestoreOutcome.ManualRequired), notices)
    }

    @Test
    fun noComputerConnectionBeforeMeansNothingToBringBack() {
        tcpListening = 0
        val sut = controller(phone())
        sut.pause()
        sut.restore()
        assertEquals(emptyList<Int>(), tcpRestores)
        assertEquals(TcpAdbRestoreOutcome.NotNeeded, sut.status.value.tcpAdbRestore)
    }

    @Test
    fun aPauseGrantsThePermissionSilentlyWhenPersonasKeyIsAlreadyApproved() {
        val phone = phone(writable = false)
        silentGrantPossible = true
        grantResult = { it.writable = true; SafePauseGrantState.Idle }
        val sut = controller(phone)
        assertFalse(sut.status.value.canWriteSecureSettings)

        sut.pause()
        assertEquals(listOf(2_000), grantTimeouts)
        assertEquals(0, phone.global[ADB_ENABLED])
        assertEquals(0, phone.global[DEVELOPMENT_SETTINGS_ENABLED])
        assertTrue(sut.status.value.canWriteSecureSettings)
    }

    @Test
    fun withoutPermissionOrApprovedKeyThePauseFallsBackAndNeverPromptsSilently() {
        val phone = phone(writable = false)
        val sut = controller(phone)
        var fallbackWireless = 0
        // The fallback for wireless debugging is the older path; here it only counts.
        val fallback = SafePauseControllerImpl(
            context = context,
            disablePhoneControl = { disableSelfCalls += 1; true },
            disableCapsuleKeeper = { disableSelfCalls += 1; true },
            hideCapsule = {}, hideTaskOverlay = {}, clearKeeperReminder = {}, refreshTile = {}, refreshWidget = {},
            openAccessibilitySettings = { openedSettings += 1 },
            checkPhoneControlEnabled = { true }, checkCapsuleKeeperEnabled = { false },
            disableWirelessAdb = { fallbackWireless += 1; WirelessAdbPauseOutcome.ManualRequired },
            switches = SafePauseSwitches(phone) { setOf(own) },
            grantPermission = { _, _ -> error("must not prompt from a pause") },
            grantSilentlyPossible = { false },
            notifyPause = { _, report -> reports += report },
            ioDispatcher = UnconfinedTestDispatcher(),
            clock = { 1L },
        )
        try {
            fallback.pause()
            assertEquals(2, disableSelfCalls)
            assertEquals(1, fallbackWireless)
            assertEquals(1, phone.global[ADB_ENABLED])
            // Without the permission, USB debugging and developer options stay on, and the user is told so.
            val report = reports.single()!!
            assertFalse(report.canWriteSecureSettings)
            assertTrue(SafePauseSwitch.UsbDebugging in report.leftOn)
            assertTrue(SafePauseSwitch.DeveloperOptions in report.leftOn)
            assertTrue(SafePauseSwitch.UsbDebugging in fallback.status.value.switchesLeftOn)
            fallback.restore()
            assertEquals(1, openedSettings)
        } finally {
            fallback.disposeForTest()
            sut.disposeForTest()
        }
    }

    @Test
    fun grantFromTheSettingsPageShowsTheApprovalPromptAndItsOutcome() {
        val phone = phone(writable = false)
        val seen = mutableListOf<SafePauseGrantState>()
        grantResult = { SafePauseGrantState.FailedNotApproved }
        val sut = controller(phone)
        sut.grantWriteSecureSettings()
        seen += sut.status.value.grantState
        assertEquals(listOf(30_000), grantTimeouts)
        assertEquals(listOf(SafePauseGrantState.FailedNotApproved), seen)

        grantResult = { it.writable = true; SafePauseGrantState.Idle }
        sut.grantWriteSecureSettings()
        assertTrue(sut.status.value.canWriteSecureSettings)
        assertEquals(SafePauseGrantState.Idle, sut.status.value.grantState)
    }
}
