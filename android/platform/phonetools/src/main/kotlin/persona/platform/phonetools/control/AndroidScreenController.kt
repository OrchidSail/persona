package persona.platform.phonetools.control

import android.accessibilityservice.AccessibilityService
import android.content.Context
import android.content.Intent
import android.view.Display
import android.view.KeyEvent
import android.view.accessibility.AccessibilityNodeInfo
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.withContext
import persona.platform.phonetools.control.shell.IPhoneControlShell
import persona.platform.phonetools.control.shell.PhoneControlShellService
import java.util.UUID
import java.util.concurrent.ConcurrentHashMap
import kotlin.math.roundToInt

/**
 * [ScreenPort] on the phone's default display, driven through [PhoneControlAccessibilityService]: it reads the
 * windows the person sees and acts on them in the foreground. Verification codes come from the in-memory
 * [NotificationBuffer]. A call while the service is not connected fails with `accessibility_offline`.
 *
 * Personal build: with the privileged uid-2000 [IPhoneControlShell] and a [PhoneControlVirtualDisplay], a task can run
 * on an off-screen virtual display instead (touch and keys injected by the shell, frames read from the display), and
 * Home / Recents leave the person's own screen alone while that mode is available.
 */
internal class AndroidScreenController(
    private val context: Context,
    private val notifications: NotificationBuffer,
    private val serviceProvider: () -> PhoneControlAccessibilityService? = { PhoneControlAccessibilityService.instance.value },
    private val virtualDisplay: PhoneControlVirtualDisplay? = null,
    private val shellProvider: () -> IPhoneControlShell? = { null },
    private val virtualDisplayReadyProvider: () -> Boolean = { shellProvider() != null },
    private val foregroundModeProvider: () -> Boolean = { false },
    private val virtualDisplayIdProvider: () -> Int? = { virtualDisplay?.displayId?.value },
    private val globalActionPerformer: ((Int) -> Boolean)? = null,
    private val globalActionDelayMs: Long = ACTION_SETTLE_MS,
) : ScreenPort {

    private val nodeCache = ConcurrentHashMap<String, List<CollectedNode>>()

    @Volatile
    private var activeDisplayId: Int = Display.DEFAULT_DISPLAY

    @Volatile
    private var explicitMainDisplayMode: Boolean = false

    private val _activeOnVirtualDisplay = MutableStateFlow(false)
    val activeOnVirtualDisplay: StateFlow<Boolean> = _activeOnVirtualDisplay.asStateFlow()

    private fun requireA11y(): PhoneControlAccessibilityService =
        serviceProvider() ?: throw PhoneControlException("accessibility_offline", "Accessibility service is not connected")

    private fun updateActiveDisplay(displayId: Int) {
        activeDisplayId = displayId
        val vdId = virtualDisplayIdProvider()
        _activeOnVirtualDisplay.value = vdId != null && displayId == vdId && vdId > Display.DEFAULT_DISPLAY
    }

    override fun syncActiveDisplay(displayId: Int) {
        explicitMainDisplayMode = displayId == Display.DEFAULT_DISPLAY
        updateActiveDisplay(displayId)
    }

    override fun isActuallyUsingVirtualDisplay(): Boolean = isOnVirtualDisplay()

    private fun isOnVirtualDisplay(): Boolean {
        val vdId = virtualDisplayIdProvider() ?: return false
        return activeDisplayId == vdId && vdId > Display.DEFAULT_DISPLAY
    }

    private fun performGlobalAction(action: Int): Boolean =
        globalActionPerformer?.invoke(action) ?: requireA11y().performControlGlobalAction(action)

    /** Home and Recents would act on the person's own screen while a task runs, or can run, off screen. */
    internal fun shouldGuardMainDisplayGlobalAction(): Boolean {
        if (isOnVirtualDisplay()) return true
        if (explicitMainDisplayMode || foregroundModeProvider()) return false
        return virtualDisplayReadyProvider()
    }

    override suspend fun captureSnapshot(
        includeScreenshot: Boolean,
        screenshotMaxEdge: Int,
        screenshotQuality: Int,
    ): ScreenSnapshot = withContext(Dispatchers.IO) {
        val a11y = requireA11y()
        var targetDisplay: Int
        var usingVirtual: Boolean
        var width: Int
        var height: Int
        var collected: CollectedScreen
        var topPkg: String?
        var vdTopPkg: String?
        var attempt = 0
        while (true) {
            val vd = virtualDisplay
            val virtualId = vd?.displayId?.value
            vdTopPkg = if (virtualId != null) vd.topTaskPackage() else null
            val hasVirtualTask = virtualId != null && (vdTopPkg != null || activeDisplayId == virtualId)
            targetDisplay = if (hasVirtualTask && virtualId != null) virtualId else Display.DEFAULT_DISPLAY
            var windows = a11y.windowsOnDisplay(targetDisplay)
            usingVirtual = virtualId != null && targetDisplay == virtualId
            // Stale IME / overlay windows must not trap the read on an empty virtual display.
            if (usingVirtual && vdTopPkg == null && !ScreenTreeCollector.hasRenderableContentWindows(windows, context.packageName)) {
                targetDisplay = Display.DEFAULT_DISPLAY
                windows = a11y.windowsOnDisplay(targetDisplay)
                usingVirtual = false
            }
            updateActiveDisplay(targetDisplay)
            width = if (usingVirtual && vd != null) vd.currentWidth else context.resources.displayMetrics.widthPixels
            height = if (usingVirtual && vd != null) vd.currentHeight else context.resources.displayMetrics.heightPixels
            collected = ScreenTreeCollector.collect(
                windows = windows,
                width = width,
                height = height,
                ownPackage = context.packageName,
            )
            // Some launchers and system screens expose no interactive window list; fall back to the active root.
            if (!usingVirtual && collected.nodes.isEmpty()) {
                val activeRoot = runCatching { a11y.rootInActiveWindow }.getOrNull()
                if (activeRoot != null) {
                    val fromRoot = ScreenTreeCollector.collectFromRootNode(activeRoot, width, height, collected.imeVisible)
                    if (fromRoot.nodes.isNotEmpty() || fromRoot.topPackage != null) {
                        collected = fromRoot
                    }
                }
            }
            topPkg = collected.topPackage
                ?: if (usingVirtual) {
                    vdTopPkg ?: virtualDisplay?.topTaskPackage()
                } else {
                    runCatching { a11y.rootInActiveWindow?.packageName?.toString() }.getOrNull()
                        ?: runCatching { shellProvider()?.topTaskPackage(Display.DEFAULT_DISPLAY) }.getOrNull()
                }
            // A screen in transition can briefly report nothing: retry a couple of times before answering empty.
            if (collected.nodes.isNotEmpty() || !topPkg.isNullOrBlank() || attempt >= EMPTY_TREE_RETRY_COUNT) break
            attempt++
            delay(EMPTY_TREE_RETRY_DELAY_MS)
        }

        val snapshotId = "snap_${UUID.randomUUID().toString().take(8)}"
        nodeCache.clear()
        val _ = nodeCache.put(snapshotId, collected.nodes)

        val capture = if (includeScreenshot) {
            captureVisual(a11y, targetDisplay, usingVirtual, screenshotMaxEdge, screenshotQuality)
        } else {
            ScreenshotCaptureResult()
        }

        ScreenSnapshot(
            snapshotId = snapshotId,
            displayId = targetDisplay,
            width = width,
            height = height,
            topPackage = topPkg,
            elements = collected.nodes.map { it.element },
            visibleTexts = collected.visibleTexts,
            hasPasswordField = collected.hasPasswordField,
            uiHash = collected.uiHash,
            imeVisible = collected.imeVisible,
            windowDiagnostics = collected.diagnostics,
            screenshot = capture.payload,
            screenshotOmittedReason = capture.omittedReason,
            usingVirtualDisplay = usingVirtual,
        )
    }

    private suspend fun captureVisual(
        a11y: PhoneControlAccessibilityService,
        displayId: Int,
        usingVirtual: Boolean,
        maxEdge: Int,
        quality: Int,
    ): ScreenshotCaptureResult {
        val vd = virtualDisplay
        if (usingVirtual && vd != null) {
            vd.latestFrameJpeg(maxEdge = maxEdge, quality = quality)?.let { return it }
            // The first frame of a fresh virtual display can lag a little; never fall back to the person's screen.
            delay(150L)
            vd.latestFrameJpeg(maxEdge = maxEdge, quality = quality)?.let { return it }
            return ScreenshotCaptureResult(omittedReason = "virtual_frame_pending")
        }
        return a11y.captureScreenshotJpeg(displayId, maxEdge, quality)
    }

    override suspend fun tapRef(ref: String, snapshotId: String): ActionOutcome = withContext(Dispatchers.IO) {
        val a11y = requireA11y()
        val entry = resolveNode(ref, snapshotId) ?: return@withContext ActionOutcome.Failed("ref_expired:$ref")
        val route = tapRoute(entry, ancestorChain(entry.node))
        if (route is TapRoute.Click && route.node.performAction(AccessibilityNodeInfo.ACTION_CLICK)) {
            delay(ACTION_SETTLE_MS)
            return@withContext ActionOutcome.Ok("Clicked $ref (${entry.element.name.take(24)})")
        }
        val x = entry.element.centerX
        val y = entry.element.centerY
        val ok = dispatchTap(a11y, x, y)
        delay(ACTION_SETTLE_MS)
        if (ok) ActionOutcome.Ok("Tapped $ref at ($x,$y)") else ActionOutcome.Failed("Failed to tap $ref")
    }

    override suspend fun tapXY(x: Int, y: Int): ActionOutcome = withContext(Dispatchers.IO) {
        val ok = dispatchTap(requireA11y(), x, y)
        delay(ACTION_SETTLE_MS)
        if (ok) ActionOutcome.Ok("Tapped ($x,$y)") else ActionOutcome.Failed("Gesture cancelled")
    }

    override suspend fun doubleTapRef(ref: String, snapshotId: String): ActionOutcome = withContext(Dispatchers.IO) {
        val a11y = requireA11y()
        val entry = resolveNode(ref, snapshotId) ?: return@withContext ActionOutcome.Failed("ref_expired:$ref")
        val x = entry.element.centerX
        val y = entry.element.centerY
        val sh = if (isOnVirtualDisplay()) shellProvider() else null
        val ok = if (sh != null) {
            val vdId = activeDisplayId
            runCatching { sh.injectTap(vdId, x, y) }.getOrDefault(false) && run {
                delay(80)
                runCatching { sh.injectTap(vdId, x, y) }.getOrDefault(false)
            }
        } else if (isOnVirtualDisplay()) {
            false
        } else {
            a11y.doubleTap(activeDisplayId, x.toFloat(), y.toFloat())
        }
        delay(ACTION_SETTLE_MS)
        if (ok) ActionOutcome.Ok("Double tapped $ref") else ActionOutcome.Failed("Double tap cancelled")
    }

    override suspend fun longPressRef(ref: String, snapshotId: String): ActionOutcome = withContext(Dispatchers.IO) {
        val a11y = requireA11y()
        val entry = resolveNode(ref, snapshotId) ?: return@withContext ActionOutcome.Failed("ref_expired:$ref")
        val x = entry.element.centerX
        val y = entry.element.centerY
        val ok = if (isOnVirtualDisplay()) {
            val sh = shellProvider()
            sh != null && runCatching {
                sh.injectStroke(activeDisplayId, intArrayOf(x, x), intArrayOf(y, y), longArrayOf(0L, 650L))
            }.getOrDefault(false)
        } else {
            a11y.longPress(activeDisplayId, x.toFloat(), y.toFloat())
        }
        delay(LONG_PRESS_SETTLE_MS)
        if (ok) ActionOutcome.Ok("Long pressed $ref") else ActionOutcome.Failed("Long press cancelled")
    }

    override suspend fun swipe(x1: Int, y1: Int, x2: Int, y2: Int, durationMs: Long): ActionOutcome = withContext(Dispatchers.IO) {
        val ok = dispatchSwipe(requireA11y(), x1, y1, x2, y2, durationMs)
        delay(SCROLL_SETTLE_MS)
        if (ok) ActionOutcome.Ok("Swiped ($x1,$y1)->($x2,$y2)") else ActionOutcome.Failed("Swipe cancelled")
    }

    override suspend fun scroll(ref: String?, snapshotId: String?, down: Boolean): ActionOutcome = withContext(Dispatchers.IO) {
        val a11y = requireA11y()
        val entry = if (ref != null && snapshotId != null) resolveNode(ref, snapshotId) else null
        val scrollable = entry?.node?.let { findScrollableAncestor(it) }
        if (scrollable != null) {
            val action = if (down) AccessibilityNodeInfo.ACTION_SCROLL_FORWARD else AccessibilityNodeInfo.ACTION_SCROLL_BACKWARD
            if (scrollable.performAction(action)) {
                delay(SCROLL_SETTLE_MS)
                return@withContext ActionOutcome.Ok("Scrolled ${if (down) "down" else "up"}")
            }
        }
        val vd = virtualDisplay
        val onVirtual = isOnVirtualDisplay() && vd != null
        val w = if (onVirtual && vd != null) vd.currentWidth else context.resources.displayMetrics.widthPixels
        val h = if (onVirtual && vd != null) vd.currentHeight else context.resources.displayMetrics.heightPixels
        val upper = (h * 0.28f).roundToInt()
        val lower = (h * 0.72f).roundToInt()
        val (y1, y2) = if (down) lower to upper else upper to lower
        val ok = dispatchSwipe(a11y, w / 2, y1, w / 2, y2, 360L)
        delay(SCROLL_SETTLE_MS)
        if (ok) ActionOutcome.Ok("Swiped to scroll ${if (down) "down" else "up"}") else ActionOutcome.Failed("Scroll failed")
    }

    override suspend fun inputText(
        ref: String?,
        snapshotId: String?,
        text: String,
        clearFirst: Boolean,
    ): ActionOutcome = withContext(Dispatchers.IO) {
        val a11y = requireA11y()
        val node = resolveEditableNode(ref, snapshotId)
            ?: return@withContext ActionOutcome.Failed("No editable field found")
        val ok = a11y.setNodeText(node, text, clearFirst)
        delay(TEXT_SETTLE_MS)
        if (ok) ActionOutcome.Ok("Entered text (${text.length} chars)") else ActionOutcome.Failed("Failed to set text on target field")
    }

    override suspend fun fillVerificationCode(
        ref: String?,
        snapshotId: String?,
        otpId: String?,
        appHint: String?,
        sinceMs: Long,
        clearFirst: Boolean,
    ): ActionOutcome = withContext(Dispatchers.IO) {
        val a11y = requireA11y()
        val node = resolveEditableNode(ref, snapshotId)
            ?: return@withContext ActionOutcome.Failed("No editable field found for verification code")
        fillOtpThenConsume(notifications, otpId = otpId, appHint = appHint, sinceMs = sinceMs) { code ->
            val ok = a11y.setNodeText(node, code, clearFirst)
            delay(TEXT_SETTLE_MS)
            ok
        }
    }

    override suspend fun pressBack(): ActionOutcome = withContext(Dispatchers.IO) {
        val ok = if (isOnVirtualDisplay()) {
            val sh = shellProvider()
            sh != null && runCatching { sh.injectKey(activeDisplayId, KeyEvent.KEYCODE_BACK) }.getOrDefault(false)
        } else {
            performGlobalAction(AccessibilityService.GLOBAL_ACTION_BACK)
        }
        delay(ACTION_SETTLE_MS)
        if (ok) ActionOutcome.Ok("Pressed Back") else ActionOutcome.Failed("Back action failed")
    }

    override suspend fun pressHome(): ActionOutcome =
        guardedGlobalAction(AccessibilityService.GLOBAL_ACTION_HOME, "Home", "Pressed Home", "Home action failed")

    override suspend fun pressRecents(): ActionOutcome =
        guardedGlobalAction(AccessibilityService.GLOBAL_ACTION_RECENTS, "Recents", "Opened Recents", "Recents action failed")

    private suspend fun guardedGlobalAction(action: Int, what: String, done: String, failed: String): ActionOutcome =
        withContext(Dispatchers.IO) {
            if (shouldGuardMainDisplayGlobalAction()) {
                val screen = if (what == "Home") "main Home screen" else "main Recents"
                return@withContext ActionOutcome.Ok(
                    "Background virtual display mode keeps $screen untouched; call launch_app directly to open an app.",
                    uiChanged = false,
                )
            }
            val ok = performGlobalAction(action)
            if (globalActionDelayMs > 0L) delay(globalActionDelayMs)
            if (ok) ActionOutcome.Ok(done) else ActionOutcome.Failed(failed)
        }

    override suspend fun launchApp(packageOrName: String, preferVirtualDisplay: Boolean): ActionOutcome = withContext(Dispatchers.IO) {
        val query = packageOrName.trim()
        if (query.isEmpty()) {
            return@withContext ActionOutcome.Failed("launch_app requires params.app")
        }
        if (query.contains("://")) {
            return@withContext ActionOutcome.Failed("URI scheme deep links are forbidden; launch apps by package or app name only")
        }
        val pm = context.packageManager
        val resolvedPkg = if (pm.getLaunchIntentForPackage(query) != null) {
            query
        } else {
            listLaunchableApps().firstOrNull {
                it.label.equals(query, ignoreCase = true) ||
                    it.label.contains(query, ignoreCase = true) ||
                    it.packageName.equals(query, ignoreCase = true)
            }?.packageName
        } ?: return@withContext ActionOutcome.Failed("App not found: $query")
        var launchedVirtual = false
        var fallbackNote = ""
        val shell = shellProvider()
        val vd = virtualDisplay
        if (preferVirtualDisplay && shell != null && vd != null) {
            val vdId = vd.ensureCreated()
            if (vdId != null) {
                when (val code = runCatching { shell.startApp(vdId, resolvedPkg) }.getOrDefault(PhoneControlShellService.START_ERROR)) {
                    PhoneControlShellService.START_OK -> {
                        explicitMainDisplayMode = false
                        updateActiveDisplay(vdId)
                        launchedVirtual = true
                        // Give the virtual display a moment to show its first window or frame.
                        val a11y = serviceProvider()
                        for (i in 0 until 6) {
                            delay(200)
                            if (vd.previewFrames.value != null || (a11y != null && a11y.windowsOnDisplay(vdId).isNotEmpty())) break
                        }
                    }
                    PhoneControlShellService.START_IN_USE_ON_MAIN -> fallbackNote = ", fallback=in_use_on_main"
                    else -> fallbackNote = ", fallback=shell_start_code_$code"
                }
            }
        }
        if (!launchedVirtual) {
            val intent = pm.getLaunchIntentForPackage(resolvedPkg)
                ?: return@withContext ActionOutcome.Failed("App has no launcher activity: $resolvedPkg")
            val _ = intent.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
            runCatching { context.startActivity(intent) }.exceptionOrNull()?.let {
                return@withContext ActionOutcome.Failed("Launch failed: ${it.message}")
            }
            explicitMainDisplayMode = true
            updateActiveDisplay(Display.DEFAULT_DISPLAY)
            delay(LAUNCH_SETTLE_MS)
        }
        ActionOutcome.Ok("Launched $resolvedPkg (virtual=$launchedVirtual$fallbackNote)")
    }

    override suspend fun listLaunchableApps(): List<LaunchableApp> = withContext(Dispatchers.IO) {
        val pm = context.packageManager
        val intent = Intent(Intent.ACTION_MAIN).addCategory(Intent.CATEGORY_LAUNCHER)
        pm.queryIntentActivities(intent, 0)
            .map { info ->
                LaunchableApp(
                    packageName = info.activityInfo.packageName,
                    label = info.loadLabel(pm)?.toString()?.trim().orEmpty().ifBlank { info.activityInfo.packageName },
                )
            }
            .distinctBy { it.packageName }
            .sortedBy { it.label.lowercase() }
    }

    override suspend fun findLatestOtp(
        windowMs: Long,
        sinceMs: Long,
        appHint: String?,
        otpId: String?,
    ): ExtractedOtp? = notifications.findLatestOtp(windowMs = windowMs, sinceMs = sinceMs, appHint = appHint, otpId = otpId)

    override suspend fun consumeOtp(
        windowMs: Long,
        sinceMs: Long,
        appHint: String?,
        otpId: String?,
        consume: Boolean,
    ): ExtractedOtp? = notifications.consumeOtp(
        windowMs = windowMs,
        sinceMs = sinceMs,
        appHint = appHint,
        otpId = otpId,
        consume = consume,
    )

    override suspend fun waitMs(ms: Long) {
        delay(ms)
    }

    override fun clearCaches() {
        nodeCache.clear()
        explicitMainDisplayMode = false
        updateActiveDisplay(Display.DEFAULT_DISPLAY)
    }

    override fun releaseVirtualDisplay() {
        virtualDisplay?.release()
        explicitMainDisplayMode = false
        updateActiveDisplay(Display.DEFAULT_DISPLAY)
    }

    /** A tap on the display the task runs on: injected by the shell on the virtual display, a gesture otherwise. */
    private suspend fun dispatchTap(a11y: PhoneControlAccessibilityService, x: Int, y: Int): Boolean {
        if (isOnVirtualDisplay()) {
            val sh = shellProvider()
            if (sh != null) return runCatching { sh.injectTap(activeDisplayId, x, y) }.getOrDefault(false)
        }
        return a11y.tap(activeDisplayId, x.toFloat(), y.toFloat())
    }

    private suspend fun dispatchSwipe(
        a11y: PhoneControlAccessibilityService,
        x1: Int,
        y1: Int,
        x2: Int,
        y2: Int,
        durationMs: Long,
    ): Boolean {
        if (isOnVirtualDisplay()) {
            val sh = shellProvider()
            if (sh != null) {
                val dur = durationMs.coerceIn(80L, 2_000L)
                val steps = 10
                val xs = IntArray(steps + 1) { i -> x1 + ((x2 - x1) * i) / steps }
                val ys = IntArray(steps + 1) { i -> y1 + ((y2 - y1) * i) / steps }
                val times = LongArray(steps + 1) { i -> (dur * i) / steps }
                return runCatching { sh.injectStroke(activeDisplayId, xs, ys, times) }.getOrDefault(false)
            }
        }
        return a11y.swipe(activeDisplayId, x1.toFloat(), y1.toFloat(), x2.toFloat(), y2.toFloat(), durationMs)
    }

    private fun nodesFor(snapshotId: String?): List<CollectedNode>? =
        snapshotId?.let { nodeCache[it] } ?: nodeCache.values.firstOrNull()

    private fun resolveNode(ref: String, snapshotId: String): CollectedNode? =
        nodesFor(snapshotId)?.let { findNodeByRef(it, ref) }

    private fun resolveEditableNode(ref: String?, snapshotId: String?): AccessibilityNodeInfo? =
        editableTarget(nodesFor(snapshotId), ref, isEditable = { it.isEditable }, editableDescendant = ::findEditableDescendant)

    private fun findEditableDescendant(root: AccessibilityNodeInfo): AccessibilityNodeInfo? {
        val queue = ArrayDeque<AccessibilityNodeInfo>()
        queue.add(root)
        var visited = 0
        while (queue.isNotEmpty() && visited++ < 32) {
            val cur = queue.removeFirst()
            if (cur.isEditable) return cur
            for (i in 0 until cur.childCount) {
                cur.getChild(i)?.let { queue.add(it) }
            }
        }
        return null
    }

    /** [node] and its ancestors, nearest first, as far up as a page's DOM can nest inside its WebView. */
    private fun ancestorChain(node: AccessibilityNodeInfo): List<AccessibilityNodeInfo> = buildList {
        var cur: AccessibilityNodeInfo? = node
        while (cur != null && size < MAX_ANCESTOR_DEPTH) {
            val _ = add(cur)
            cur = cur.parent
        }
    }

    private fun findScrollableAncestor(node: AccessibilityNodeInfo): AccessibilityNodeInfo? =
        findAncestor(node) { it.isScrollable }

    private inline fun findAncestor(node: AccessibilityNodeInfo, predicate: (AccessibilityNodeInfo) -> Boolean): AccessibilityNodeInfo? {
        var cur: AccessibilityNodeInfo? = node
        var depth = 0
        while (cur != null && depth++ < 8) {
            if (predicate(cur)) return cur
            cur = cur.parent
        }
        return null
    }

    private companion object {
        const val MAX_ANCESTOR_DEPTH = 64
        const val EMPTY_TREE_RETRY_COUNT = 2
        const val EMPTY_TREE_RETRY_DELAY_MS = 350L
        const val ACTION_SETTLE_MS = 220L
        const val LONG_PRESS_SETTLE_MS = 250L
        const val SCROLL_SETTLE_MS = 260L
        const val TEXT_SETTLE_MS = 180L
        const val LAUNCH_SETTLE_MS = 700L
    }
}

