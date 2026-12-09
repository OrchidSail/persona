package persona.platform.phonetools.control

import android.Manifest
import android.content.Context
import android.content.pm.PackageManager
import android.provider.Settings
import androidx.core.content.ContextCompat
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.delay
import kotlinx.coroutines.withTimeoutOrNull
import persona.core.contracts.api.WirelessAdbPauseOutcome
import persona.platform.phonetools.control.shell.DeveloperSettingsHelper
import persona.platform.phonetools.control.shell.PrivilegedBackendKind
import persona.platform.phonetools.control.shell.PrivilegedShellRegistry
import java.io.IOException

/**
 * Compliant one-way wireless debugging disabler for Banking Safe Pause.
 *
 * Strictly disable-only (never re-enables wireless debugging) using a 3-tier fallback strategy
 * bounded by a short hard timeout (<= 3s) so safe pause never blocks the main thread or delays
 * accessibility self-disable:
 * 1. Read `Settings.Global.adb_wifi_enabled`; if already 0, return [WirelessAdbPauseOutcome.AlreadyOff].
 * 2. Path A: If `WRITE_SECURE_SETTINGS` is granted, write `adb_wifi_enabled = 0` and verify readback.
 * 3. Path B: If paired/authorized local loopback ADB (`builtin_loopback_tcp_adb`) is available, run
 *    `settings put global adb_wifi_enabled 0` with <= 3s hard timeout; treat EOF/disconnect + readback
 *    `adb_wifi_enabled == 0` as success (since disabling wireless ADB tears down the ADB socket itself).
 * 4. Path C: Degrade safely to [WirelessAdbPauseOutcome.ManualRequired].
 */
class WirelessAdbDisabler internal constructor(
    private val readAdbWifiEnabled: () -> Int,
    private val hasWriteSecureSettings: () -> Boolean,
    private val writeAdbWifiDisabled: () -> Boolean,
    private val isLoopbackAdbAvailable: () -> Boolean,
    private val runLoopbackDisableCommand: suspend () -> Unit,
    private val timeoutMs: Long = DEFAULT_TIMEOUT_MS,
    private val verifyRetries: Int = DEFAULT_VERIFY_RETRIES,
    private val verifyDelayMs: Long = DEFAULT_VERIFY_DELAY_MS,
) {
    suspend fun disableIfEnabled(): WirelessAdbPauseOutcome {
        if (safeReadAdbWifiEnabled() == 0) {
            return WirelessAdbPauseOutcome.AlreadyOff
        }

        // Path A: Standard WRITE_SECURE_SETTINGS direct write + readback verification.
        if (runCatching { hasWriteSecureSettings() }.getOrDefault(false)) {
            val wrote = runCatching { writeAdbWifiDisabled() }.getOrDefault(false)
            if (wrote && safeReadAdbWifiEnabled() == 0) {
                return WirelessAdbPauseOutcome.DisabledViaSecureSettings
            }
        }

        // Path B: Already-paired local loopback ADB fallback with hard timeout and self-disconnect tolerance.
        if (runCatching { isLoopbackAdbAvailable() }.getOrDefault(false)) {
            val completedWithinBudget = withTimeoutOrNull(timeoutMs) {
                try {
                    runLoopbackDisableCommand()
                } catch (ce: CancellationException) {
                    throw ce
                } catch (_: IOException) {
                    // Expected when `settings put global adb_wifi_enabled 0` tears down adbd mid-stream.
                } catch (_: Throwable) {
                    // Still verify readback below in case the setting flipped right before disconnect.
                }
                awaitDisabledReadback()
            }
            if (completedWithinBudget == true || safeReadAdbWifiEnabled() == 0) {
                return WirelessAdbPauseOutcome.DisabledViaLoopbackAdb
            }
        }

        // Path C: Safe degradation; accessibility & overlays remain 100% paused.
        return WirelessAdbPauseOutcome.ManualRequired
    }

    private suspend fun awaitDisabledReadback(): Boolean {
        if (safeReadAdbWifiEnabled() == 0) return true
        repeat(verifyRetries) {
            if (verifyDelayMs > 0L) delay(verifyDelayMs)
            if (safeReadAdbWifiEnabled() == 0) return true
        }
        return false
    }

    private fun safeReadAdbWifiEnabled(): Int =
        runCatching { readAdbWifiEnabled() }.getOrDefault(0)

    companion object {
        internal const val DISABLE_COMMAND = "settings put global ${DeveloperSettingsHelper.ADB_WIFI_ENABLED} 0"
        internal const val DEFAULT_TIMEOUT_MS = 2_800L
        internal const val DEFAULT_VERIFY_RETRIES = 3
        internal const val DEFAULT_VERIFY_DELAY_MS = 100L
        private const val CONNECT_TIMEOUT_MS = 800
        private const val HANDSHAKE_TIMEOUT_MS = 1_000
        private const val STREAM_TIMEOUT_MS = 1_200

        fun create(context: Context): WirelessAdbDisabler {
            val app = context.applicationContext
            return WirelessAdbDisabler(
                readAdbWifiEnabled = {
                    Settings.Global.getInt(app.contentResolver, DeveloperSettingsHelper.ADB_WIFI_ENABLED, 0)
                },
                hasWriteSecureSettings = {
                    ContextCompat.checkSelfPermission(app, Manifest.permission.WRITE_SECURE_SETTINGS) ==
                        PackageManager.PERMISSION_GRANTED
                },
                writeAdbWifiDisabled = {
                    Settings.Global.putInt(app.contentResolver, DeveloperSettingsHelper.ADB_WIFI_ENABLED, 0)
                },
                isLoopbackAdbAvailable = {
                    val mgr = PrivilegedShellRegistry.get(app)
                    mgr.isLoopbackTcpAuthorized ||
                        mgr.isWirelessPaired ||
                        mgr.currentBackend() == PrivilegedBackendKind.BuiltinLoopbackTcpAdb ||
                        mgr.currentBackend() == PrivilegedBackendKind.BuiltinWirelessAdb
                },
                runLoopbackDisableCommand = {
                    val _ = LocalAdb.run(
                        context = app,
                        destination = "shell:$DISABLE_COMMAND",
                        connectTimeoutMs = CONNECT_TIMEOUT_MS,
                        handshakeTimeoutMs = HANDSHAKE_TIMEOUT_MS,
                        streamTimeoutMs = STREAM_TIMEOUT_MS,
                    )
                },
            )
        }
    }
}
