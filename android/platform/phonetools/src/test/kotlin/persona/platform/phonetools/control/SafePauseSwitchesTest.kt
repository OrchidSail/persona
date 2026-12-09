package persona.platform.phonetools.control

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.SafePauseSwitch
import persona.platform.phonetools.control.SafePauseSwitches.Companion.ACCESSIBILITY_ENABLED
import persona.platform.phonetools.control.SafePauseSwitches.Companion.ADB_ENABLED
import persona.platform.phonetools.control.SafePauseSwitches.Companion.ADB_WIFI_ENABLED
import persona.platform.phonetools.control.SafePauseSwitches.Companion.DEVELOPMENT_SETTINGS_ENABLED
import persona.platform.phonetools.control.SafePauseSwitches.Companion.ENABLED_ACCESSIBILITY_SERVICES

class SafePauseSwitchesTest {
    private val own = "com.example.persona/persona.platform.phonetools.control.PhoneControlAccessibilityService"
    private val keeper = "com.example.persona/persona.android.capsule.CapsuleKeeperService"
    private val reader = "com.example.reader/.ReaderService"

    private fun phone(
        services: String = "$own:$reader:$keeper",
        a11y: Int = 1,
        wifi: Int = 1,
        adb: Int = 1,
        dev: Int = 1,
    ) = FakeSafePauseSystemSettings(
        secure = mutableMapOf(ENABLED_ACCESSIBILITY_SERVICES to services, ACCESSIBILITY_ENABLED to a11y.toString()),
        global = mutableMapOf(ADB_WIFI_ENABLED to wifi, ADB_ENABLED to adb, DEVELOPMENT_SETTINGS_ENABLED to dev),
    )

    private fun switches(settings: FakeSafePauseSystemSettings) = SafePauseSwitches(settings) { setOf(own, keeper) }

    @Test
    fun pauseTurnsEverySelectedSwitchOffThirdPartyAccessibilityIncludedAndRestorePutsThemBack() {
        val settings = phone()
        val sut = switches(settings)
        assertEquals(SafePauseSwitch.entries.toSet(), sut.switchesOn())

        val before = sut.snapshot(tcpAdbPort = 5555)
        val paused = sut.pause(before, SafePauseSwitch.entries.toSet())

        assertEquals(SafePauseSwitch.entries.toSet(), paused.paused)
        assertEquals("", settings.secure[ENABLED_ACCESSIBILITY_SERVICES])
        assertEquals("0", settings.secure[ACCESSIBILITY_ENABLED])
        assertEquals(0, settings.global[ADB_WIFI_ENABLED])
        assertEquals(0, settings.global[ADB_ENABLED])
        assertEquals(0, settings.global[DEVELOPMENT_SETTINGS_ENABLED])
        assertEquals(emptySet<SafePauseSwitch>(), sut.switchesOn())
        // Developer options go last, after the debugging switches inside them.
        assertEquals(
            listOf(ENABLED_ACCESSIBILITY_SERVICES, ACCESSIBILITY_ENABLED, ADB_WIFI_ENABLED, ADB_ENABLED, DEVELOPMENT_SETTINGS_ENABLED),
            settings.writes,
        )

        settings.writes.clear()
        val restored = sut.restore(paused)
        assertEquals(SafePauseSwitch.entries.toSet(), restored)
        assertEquals("$own:$reader:$keeper", settings.secure[ENABLED_ACCESSIBILITY_SERVICES])
        assertEquals("1", settings.secure[ACCESSIBILITY_ENABLED])
        assertEquals(1, settings.global[ADB_WIFI_ENABLED])
        assertEquals(1, settings.global[ADB_ENABLED])
        assertEquals(1, settings.global[DEVELOPMENT_SETTINGS_ENABLED])
        // Developer options come back first so the debugging switches inside them can turn on.
        assertEquals(DEVELOPMENT_SETTINGS_ENABLED, settings.writes.first())
    }

    @Test
    fun aSwitchThatWasOffBeforeThePauseIsNeverTurnedOn() {
        val settings = phone(services = "", a11y = 0, wifi = 0, adb = 1, dev = 1)
        val sut = switches(settings)

        val paused = sut.pause(sut.snapshot(0), SafePauseSwitch.entries.toSet())
        assertEquals(setOf(SafePauseSwitch.UsbDebugging, SafePauseSwitch.DeveloperOptions), paused.paused)

        sut.restore(paused)
        assertEquals(0, settings.global[ADB_WIFI_ENABLED])
        assertEquals("0", settings.secure[ACCESSIBILITY_ENABLED])
        assertEquals("", settings.secure[ENABLED_ACCESSIBILITY_SERVICES])
        assertEquals(1, settings.global[ADB_ENABLED])
        assertEquals(1, settings.global[DEVELOPMENT_SETTINGS_ENABLED])
        assertFalse(ADB_WIFI_ENABLED in settings.writes)
    }

    @Test
    fun unselectedSwitchesStayAsTheyAreButPersonasOwnServicesAlwaysGoOff() {
        val settings = phone()
        val sut = switches(settings)

        val paused = sut.pause(sut.snapshot(0), setOf(SafePauseSwitch.WirelessDebugging))
        assertEquals(setOf(SafePauseSwitch.WirelessDebugging), paused.paused)
        assertEquals(reader, settings.secure[ENABLED_ACCESSIBILITY_SERVICES])
        assertEquals("1", settings.secure[ACCESSIBILITY_ENABLED])
        assertEquals(1, settings.global[ADB_ENABLED])
        assertEquals(1, settings.global[DEVELOPMENT_SETTINGS_ENABLED])

        sut.restore(paused)
        assertEquals("$own:$reader:$keeper", settings.secure[ENABLED_ACCESSIBILITY_SERVICES])
        assertEquals(1, settings.global[ADB_WIFI_ENABLED])
    }

    @Test
    fun aServiceTheUserTurnedOnDuringThePauseIsKept() {
        val settings = phone(services = reader)
        val sut = switches(settings)
        val paused = sut.pause(sut.snapshot(0), SafePauseSwitch.entries.toSet())

        val added = "com.example.other/.OtherService"
        settings.secure[ENABLED_ACCESSIBILITY_SERVICES] = added
        sut.restore(paused)
        assertEquals("$reader:$added", settings.secure[ENABLED_ACCESSIBILITY_SERVICES])
    }

    @Test
    fun aSwitchThePlatformRefusesIsNotReportedAsOff() {
        val settings = phone().apply { locked += DEVELOPMENT_SETTINGS_ENABLED }
        val sut = switches(settings)
        val paused = sut.pause(sut.snapshot(0), SafePauseSwitch.entries.toSet())
        assertFalse(SafePauseSwitch.DeveloperOptions in paused.paused)
        assertTrue(SafePauseSwitch.DeveloperOptions in sut.switchesOn())
    }

    @Test
    fun withoutThePermissionNothingChangesAndNothingThrows() {
        val settings = phone().apply { writable = false }
        val sut = switches(settings)
        assertFalse(sut.canWrite())
        val paused = sut.pause(sut.snapshot(0), SafePauseSwitch.entries.toSet())
        assertEquals(emptySet<SafePauseSwitch>(), paused.paused)
        assertEquals(SafePauseSwitch.entries.toSet(), sut.switchesOn())
    }
}