/** How `tap` with a ref reaches its element: an accessibility click on a node, or a tap gesture on the screen. */
internal sealed interface TapRoute {
    data class Click(val node: AccessibilityNodeInfo) : TapRoute

    data class Gesture(val x: Int, val y: Int) : TapRoute
}

/**
 * How `tap` reaches [entry], given its [chain] of nodes (itself first, then its ancestors). An element of a web page
 * (any node under an `android.webkit.WebView`, which is how Chrome and app WebViews expose page content) gets a tap
 * gesture at the center of its visible part: Chrome answers `ACTION_CLICK` on a page element from a service like this
 * one with success but dispatches no DOM event (no click, focus or pointer event), so the page never reacts, while a
 * real tap does. Anywhere else the nearest clickable node within eight levels gets `ACTION_CLICK`, and an element
 * without one gets the gesture.
 */
internal fun tapRoute(
    entry: CollectedNode,
    chain: List<AccessibilityNodeInfo>,
    className: (AccessibilityNodeInfo) -> CharSequence? = { it.className },
    isClickable: (AccessibilityNodeInfo) -> Boolean = { it.isClickable },
): TapRoute {
    val gesture = TapRoute.Gesture(entry.element.centerX, entry.element.centerY)
    if (chain.any { className(it)?.toString() == WEB_VIEW_CLASS }) return gesture
    val clickable = chain.take(CLICKABLE_ANCESTOR_DEPTH).firstOrNull(isClickable) ?: return gesture
    return TapRoute.Click(clickable)
}

