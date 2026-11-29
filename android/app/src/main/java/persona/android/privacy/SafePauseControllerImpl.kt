package persona.android.privacy

import android.app.Application
import android.content.Context
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import persona.android.capsule.CapsuleKeeper
import persona.android.capsule.CapsuleKeeperReminder
import persona.android.capsule.CapsuleRuntime
import persona.core.contracts.api.SafePauseController
import persona.core.contracts.api.SafePauseStatus
import persona.platform.phonetools.control.PhoneControlAccessibilityService
import persona.platform.phonetools.control.PhoneControlGateState
import persona.platform.phonetools.control.PrivacySafePauseStore
import persona.platform.shortcuts.SafePauseTileService
import javax.inject.Inject
import javax.inject.Singleton

/**
 * Unified Banking Safe Pause controller:
 * 1. Persists `paused` in [PrivacySafePauseStore] so CapsuleKeeper auto-recovery and overlays
 *    are strictly suppressed across cold starts and updates.
 * 2. Calls official `AccessibilityService.disableSelf()` on both Persona accessibility services
 *    ([PhoneControlAccessibilityService] and [CapsuleKeeperService]).
 * 3. Immediately hides active floating capsule and remote-control task overlays.
 * 4. Requests Quick Settings tile redraw ([SafePauseTileService.refresh]).
 * 5. Resumes by clearing the pause flag and opening Android's standard
 *    `Settings.ACTION_ACCESSIBILITY_SETTINGS` for manual user re-enablement.
 */
@Singleton
class SafePauseControllerImpl internal constructor(
    private val context: Context,
    private val disablePhoneControl: () -> Boolean,
    private val disableCapsuleKeeper: () -> Boolean,
    private val hideCapsule: () -> Unit,
    private val hideTaskOverlay: () -> Unit,
    private val clearKeeperReminder: (Context) -> Unit,
    private val refreshTile: (Context) -> Unit,
    private val openAccessibilitySettings: (Context) -> Unit,
    private val checkPhoneControlEnabled: (Context) -> Boolean,
    private val checkCapsuleKeeperEnabled: (Context) -> Boolean,
    private val clock: () -> Long,
) : SafePauseController {

    @Inject
    constructor(
        application: Application,
        capsuleRuntime: CapsuleRuntime,
    ) : this(
        context = application,
        disablePhoneControl = { PhoneControlAccessibilityService.requestDisableSelf() },
        disableCapsuleKeeper = { CapsuleKeeper.requestDisableSelf() },
        hideCapsule = { capsuleRuntime.hideForSafePause() },
        hideTaskOverlay = { PhoneControlGateState.hideActiveOverlay() },
        clearKeeperReminder = { CapsuleKeeperReminder.clear(it) },
        refreshTile = { SafePauseTileService.refresh(it) },
        openAccessibilitySettings = { ctx ->
            val _ = runCatching { ctx.startActivity(PrivacySafePauseStore.accessibilitySettingsIntent()) }
        },
        checkPhoneControlEnabled = { PhoneControlAccessibilityService.isEnabled(it) },
        checkCapsuleKeeperEnabled = { CapsuleKeeper.enabled(it) },
        clock = { System.currentTimeMillis() },
    )

    private val _status = MutableStateFlow(readStatus())
    override val status: StateFlow<SafePauseStatus> = _status.asStateFlow()

    private val storeListener: () -> Unit = {
        _status.value = readStatus()
        refreshTile(context)
    }

    init {
        PrivacySafePauseStore.initialize(context)
        _status.value = readStatus()
        PrivacySafePauseStore.registerListener(storeListener)
    }

    override fun refresh(): SafePauseStatus {
        val current = readStatus()
        _status.value = current
        return current
    }

    override fun pause(): SafePauseStatus {
        val now = clock()
        PrivacySafePauseStore.setPaused(context, paused = true, nowMillis = now)
        val _ = runCatching { disablePhoneControl() }
        val _ = runCatching { disableCapsuleKeeper() }
        val _ = runCatching { hideCapsule() }
        val _ = runCatching { hideTaskOverlay() }
        val _ = runCatching { clearKeeperReminder(context) }
        val pausedSnapshot = SafePauseStatus(
            paused = true,
            pausedAtMillis = now,
            phoneControlAccessibilityEnabled = false,
            capsuleKeeperAccessibilityEnabled = false,
        )
        _status.value = pausedSnapshot
        refreshTile(context)
        return pausedSnapshot
    }

    override fun clearPauseState(): SafePauseStatus {
        PrivacySafePauseStore.setPaused(context, paused = false, nowMillis = 0L)
        val current = readStatus()
        _status.value = current
        refreshTile(context)
        return current
    }

    override fun resumeAndOpenAccessibilitySettings(): SafePauseStatus {
        val current = clearPauseState()
        openAccessibilitySettings(context)
        return current
    }

    internal fun disposeForTest() {
        PrivacySafePauseStore.unregisterListener(storeListener)
    }

    private fun readStatus(): SafePauseStatus {
        val paused = PrivacySafePauseStore.isPaused(context)
        val pausedAt = PrivacySafePauseStore.pausedAtMillis(context)
        return SafePauseStatus(
            paused = paused,
            pausedAtMillis = pausedAt,
            phoneControlAccessibilityEnabled = runCatching { checkPhoneControlEnabled(context) }.getOrDefault(false),
            capsuleKeeperAccessibilityEnabled = runCatching { checkCapsuleKeeperEnabled(context) }.getOrDefault(false),
        )
    }
}
