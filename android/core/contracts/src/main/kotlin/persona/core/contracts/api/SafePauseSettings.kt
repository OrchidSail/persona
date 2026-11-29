package persona.core.contracts.api

import kotlinx.coroutines.flow.StateFlow

/** Snapshot of Persona's banking/privacy safe-pause state and its two accessibility services. */
data class SafePauseStatus(
    val paused: Boolean = false,
    val pausedAtMillis: Long = 0L,
    val phoneControlAccessibilityEnabled: Boolean = false,
    val capsuleKeeperAccessibilityEnabled: Boolean = false,
) {
    val anyAccessibilityEnabled: Boolean
        get() = phoneControlAccessibilityEnabled || capsuleKeeperAccessibilityEnabled
}

/**
 * Compliant one-tap banking/privacy safe pause: disables Persona's own accessibility services via
 * official AccessibilityService.disableSelf(), hides active overlays, and suppresses auto-recovery
 * until the user manually restores accessibility in system settings.
 */
interface SafePauseController {
    val status: StateFlow<SafePauseStatus>
    fun refresh(): SafePauseStatus
    fun pause(): SafePauseStatus
    fun clearPauseState(): SafePauseStatus
    fun resumeAndOpenAccessibilitySettings(): SafePauseStatus
}