private const val WEB_VIEW_CLASS = "android.webkit.WebView"
private const val CLICKABLE_ANCESTOR_DEPTH = 8

/**
 * Fills the newest matching verification code through [setText] and marks it consumed only once the fill succeeded:
 * segmented or custom code boxes often reject `ACTION_SET_TEXT`, and the code must stay available for a retry then.
 * Duplicate in-flight retries are already folded by [PhoneControlCallGate].
 */
internal suspend fun fillOtpThenConsume(
    notifications: NotificationBuffer,
    otpId: String?,
    appHint: String?,
    sinceMs: Long,
    setText: suspend (code: String) -> Boolean,
): ActionOutcome {
    val otp = notifications.findLatestOtp(sinceMs = sinceMs, appHint = appHint, otpId = otpId)
        ?: return ActionOutcome.Failed("No unconsumed verification code found in notifications")
    if (!setText(otp.code)) {
        return ActionOutcome.Failed("Failed to fill verification code into target field")
    }
    val _ = notifications.markConsumed(otp.otpId)
    return ActionOutcome.Ok("Filled verification code from ${otp.senderOrTitle} (${otp.packageName})")
}

/** The cached element [ref] names: an exact match first, then one that differs only by the leading "@" or by case. */
internal fun findNodeByRef(nodes: List<CollectedNode>, ref: String): CollectedNode? {
    val trimmed = ref.trim()
    if (trimmed.isEmpty()) return null
    val bare = trimmed.removePrefix("@")
    return nodes.firstOrNull { it.element.ref == trimmed }
        ?: nodes.firstOrNull { it.element.ref.removePrefix("@").equals(bare, ignoreCase = true) }
}

/**
 * The field `input_text` and `fill_verification_code` write into (#29602). A [ref] the caller names is the only
 * candidate: when it does not resolve, or neither it nor an editable descendant can take text, the answer is null and
 * nothing is written, rather than the text (a verification code) going into another field on screen, such as a browser's
 * address bar. Only a call without a ref falls back to the focused editable field, then the first editable one.
 */
internal fun editableTarget(
    nodes: List<CollectedNode>?,
    ref: String?,
    isEditable: (AccessibilityNodeInfo) -> Boolean,
    editableDescendant: (AccessibilityNodeInfo) -> AccessibilityNodeInfo?,
): AccessibilityNodeInfo? {
    if (!ref.isNullOrBlank()) {
        val named = nodes?.let { findNodeByRef(it, ref) }?.node ?: return null
        return if (isEditable(named)) named else editableDescendant(named)
    }
    return nodes?.firstOrNull { it.element.editable && it.element.focused }?.node
        ?: nodes?.firstOrNull { it.element.editable }?.node
}
