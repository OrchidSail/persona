package persona.platform.phonetools.control

import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.test.runTest
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.boolean
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.put
import kotlinx.serialization.json.putJsonObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config

/**
 * The upstream phone_control fixes carried into the personal executor: a stop on the phone stays final until the hub
 * ends the task (#29504), a primitive argument of the wrong JSON type answers invalid_params (#29450), and a tap_xy
 * with no screen held reads the screen before the gate checks it (#29450).
 */
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35])
class UpstreamFixPortsTest {

    private class CountingScreen(private val snap: ScreenSnapshot) : ScreenPort {
        var captures = 0
        var taps = 0
        override suspend fun captureSnapshot(includeScreenshot: Boolean, screenshotMaxEdge: Int, screenshotQuality: Int): ScreenSnapshot {
            captures++
            return snap
        }
        override suspend fun tapRef(ref: String, snapshotId: String) = ActionOutcome.Ok("ok")
        override suspend fun tapXY(x: Int, y: Int): ActionOutcome {
            taps++
            return ActionOutcome.Ok("ok")
        }
        override suspend fun doubleTapRef(ref: String, snapshotId: String) = ActionOutcome.Ok("ok")
        override suspend fun longPressRef(ref: String, snapshotId: String) = ActionOutcome.Ok("ok")
        override suspend fun swipe(x1: Int, y1: Int, x2: Int, y2: Int, durationMs: Long) = ActionOutcome.Ok("ok")
        override suspend fun scroll(ref: String?, snapshotId: String?, down: Boolean) = ActionOutcome.Ok("ok")
        override suspend fun inputText(ref: String?, snapshotId: String?, text: String, clearFirst: Boolean) = ActionOutcome.Ok("ok")
        override suspend fun pressBack() = ActionOutcome.Ok("ok")
        override suspend fun pressHome() = ActionOutcome.Ok("ok")
        override suspend fun pressRecents() = ActionOutcome.Ok("ok")
        override suspend fun launchApp(packageOrName: String, preferVirtualDisplay: Boolean) = ActionOutcome.Ok("ok")
        override suspend fun listLaunchableApps(): List<LaunchableApp> = emptyList()
        override suspend fun findLatestOtp(windowMs: Long, sinceMs: Long, appHint: String?, otpId: String?): ExtractedOtp? = null
        override suspend fun consumeOtp(windowMs: Long, sinceMs: Long, appHint: String?, otpId: String?, consume: Boolean): ExtractedOtp? = null
        override suspend fun fillVerificationCode(ref: String?, snapshotId: String?, otpId: String?, appHint: String?, sinceMs: Long, clearFirst: Boolean) =
            ActionOutcome.Ok("ok")
        override suspend fun waitMs(ms: Long) = Unit
    }

    private val payScreen = ScreenSnapshot(
        snapshotId = "snap-pay",
        displayId = 0,
        width = 1080,
        height = 2340,
        topPackage = "com.example.shop",
        elements = listOf(
            UiElement(
                ref = "@e1",
                role = "Button",
                name = "Pay now",
                centerX = 540,
                centerY = 1800,
                bounds = listOf(100, 1700, 980, 1900),
                clickable = true,
            ),
        ),
        visibleTexts = listOf("Checkout", "Pay now"),
        hasPasswordField = false,
        uiHash = 7L,
    )

    private fun ready() = DeviceControlStateProvider {
        DeviceControlSnapshot(
            masterEnabled = true,
            interactive = true,
            keyguardShowing = false,
            deviceLocked = false,
            secure = false,
            helperAvailable = true,
            userUnlocked = true,
            overlayActive = false,
            residentConnection = true,
            permissions = PhoneControlPermissions(
                accessibility = true,
                notificationListener = true,
                overlay = true,
                screenCapture = false,
                batteryOptimizationIgnored = true,
            ),
            safetyPolicy = SafetyGateConfig(blockRealPayment = true),
        )
    }

    private fun executor(screen: CountingScreen, attention: MutableList<HandoverRequest> = mutableListOf()) = PhoneControlExecutor(
        screenFactory = { screen },
        masterEnabledProvider = { true },
        safetyPolicyProvider = { SafetyGateConfig(blockRealPayment = true) },
        deviceStateProvider = ready(),
        onAttentionRequested = { val _ = attention.add(it) },
    )

    private fun call(op: String, args: JsonObject) = PhoneControlCall("c-$op-${args.hashCode()}", "", op, 10_000L, args)

    @Test
    fun aStopOnThePhoneStaysFinalUntilTheHubEndsTheTask() = runTest {
        val attention = mutableListOf<HandoverRequest>()
        val exec = executor(CountingScreen(payScreen), attention)
        assertTrue(exec.execute(call("observe", buildJsonObject { put("task_id", "t1"); put("step", 1) })).ok)
        assertTrue(exec.emergencyStopFromOverlay())

        val again = exec.execute(call("session", buildJsonObject { put("task_id", "t1"); put("status", "waiting_on_phone") }))
        assertTrue(again.ok)
        val control = again.result!!["overlay_control"]!!.jsonObject
        assertTrue("stop_requested survives a repeated waiting_on_phone", control["stop_requested"]!!.jsonPrimitive.boolean)
        assertTrue("no new request for the person after a stop", attention.isEmpty())

        val cleared = exec.execute(
            call("session", buildJsonObject { put("task_id", "t1"); put("status", "running"); put("clear_flags", true) }),
        )
        assertTrue(cleared.result!!["overlay_control"]!!.jsonObject["stop_requested"]!!.jsonPrimitive.boolean)
    }

    @Test
    fun anObjectWhereANumberBelongsIsInvalidParams() = runTest {
        val exec = executor(CountingScreen(payScreen))
        val res = exec.execute(
            call(
                "action",
                buildJsonObject {
                    put("task_id", "t2")
                    put("action", "tap_xy")
                    putJsonObject("params") { putJsonObject("x") { put("v", 1) }; put("y", 10) }
                },
            ),
        )
        assertFalse(res.ok)
        assertEquals("invalid_params", res.error?.code)
    }

    @Test
    fun aTapXyWithNoScreenHeldReadsTheScreenBeforeTheGate() = runTest {
        val screen = CountingScreen(payScreen)
        val exec = executor(screen)
        val res = exec.execute(
            call(
                "action",
                buildJsonObject {
                    put("task_id", "t3")
                    put("action", "tap_xy")
                    putJsonObject("params") { put("x", 540); put("y", 1800) }
                },
            ),
        )
        assertTrue(res.ok)
        assertTrue("the gate read the screen first", screen.captures >= 1)
        assertEquals("a payment button under the point is not tapped", 0, screen.taps)
    }
}
