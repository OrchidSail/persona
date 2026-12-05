package persona.platform.phonetools.control

import android.app.Application
import android.content.Context
import android.content.ContextWrapper
import android.graphics.Bitmap
import android.graphics.Canvas
import android.graphics.Color
import android.graphics.Rect
import android.os.Build
import android.os.Looper
import android.view.Gravity
import android.view.View
import android.view.ViewGroup
import android.view.WindowManager
import android.view.accessibility.AccessibilityNodeInfo
import android.view.accessibility.AccessibilityWindowInfo
import android.widget.TextView
import androidx.core.content.ContextCompat
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.async
import kotlinx.coroutines.cancelAndJoin
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.UnconfinedTestDispatcher
import kotlinx.coroutines.test.advanceTimeBy
import kotlinx.coroutines.test.resetMain
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import kotlinx.coroutines.test.setMain
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertSame
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Shadows
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import org.robolectric.shadows.ShadowChoreographer
import persona.platform.phonetools.R
import java.lang.reflect.Proxy
import java.time.Duration
import java.util.concurrent.TimeUnit

@OptIn(ExperimentalCoroutinesApi::class)
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "zh-w400dp-h800dp-xhdpi")
class PhoneControlOverlayResilienceAndForegroundCueTest {

    private data class MountedWindow(
        val view: View,
        var params: WindowManager.LayoutParams,
    )

    private class RecordingWindowManager(
        private val delegate: WindowManager,
        var addViewError: (() -> Throwable?)? = null,
        var updateViewLayoutError: (() -> Throwable?)? = null,
    ) {
        val activeWindows = mutableListOf<MountedWindow>()
        val addedHistory = mutableListOf<MountedWindow>()
        val removedViews = mutableListOf<View>()

        val proxy: WindowManager = Proxy.newProxyInstance(
            WindowManager::class.java.classLoader,
            arrayOf(WindowManager::class.java),
        ) { _, method, args ->
            when (method.name) {
                "addView" -> {
                    val view = args!![0] as View
                    val params = args[1] as WindowManager.LayoutParams
                    addViewError?.invoke()?.let { throw it }
                    val record = MountedWindow(view, params)
                    val _ = activeWindows.add(record)
                    val _ = addedHistory.add(record)
                    Unit
                }
                "updateViewLayout" -> {
                    val view = args!![0] as View
                    val params = args[1] as WindowManager.LayoutParams
                    updateViewLayoutError?.invoke()?.let { throw it }
                    activeWindows.firstOrNull { it.view === view }?.params = params
                    Unit
                }
                "removeViewImmediate", "removeView" -> {
                    val view = args!![0] as View
                    val _ = removedViews.add(view)
                    val _ = activeWindows.removeAll { it.view === view }
                    Unit
                }
                else -> method.invoke(delegate, *(args ?: emptyArray()))
            }
        } as WindowManager

        fun findActiveByTitle(title: String): MountedWindow? =
            activeWindows.lastOrNull { it.params.title?.toString() == title }
    }

    private fun fakeHostContext(base: Context): Context = object : ContextWrapper(base) {}

    private fun findTextView(root: View, predicate: (TextView) -> Boolean): TextView? {
        if (root is TextView && predicate(root)) return root
        if (root is ViewGroup) {
            for (i in 0 until root.childCount) {
                findTextView(root.getChildAt(i), predicate)?.let { return it }
            }
        }
        return null
    }

    private fun fgRunningSummary(step: Int = 2) = OverlayTaskSummary(
        taskId = "t-fg-1",
        status = "running",
        step = step,
        actionSummary = "Tapping search box",
        isActive = true,
        usingVirtualDisplay = false,
        keepScreenOnForeground = true,
    )

    @After
    fun tearDown() {
        PhoneControlAccessibilityService.screenshotOnceInvoker = null
        PhoneControlGateState.resetForShutdown()
        Dispatchers.resetMain()
    }

    @Test
    fun hiddenWhileRestoresBothWindowsOnCoroutineCancelDuringDelayAndBlock() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        Dispatchers.setMain(dispatcher)
        val app = ApplicationProvider.getApplicationContext<Application>()
        val spyWm = RecordingWindowManager(app.getSystemService(WindowManager::class.java))
        val overlay = TaskStatusOverlay(
            context = app,
            onTogglePause = {},
            onTakeoverOrResumePhone = {},
            onEmergencyStop = {},
            accessibilityHostProvider = { null },
            canDrawOverlaysProvider = { true },
            windowManagerProvider = { spyWm.proxy },
        )

        try {
            overlay.update(fgRunningSummary())
            Shadows.shadowOf(Looper.getMainLooper()).idle()
            assertTrue(overlay.isShowing)
            assertTrue(overlay.isForegroundFrameShowing)
            val mainView = requireNotNull(overlay.currentRootViewForTest)
            val frameView = requireNotNull(overlay.foregroundFrameViewForTest)
            assertEquals(View.VISIBLE, mainView.visibility)
            assertEquals(View.VISIBLE, frameView.visibility)

            // 1. Cancel during the 60ms pre-capture settle delay -> must 100% restore VISIBLE!
            val cancelDuringDelay = launch {
                overlay.hiddenWhile {
                    error("block should not run when cancelled during settle delay")
                }
            }
            advanceTimeBy(20L)
            runCurrent()
            assertEquals(1, overlay.activeHiddenDepth)
            assertEquals(View.INVISIBLE, mainView.visibility)
            assertEquals(View.INVISIBLE, frameView.visibility)

            cancelDuringDelay.cancelAndJoin()
            runCurrent()
            assertEquals(0, overlay.activeHiddenDepth)
            assertEquals(View.VISIBLE, mainView.visibility)
            assertEquals(View.VISIBLE, frameView.visibility)

            // 2. Cancel while suspended inside block() -> NonCancellable finally must restore VISIBLE!
            val enteredBlock = CompletableDeferred<Unit>()
            val cancelInsideBlock = launch {
                overlay.hiddenWhile {
                    val _ = enteredBlock.complete(Unit)
                    delay(10_000L)
                }
            }
            advanceTimeBy(60L)
            runCurrent()
            enteredBlock.await()
            assertEquals(1, overlay.activeHiddenDepth)
            assertEquals(View.INVISIBLE, mainView.visibility)
            assertEquals(View.INVISIBLE, frameView.visibility)

            cancelInsideBlock.cancelAndJoin()
            runCurrent()
            assertEquals(0, overlay.activeHiddenDepth)
            assertEquals(View.VISIBLE, mainView.visibility)
            assertEquals(View.VISIBLE, frameView.visibility)
            assertEquals(1f, mainView.alpha, 0.001f)
            assertEquals(1f, frameView.alpha, 0.001f)
        } finally {
            overlay.hide()
            Shadows.shadowOf(Looper.getMainLooper()).idle()
        }
    }

    @Test
    fun concurrentAndNestedHiddenWhileMaintainsReferenceCount() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        Dispatchers.setMain(dispatcher)
        val app = ApplicationProvider.getApplicationContext<Application>()
        val spyWm = RecordingWindowManager(app.getSystemService(WindowManager::class.java))
        val overlay = TaskStatusOverlay(
            context = app,
            onTogglePause = {},
            onTakeoverOrResumePhone = {},
            onEmergencyStop = {},
            accessibilityHostProvider = { null },
            canDrawOverlaysProvider = { true },
            windowManagerProvider = { spyWm.proxy },
        )

        try {
            overlay.update(fgRunningSummary())
            Shadows.shadowOf(Looper.getMainLooper()).idle()
            val mainView = requireNotNull(overlay.currentRootViewForTest)
            val frameView = requireNotNull(overlay.foregroundFrameViewForTest)

            val gate1 = CompletableDeferred<Unit>()
            val gate2 = CompletableDeferred<Unit>()
            val entered1 = CompletableDeferred<Unit>()
            val entered2 = CompletableDeferred<Unit>()

            val job1 = async {
                overlay.hiddenWhile {
                    val _ = entered1.complete(Unit)
                    gate1.await()
                    "first"
                }
            }
            advanceTimeBy(60L)
            runCurrent()
            entered1.await()
            assertEquals(1, overlay.activeHiddenDepth)
            assertEquals(View.INVISIBLE, mainView.visibility)
            assertEquals(View.INVISIBLE, frameView.visibility)

            val job2 = async {
                overlay.hiddenWhile {
                    val _ = entered2.complete(Unit)
                    gate2.await()
                    "second"
                }
            }
            advanceTimeBy(60L)
            runCurrent()
            entered2.await()
            assertEquals(2, overlay.activeHiddenDepth)

            // First exits: depth drops to 1, windows MUST stay INVISIBLE until second finishes!
            val _ = gate1.complete(Unit)
            runCurrent()
            assertEquals("first", job1.await())
            assertEquals(1, overlay.activeHiddenDepth)
            assertEquals(View.INVISIBLE, mainView.visibility)
            assertEquals(View.INVISIBLE, frameView.visibility)

            // Second exits: depth drops to 0, both windows become VISIBLE again!
            val _ = gate2.complete(Unit)
            runCurrent()
            assertEquals("second", job2.await())
            assertEquals(0, overlay.activeHiddenDepth)
            assertEquals(View.VISIBLE, mainView.visibility)
            assertEquals(View.VISIBLE, frameView.visibility)

            // Nested hiddenWhile inside hiddenWhile
            val nestedResult = overlay.hiddenWhile {
                assertEquals(1, overlay.activeHiddenDepth)
                assertEquals(View.INVISIBLE, mainView.visibility)
                val inner = overlay.hiddenWhile {
                    assertEquals(2, overlay.activeHiddenDepth)
                    assertEquals(View.INVISIBLE, mainView.visibility)
                    "inner"
                }
                assertEquals(1, overlay.activeHiddenDepth)
                assertEquals(View.INVISIBLE, mainView.visibility)
                "outer-$inner"
            }
            assertEquals("outer-inner", nestedResult)
            assertEquals(0, overlay.activeHiddenDepth)
            assertEquals(View.VISIBLE, mainView.visibility)
            assertEquals(View.VISIBLE, frameView.visibility)
        } finally {
            overlay.hide()
            Shadows.shadowOf(Looper.getMainLooper()).idle()
        }
    }

    @Test
    fun passGesturesThroughRestoresTouchabilityOnCancellationAndNestedCalls() = runTest {
        val dispatcher = UnconfinedTestDispatcher(testScheduler)
        Dispatchers.setMain(dispatcher)
        val app = ApplicationProvider.getApplicationContext<Application>()
        val spyWm = RecordingWindowManager(app.getSystemService(WindowManager::class.java))
        val overlay = TaskStatusOverlay(
            context = app,
            onTogglePause = {},
            onTakeoverOrResumePhone = {},
            onEmergencyStop = {},
            accessibilityHostProvider = { null },
            canDrawOverlaysProvider = { true },
            windowManagerProvider = { spyWm.proxy },
        )

        try {
            overlay.update(fgRunningSummary())
            Shadows.shadowOf(Looper.getMainLooper()).idle()
            val mainParams = requireNotNull(overlay.currentLayoutParams)
            val frameParams = requireNotNull(overlay.foregroundFrameLayoutParams)
            assertEquals(0, mainParams.flags and WindowManager.LayoutParams.FLAG_NOT_TOUCHABLE)
            assertTrue((frameParams.flags and WindowManager.LayoutParams.FLAG_NOT_TOUCHABLE) != 0)

            val entered = CompletableDeferred<Unit>()
            val job = launch {
                overlay.passGesturesThrough {
                    val _ = entered.complete(Unit)
                    delay(10_000L)
                }
            }
            entered.await()
            assertEquals(1, overlay.activeGestureDepth)
            assertTrue((mainParams.flags and WindowManager.LayoutParams.FLAG_NOT_TOUCHABLE) != 0)

            // Cancelling mid-gesture MUST restore touchability via NonCancellable finally!
            job.cancelAndJoin()
            assertEquals(0, overlay.activeGestureDepth)
            assertEquals(0, mainParams.flags and WindowManager.LayoutParams.FLAG_NOT_TOUCHABLE)
            // Fullscreen frame must ALWAYS stay non-touchable!
            assertTrue((frameParams.flags and WindowManager.LayoutParams.FLAG_NOT_TOUCHABLE) != 0)

            // Nested passGesturesThrough keeps FLAG_NOT_TOUCHABLE until outermost exits
            val res = overlay.passGesturesThrough {
                assertTrue((mainParams.flags and WindowManager.LayoutParams.FLAG_NOT_TOUCHABLE) != 0)
                overlay.passGesturesThrough {
                    assertEquals(2, overlay.activeGestureDepth)
                    assertTrue((mainParams.flags and WindowManager.LayoutParams.FLAG_NOT_TOUCHABLE) != 0)
                    "nested-gesture"
                }.also {
                    assertEquals(1, overlay.activeGestureDepth)
                    assertTrue((mainParams.flags and WindowManager.LayoutParams.FLAG_NOT_TOUCHABLE) != 0)
                }
            }
            assertEquals("nested-gesture", res)
            assertEquals(0, overlay.activeGestureDepth)
            assertEquals(0, mainParams.flags and WindowManager.LayoutParams.FLAG_NOT_TOUCHABLE)
        } finally {
            overlay.hide()
            Shadows.shadowOf(Looper.getMainLooper()).idle()
        }
    }

    @Test
    fun throttledScreenshotRetryRestoresOverlayVisibleDuringBackoffAndOnlyHidesPerAttempt() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        Dispatchers.setMain(dispatcher)
        val app = ApplicationProvider.getApplicationContext<Application>()
        val spyWm = RecordingWindowManager(app.getSystemService(WindowManager::class.java))
        val overlay = TaskStatusOverlay(
            context = app,
            onTogglePause = {},
            onTakeoverOrResumePhone = {},
            onEmergencyStop = {},
            accessibilityHostProvider = { null },
            canDrawOverlaysProvider = { true },
            windowManagerProvider = { spyWm.proxy },
        )

        try {
            overlay.update(fgRunningSummary())
            Shadows.shadowOf(Looper.getMainLooper()).idle()
            val mainView = requireNotNull(overlay.currentRootViewForTest)
            val frameView = requireNotNull(overlay.foregroundFrameViewForTest)

            var attemptCount = 0
            val visibilitiesDuringAttempts = mutableListOf<Pair<Int, Int>>()
            val payload = ScreenshotPayload(
                mimeType = "image/jpeg",
                width = 100,
                height = 200,
                scaleX = 1.0,
                scaleY = 1.0,
                bytes = 12,
                dataBase64 = "AAAA",
            )

            val captureDeferred = async {
                PhoneControlAccessibilityService.captureScreenshotWithOverlayGuard(
                    overlay = overlay,
                    throttleRetryDelayMs = PhoneControlAccessibilityService.SCREENSHOT_THROTTLE_RETRY_DELAY_MS,
                ) {
                    attemptCount += 1
                    val _ = visibilitiesDuringAttempts.add(mainView.visibility to frameView.visibility)
                    if (attemptCount == 1) {
                        PhoneControlAccessibilityService.ScreenshotAttempt.Throttled
                    } else {
                        PhoneControlAccessibilityService.ScreenshotAttempt.Done(
                            ScreenshotCaptureResult(payload = payload),
                        )
                    }
                }
            }

            // Advance just past attempt 1 (60ms settle -> Throttled returns immediately).
            advanceTimeBy(60L)
            runCurrent()
            assertEquals(1, attemptCount)
            assertEquals(listOf(View.INVISIBLE to View.INVISIBLE), visibilitiesDuringAttempts)

            // CRITICAL: During the 1,050ms throttle backoff delay, BOTH main overlay and glow frame MUST be VISIBLE!
            assertEquals(0, overlay.activeHiddenDepth)
            assertEquals(View.VISIBLE, mainView.visibility)
            assertEquals(View.VISIBLE, frameView.visibility)

            advanceTimeBy(500L)
            runCurrent()
            assertEquals(1, attemptCount)
            assertEquals(View.VISIBLE, mainView.visibility)
            assertEquals(View.VISIBLE, frameView.visibility)

            // Advance through end of 1,050ms backoff + 30ms into attempt 2 settle -> hidden again briefly
            advanceTimeBy(580L)
            runCurrent()
            assertEquals(1, overlay.activeHiddenDepth)
            assertEquals(View.INVISIBLE, mainView.visibility)
            assertEquals(View.INVISIBLE, frameView.visibility)

            // Finish attempt 2 settle -> capture succeeds and restores VISIBLE immediately!
            advanceTimeBy(40L)
            runCurrent()
            val result = captureDeferred.await()
            assertEquals(2, attemptCount)
            assertNotNull(result.payload)
            assertEquals(
                listOf(View.INVISIBLE to View.INVISIBLE, View.INVISIBLE to View.INVISIBLE),
                visibilitiesDuringAttempts,
            )
            assertEquals(0, overlay.activeHiddenDepth)
            assertEquals(View.VISIBLE, mainView.visibility)
            assertEquals(View.VISIBLE, frameView.visibility)
        } finally {
            overlay.hide()
            Shadows.shadowOf(Looper.getMainLooper()).idle()
        }
    }

    @Test
    fun newTaskDuringTerminalFadeOutCancelsAnimationRestoresAlphaAndUpdateSelfHealsVisibility() {
        val app = ApplicationProvider.getApplicationContext<Application>()
        val spyWm = RecordingWindowManager(app.getSystemService(WindowManager::class.java))
        var autoDismissCount = 0
        val overlay = TaskStatusOverlay(
            context = app,
            onTogglePause = {},
            onTakeoverOrResumePhone = {},
            onEmergencyStop = {},
            onAutoDismissed = { autoDismissCount++ },
            accessibilityHostProvider = { null },
            canDrawOverlaysProvider = { true },
            windowManagerProvider = { spyWm.proxy },
        )

        try {
            // Start Task 1 in foreground mode
            overlay.update(fgRunningSummary(step = 1))
            Shadows.shadowOf(Looper.getMainLooper()).idle()
            val originalView = requireNotNull(overlay.currentRootViewForTest)
            assertTrue(overlay.isShowing)
            assertTrue(overlay.isForegroundFrameShowing)

            // Finish Task 1 -> foreground glow frame unmounts immediately; main bar waits 2500ms then fades out
            overlay.update(
                OverlayTaskSummary(
                    taskId = "t-fg-1",
                    status = "done",
                    step = 2,
                    actionSummary = "Completed",
                    isActive = false,
                    usingVirtualDisplay = false,
                ),
            )
            Shadows.shadowOf(Looper.getMainLooper()).idle()
            assertTrue(overlay.isShowing)
            assertFalse("Glow frame must unmount immediately when task ends", overlay.isForegroundFrameShowing)

            // Trigger the 2,500ms dismiss callback with Choreographer paused so the 220ms fade-out
            // stays in-flight (mid-fade) instead of finishing synchronously in Robolectric!
            val prevFrameDelay = ShadowChoreographer.getFrameDelay()
            ShadowChoreographer.setFrameDelay(Duration.ofMillis(16))
            ShadowChoreographer.setPaused(true)
            try {
                Shadows.shadowOf(Looper.getMainLooper()).idleFor(TaskStatusOverlay.AUTO_DISMISS_DELAY_MS, TimeUnit.MILLISECONDS)
                assertTrue("Overlay must still be showing while fade-out is in flight", overlay.isShowing)
                assertEquals("Auto-dismiss must not have completed mid-fade", 0, autoDismissCount)
                // Simulate mid-fade alpha (before endAction finishes) when a new task arrives
                originalView.alpha = 0.2f

                // Task 2 arrives mid-fade! cancelPendingDismissOnMain() must cancel animation & restore alpha = 1f
                overlay.update(fgRunningSummary(step = 1).copy(taskId = "t-fg-2"))
                Shadows.shadowOf(Looper.getMainLooper()).idle()
                assertTrue(overlay.isShowing)
                assertTrue(overlay.isForegroundFrameShowing)
                val reusedView = requireNotNull(overlay.currentRootViewForTest)
                assertSame("Task 2 should reuse existing mounted view without losing visibility", originalView, reusedView)
                assertEquals(View.VISIBLE, reusedView.visibility)
                assertEquals(1f, reusedView.alpha, 0.001f)

                // Resume Choreographer and advance past the old fade duration: Task 2 remains visible and opaque!
                ShadowChoreographer.setPaused(false)
                Shadows.shadowOf(Looper.getMainLooper()).idleFor(500L, TimeUnit.MILLISECONDS)
                assertTrue(overlay.isShowing)
                assertEquals(0, autoDismissCount)
                assertEquals(View.VISIBLE, reusedView.visibility)
                assertEquals(1f, reusedView.alpha, 0.001f)

                // Self-healing in update(summary): if visibility/alpha was corrupted externally while hiddenDepth == 0
                reusedView.visibility = View.INVISIBLE
                reusedView.alpha = 0f
                overlay.update(fgRunningSummary(step = 3).copy(taskId = "t-fg-2"))
                Shadows.shadowOf(Looper.getMainLooper()).idle()
                assertEquals(View.VISIBLE, reusedView.visibility)
                assertEquals(1f, reusedView.alpha, 0.001f)
            } finally {
                ShadowChoreographer.setPaused(false)
                ShadowChoreographer.setFrameDelay(prevFrameDelay)
            }
        } finally {
            overlay.hide()
            Shadows.shadowOf(Looper.getMainLooper()).idle()
        }
    }

    @Test
    fun transientAccessibilityHostFailureFallsBackAndRecoversOnSubsequentUpdate() {
        val app = ApplicationProvider.getApplicationContext<Application>()
        val baseWm = app.getSystemService(WindowManager::class.java)
        val a11yHost = fakeHostContext(app)
        var a11yAddShouldFail = false
        var a11yUpdateShouldFail = false
        var canDrawOverlays = true

        val a11yWm = RecordingWindowManager(
            delegate = baseWm,
            addViewError = { if (a11yAddShouldFail) WindowManager.BadTokenException("transient addView token") else null },
            updateViewLayoutError = { if (a11yUpdateShouldFail) WindowManager.BadTokenException("stale layout token") else null },
        )
        val appWm = RecordingWindowManager(baseWm)

        val overlay = TaskStatusOverlay(
            context = app,
            onTogglePause = {},
            onTakeoverOrResumePhone = {},
            onEmergencyStop = {},
            accessibilityHostProvider = { a11yHost },
            canDrawOverlaysProvider = { canDrawOverlays },
            windowManagerProvider = { ctx -> if (ctx === a11yHost) a11yWm.proxy else appWm.proxy },
        )

        try {
            // 1. Mount initially on TYPE_ACCESSIBILITY_OVERLAY
            overlay.update(fgRunningSummary(step = 1))
            Shadows.shadowOf(Looper.getMainLooper()).idle()
            assertTrue(overlay.isShowing)
            assertTrue(overlay.isForegroundFrameShowing)
            assertEquals(WindowManager.LayoutParams.TYPE_ACCESSIBILITY_OVERLAY, overlay.activeWindowType)
            assertEquals(WindowManager.LayoutParams.TYPE_ACCESSIBILITY_OVERLAY, overlay.activeForegroundFrameWindowType)

            // 2. Simulate stale accessibility token on updateViewLayout + addView -> smooth fallback to TYPE_APPLICATION_OVERLAY
            a11yUpdateShouldFail = true
            a11yAddShouldFail = true
            // Toggle keepScreenOnForeground to trigger updateViewLayout on the live window
            overlay.update(fgRunningSummary(step = 2).copy(keepScreenOnForeground = false))
            Shadows.shadowOf(Looper.getMainLooper()).idle()

            assertTrue("Overlay must remain visible via fallback", overlay.isShowing)
            assertTrue("Foreground frame must also migrate to fallback", overlay.isForegroundFrameShowing)
            assertEquals(WindowManager.LayoutParams.TYPE_APPLICATION_OVERLAY, overlay.activeWindowType)
            assertEquals(WindowManager.LayoutParams.TYPE_APPLICATION_OVERLAY, overlay.activeForegroundFrameWindowType)

            // 3. Even when both fail initially (canDrawOverlays=false & a11y transiently throws), next update auto-recovers!
            overlay.hide()
            Shadows.shadowOf(Looper.getMainLooper()).idle()
            canDrawOverlays = false
            a11yAddShouldFail = true
            a11yUpdateShouldFail = false
            overlay.update(fgRunningSummary(step = 1))
            Shadows.shadowOf(Looper.getMainLooper()).idle()
            assertFalse(overlay.isShowing)
            assertFalse(overlay.isForegroundFrameShowing)

            // Transient failure clears -> next update automatically remounts both windows!
            a11yAddShouldFail = false
            overlay.update(fgRunningSummary(step = 2))
            Shadows.shadowOf(Looper.getMainLooper()).idle()
            assertTrue(overlay.isShowing)
            assertTrue(overlay.isForegroundFrameShowing)
            assertEquals(WindowManager.LayoutParams.TYPE_ACCESSIBILITY_OVERLAY, overlay.activeWindowType)
            assertEquals(WindowManager.LayoutParams.TYPE_ACCESSIBILITY_OVERLAY, overlay.activeForegroundFrameWindowType)
        } finally {
            overlay.hide()
            Shadows.shadowOf(Looper.getMainLooper()).idle()
        }
    }

    @Test
    fun foregroundControlFrameFlagsColorsTransparencyTopBarAndLifecycleTransitions() {
        val app = ApplicationProvider.getApplicationContext<Application>()
        val baseWm = app.getSystemService(WindowManager::class.java)
        val a11yHost = fakeHostContext(app)
        val a11yWm = RecordingWindowManager(baseWm)
        var pauseClicks = 0
        var stopClicks = 0

        val overlay = TaskStatusOverlay(
            context = app,
            onTogglePause = { pauseClicks++ },
            onTakeoverOrResumePhone = {},
            onEmergencyStop = { stopClicks++ },
            accessibilityHostProvider = { a11yHost },
            canDrawOverlaysProvider = { true },
            windowManagerProvider = { a11yWm.proxy },
            initialMinimized = true,
        )

        try {
            // 1. Active foreground control mounts FOREGROUND_BAR + PersonaForegroundControlFrame
            overlay.update(fgRunningSummary(step = 3))
            Shadows.shadowOf(Looper.getMainLooper()).idle()

            assertEquals(OverlayDisplayMode.FOREGROUND_BAR, overlay.displayMode)
            assertTrue(overlay.isShowing)
            assertTrue(overlay.isForegroundFrameShowing)

            val barWindow = requireNotNull(a11yWm.findActiveByTitle(TaskStatusOverlay.OVERLAY_WINDOW_TITLE))
            assertEquals(Gravity.TOP or Gravity.CENTER_HORIZONTAL, barWindow.params.gravity)
            val expectedRunningLabel = app.getString(R.string.phonetools_overlay_fg_bar_running_step, 3)
            assertNotNull("Expected foreground running label: $expectedRunningLabel", findTextView(barWindow.view) {
                it.text.toString() == expectedRunningLabel
            })

            // One-tap Pause and Stop buttons on top bar work directly
            val pauseBtn = requireNotNull(findTextView(barWindow.view) {
                it.text.toString() == app.getString(R.string.phonetools_overlay_action_pause)
            })
            val stopBtn = requireNotNull(findTextView(barWindow.view) {
                it.text.toString() == app.getString(R.string.phonetools_overlay_action_stop)
            })
            val _ = pauseBtn.performClick()
            val _ = stopBtn.performClick()
            assertEquals(1, pauseClicks)
            assertEquals(1, stopClicks)

            // Verify fullscreen breathing frame window flags, dimensions, cutout mode, accessibility exclusion
            val frameWindow = requireNotNull(a11yWm.findActiveByTitle(TaskStatusOverlay.FOREGROUND_FRAME_WINDOW_TITLE))
            val frameParams = frameWindow.params
            assertEquals(WindowManager.LayoutParams.TYPE_ACCESSIBILITY_OVERLAY, frameParams.type)
            assertEquals(WindowManager.LayoutParams.MATCH_PARENT, frameParams.width)
            assertEquals(WindowManager.LayoutParams.MATCH_PARENT, frameParams.height)
            val requiredFlags = WindowManager.LayoutParams.FLAG_NOT_TOUCHABLE or
                WindowManager.LayoutParams.FLAG_NOT_FOCUSABLE or
                WindowManager.LayoutParams.FLAG_LAYOUT_IN_SCREEN or
                WindowManager.LayoutParams.FLAG_LAYOUT_NO_LIMITS
            assertEquals(requiredFlags, frameParams.flags and requiredFlags)
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.P) {
                assertEquals(
                    WindowManager.LayoutParams.LAYOUT_IN_DISPLAY_CUTOUT_MODE_SHORT_EDGES,
                    frameParams.layoutInDisplayCutoutMode,
                )
            }

            val frameView = frameWindow.view as ForegroundControlFrameView
            assertFalse(frameView.isClickable)
            assertFalse(frameView.isFocusable)
            assertEquals(View.IMPORTANT_FOR_ACCESSIBILITY_NO_HIDE_DESCENDANTS, frameView.importantForAccessibility)
            assertEquals(ForegroundFrameVisualState.RUNNING, frameView.currentVisualState)
            assertEquals(ContextCompat.getColor(app, R.color.phonetools_overlay_fg_frame_running_start), frameView.activeStartColor)
            assertTrue(frameView.isBreathing)

            // Verify drawing: perimeter has glowing border pixels while center is 100% transparent!
            val bmp = Bitmap.createBitmap(400, 800, Bitmap.Config.ARGB_8888)
            try {
                frameView.measure(
                    View.MeasureSpec.makeMeasureSpec(400, View.MeasureSpec.EXACTLY),
                    View.MeasureSpec.makeMeasureSpec(800, View.MeasureSpec.EXACTLY),
                )
                frameView.layout(0, 0, 400, 800)
                val canvas = Canvas(bmp)
                frameView.draw(canvas)
                assertEquals("Center of foreground frame must stay 100% transparent", 0, Color.alpha(bmp.getPixel(200, 400)))
                assertTrue("Edge of foreground frame must render visible glow border", Color.alpha(bmp.getPixel(200, 2)) > 0)
            } finally {
                bmp.recycle()
            }

            // 2. Paused state changes frame to amber and updates top bar to paused/Resume
            overlay.update(fgRunningSummary(step = 3).copy(status = "paused", isPaused = true))
            Shadows.shadowOf(Looper.getMainLooper()).idle()
            assertEquals(ForegroundFrameVisualState.PAUSED, frameView.currentVisualState)
            assertEquals(ContextCompat.getColor(app, R.color.phonetools_overlay_fg_frame_paused_start), frameView.activeStartColor)
            assertNotNull(findTextView(barWindow.view) {
                it.text.toString() == app.getString(R.string.phonetools_overlay_fg_bar_paused)
            })
            assertNotNull(findTextView(barWindow.view) {
                it.text.toString() == app.getString(R.string.phonetools_overlay_action_resume)
            })

            // 3. Pending attention switches frame to ATTENTION state and pulses top bar
            overlay.update(
                fgRunningSummary(step = 3).copy(
                    status = "waiting_on_phone",
                    isWaitingOnPhone = true,
                    handoverPhase = HandoverPhase.PENDING_ATTENTION,
                ),
            )
            Shadows.shadowOf(Looper.getMainLooper()).idle()
            assertEquals(ForegroundFrameVisualState.ATTENTION, frameView.currentVisualState)
            assertEquals(ContextCompat.getColor(app, R.color.phonetools_overlay_fg_frame_attention_start), frameView.activeStartColor)
            assertTrue(overlay.isPulsing)

            // 4. Mode B FULLSCREEN manual takeover unmounts glow frame and shows FULLSCREEN_BAR
            overlay.update(
                fgRunningSummary(step = 3).copy(
                    status = "waiting_on_phone",
                    isWaitingOnPhone = true,
                    handoverPhase = HandoverPhase.FULLSCREEN,
                ),
            )
            Shadows.shadowOf(Looper.getMainLooper()).idle()
            assertEquals(OverlayDisplayMode.FULLSCREEN_BAR, overlay.displayMode)
            assertFalse("Glow frame must unmount in Mode B FULLSCREEN takeover", overlay.isForegroundFrameShowing)
            assertNull(a11yWm.findActiveByTitle(TaskStatusOverlay.FOREGROUND_FRAME_WINDOW_TITLE))

            // 5. Return to active foreground control -> remounts glow frame and FOREGROUND_BAR
            overlay.update(fgRunningSummary(step = 4))
            Shadows.shadowOf(Looper.getMainLooper()).idle()
            assertEquals(OverlayDisplayMode.FOREGROUND_BAR, overlay.displayMode)
            assertTrue(overlay.isForegroundFrameShowing)

            // 6. Switch back to virtual display (via update) -> unmounts glow frame and switches to MINI_PILL
            overlay.update(fgRunningSummary(step = 5).copy(usingVirtualDisplay = true))
            Shadows.shadowOf(Looper.getMainLooper()).idle()
            assertEquals(OverlayDisplayMode.MINI_PILL, overlay.displayMode)
            assertFalse("Glow frame must unmount in virtual display mode", overlay.isForegroundFrameShowing)
            assertNull(a11yWm.findActiveByTitle(TaskStatusOverlay.FOREGROUND_FRAME_WINDOW_TITLE))

            // 7. Live flip via updatePreviewFrame(usingVirtualDisplay = false -> true) mounts then unmounts frame
            overlay.updatePreviewFrame(null, usingVirtualDisplay = false)
            Shadows.shadowOf(Looper.getMainLooper()).idle()
            assertEquals(OverlayDisplayMode.FOREGROUND_BAR, overlay.displayMode)
            assertTrue(overlay.isForegroundFrameShowing)

            // Expanding from FOREGROUND_BAR -> LIGHT_CARD keeps glow frame and shows foreground card title, then collapses back
            val barWindow2 = requireNotNull(a11yWm.findActiveByTitle(TaskStatusOverlay.OVERLAY_WINDOW_TITLE))
            val expandBtn = requireNotNull(findTextView(barWindow2.view) {
                it.contentDescription == app.getString(R.string.phonetools_overlay_expand_cd)
            })
            val _ = expandBtn.performClick()
            Shadows.shadowOf(Looper.getMainLooper()).idle()
            assertEquals(OverlayDisplayMode.LIGHT_CARD, overlay.displayMode)
            assertTrue(overlay.isForegroundFrameShowing)
            val cardWindow = requireNotNull(a11yWm.findActiveByTitle(TaskStatusOverlay.OVERLAY_WINDOW_TITLE))
            val expectedFgCardTitle = app.getString(
                R.string.phonetools_overlay_fg_card_title_with_step,
                app.getString(R.string.phonetools_overlay_status_running),
                5,
            )
            assertNotNull("Expected foreground card title: $expectedFgCardTitle", findTextView(cardWindow.view) {
                it.text.toString() == expectedFgCardTitle
            })
            val collapseBtn = requireNotNull(findTextView(cardWindow.view) {
                it.contentDescription == app.getString(R.string.phonetools_overlay_collapse_cd)
            })
            val _ = collapseBtn.performClick()
            Shadows.shadowOf(Looper.getMainLooper()).idle()
            assertEquals(OverlayDisplayMode.FOREGROUND_BAR, overlay.displayMode)
            assertTrue(overlay.isForegroundFrameShowing)

            overlay.updatePreviewFrame(null, usingVirtualDisplay = true)
            Shadows.shadowOf(Looper.getMainLooper()).idle()
            assertEquals(OverlayDisplayMode.MINI_PILL, overlay.displayMode)
            assertFalse(overlay.isForegroundFrameShowing)
        } finally {
            overlay.hide()
            Shadows.shadowOf(Looper.getMainLooper()).idle()
            assertFalse(overlay.isShowing)
            assertFalse(overlay.isForegroundFrameShowing)
            assertTrue(a11yWm.activeWindows.isEmpty())
        }
    }

    @Test
    fun screenTreeCollectorFiltersOutMainOverlayAndForegroundFrameWindowsByTitle() {
        val targetRoot = AccessibilityNodeInfo().apply {
            packageName = "com.example.shop"
            className = "android.widget.Button"
            text = "Checkout"
            isVisibleToUser = true
            isClickable = true
            setBoundsInScreen(Rect(100, 400, 500, 520))
        }
        val frameRoot = AccessibilityNodeInfo().apply {
            packageName = "com.example.persona"
            className = "android.view.View"
            text = "FrameLeak"
            isVisibleToUser = true
            isClickable = false
            setBoundsInScreen(Rect(0, 0, 1080, 2340))
        }
        val barRoot = AccessibilityNodeInfo().apply {
            packageName = "com.example.persona"
            className = "android.widget.LinearLayout"
            text = "BarLeak"
            isVisibleToUser = true
            isClickable = true
            setBoundsInScreen(Rect(200, 80, 880, 180))
        }

        val targetWin = AccessibilityWindowInfo.obtain()
        Shadows.shadowOf(targetWin).setType(AccessibilityWindowInfo.TYPE_APPLICATION)
        Shadows.shadowOf(targetWin).setTitle("Shop")
        Shadows.shadowOf(targetWin).setRoot(targetRoot)
        Shadows.shadowOf(targetWin).setLayer(1)

        // Even if an OEM reports TYPE_APPLICATION for our overlay windows, title filtering MUST drop them!
        val frameWin = AccessibilityWindowInfo.obtain()
        Shadows.shadowOf(frameWin).setType(AccessibilityWindowInfo.TYPE_APPLICATION)
        Shadows.shadowOf(frameWin).setTitle(TaskStatusOverlay.FOREGROUND_FRAME_WINDOW_TITLE)
        Shadows.shadowOf(frameWin).setRoot(frameRoot)
        Shadows.shadowOf(frameWin).setLayer(10)

        val barWin = AccessibilityWindowInfo.obtain()
        Shadows.shadowOf(barWin).setType(AccessibilityWindowInfo.TYPE_APPLICATION)
        Shadows.shadowOf(barWin).setTitle(TaskStatusOverlay.OVERLAY_WINDOW_TITLE)
        Shadows.shadowOf(barWin).setRoot(barRoot)
        Shadows.shadowOf(barWin).setLayer(11)

        assertFalse(ScreenTreeCollector.isOwnOverlayWindow(targetWin))
        assertTrue(ScreenTreeCollector.isOwnOverlayWindow(frameWin))
        assertTrue(ScreenTreeCollector.isOwnOverlayWindow(barWin))

        val collected = ScreenTreeCollector.collect(
            windows = listOf(targetWin, frameWin, barWin),
            width = 1080,
            height = 2340,
            ownPackage = "com.example.persona",
        )
        assertEquals("com.example.shop", collected.topPackage)
        assertEquals(listOf("Checkout"), collected.visibleTexts)
        assertEquals(1, collected.nodes.size)
        assertEquals("Checkout", collected.nodes.first().element.name)
    }

    @Test
    fun accessibilityServiceCaptureScreenshotJpegUsesSplitOverlayGuardEndToEnd() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        Dispatchers.setMain(dispatcher)
        val app = ApplicationProvider.getApplicationContext<Application>()
        val spyWm = RecordingWindowManager(app.getSystemService(WindowManager::class.java))
        val overlay = TaskStatusOverlay(
            context = app,
            onTogglePause = {},
            onTakeoverOrResumePhone = {},
            onEmergencyStop = {},
            accessibilityHostProvider = { null },
            canDrawOverlaysProvider = { true },
            windowManagerProvider = { spyWm.proxy },
        )
        val service = PhoneControlAccessibilityService()

        try {
            PhoneControlGateState.update(master = true, otp = true)
            PhoneControlGateState.activeOverlay = overlay
            overlay.update(fgRunningSummary(step = 1))
            Shadows.shadowOf(Looper.getMainLooper()).idle()
            val mainView = requireNotNull(overlay.currentRootViewForTest)
            val frameView = requireNotNull(overlay.foregroundFrameViewForTest)

            var calls = 0
            PhoneControlAccessibilityService.screenshotOnceInvoker = { _, _, _, _ ->
                calls += 1
                assertEquals(View.INVISIBLE, mainView.visibility)
                assertEquals(View.INVISIBLE, frameView.visibility)
                if (calls == 1) {
                    PhoneControlAccessibilityService.ScreenshotAttempt.Throttled
                } else {
                    PhoneControlAccessibilityService.ScreenshotAttempt.Done(
                        ScreenshotCaptureResult(
                            payload = ScreenshotPayload("image/jpeg", 10, 20, 1.0, 1.0, 8, "BBBB"),
                        ),
                    )
                }
            }

            val job = async { service.captureScreenshotJpeg() }
            advanceTimeBy(60L)
            runCurrent()
            assertEquals(1, calls)
            // Restored visible immediately before 1,050ms throttle delay!
            assertEquals(View.VISIBLE, mainView.visibility)
            assertEquals(View.VISIBLE, frameView.visibility)

            advanceTimeBy(1_050L + 60L)
            runCurrent()
            val res = job.await()
            assertEquals(2, calls)
            assertNotNull(res.payload)
            assertEquals(View.VISIBLE, mainView.visibility)
            assertEquals(View.VISIBLE, frameView.visibility)
        } finally {
            overlay.hide()
            Shadows.shadowOf(Looper.getMainLooper()).idle()
        }
    }
}
