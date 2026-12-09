package persona.platform.phonetools.control

import android.Manifest
import android.content.Context
import android.content.pm.PackageManager
import kotlinx.coroutines.delay
import persona.core.contracts.api.SafePauseGrantState
import persona.core.contracts.api.TcpAdbRestoreOutcome

/**
 * Grants Persona WRITE_SECURE_SETTINGS once, through the phone's own adbd (`pm grant`), the same way a computer would
 * with `adb shell pm grant`. The grant survives app updates; only uninstalling or `pm revoke` removes it.
 */
class WriteSecureSettingsGrant internal constructor(
    private val granted: () -> Boolean,
    private val runShell: suspend (command: String, approvalTimeoutMs: Int, onAwaitingApproval: () -> Unit) -> LocalAdbResult,
    private val packageName: String,
) {
    /** Returns [SafePauseGrantState.Idle] when the permission is held afterwards, otherwise why not. */
    suspend fun grant(approvalTimeoutMs: Int, onAwaitingApproval: () -> Unit = {}): SafePauseGrantState {
        if (granted()) return SafePauseGrantState.Idle
        val result = runShell("pm grant $packageName ${Manifest.permission.WRITE_SECURE_SETTINGS}", approvalTimeoutMs, onAwaitingApproval)
        return when {
            granted() -> SafePauseGrantState.Idle
            result is LocalAdbResult.NotApproved -> SafePauseGrantState.FailedNotApproved
            result is LocalAdbResult.NoLocalAdb -> SafePauseGrantState.FailedNoLocalAdb
            else -> SafePauseGrantState.FailedNotGranted
        }
    }

    companion object {
        /** Persona's key is already approved by adbd, so a grant now shows no prompt. */
        fun approvedBefore(context: Context): Boolean = LocalAdb.approvedBefore(context)

        fun create(context: Context): WriteSecureSettingsGrant {
            val app = context.applicationContext
            return WriteSecureSettingsGrant(
                granted = {
                    app.checkSelfPermission(Manifest.permission.WRITE_SECURE_SETTINGS) == PackageManager.PERMISSION_GRANTED
                },
                runShell = { command, approvalTimeoutMs, onAwaiting ->
                    LocalAdb.run(
                        context = app,
                        destination = "shell:$command",
                        authApprovalTimeoutMs = approvalTimeoutMs,
                        onAwaitingApproval = onAwaiting,
                    )
                },
                packageName = app.packageName,
            )
        }
    }
}

/**
 * Brings back ADB over TCP (`adb tcpip <port>`, how a computer such as the hub reaches this phone) after a restore
 * turned USB debugging back on. adbd normally listens on the same port again by itself, since the port setting lasts
 * until the phone restarts; when it does not, Persona asks adbd for it through paired wireless debugging.
 */
class TcpAdbRestorer internal constructor(
    private val isListening: (Int) -> Boolean,
    private val requestTcpip: suspend (Int) -> Boolean,
    private val attempts: Int = DEFAULT_ATTEMPTS,
    private val pollMs: Long = DEFAULT_POLL_MS,
) {
    suspend fun restore(port: Int): TcpAdbRestoreOutcome {
        if (port !in 1..65535) return TcpAdbRestoreOutcome.NotNeeded
        if (awaitListening(port)) return TcpAdbRestoreOutcome.Restored
        if (runCatching { requestTcpip(port) }.getOrDefault(false) && awaitListening(port)) {
            return TcpAdbRestoreOutcome.Restored
        }
        return TcpAdbRestoreOutcome.ManualRequired
    }

    private suspend fun awaitListening(port: Int): Boolean {
        repeat(attempts) { attempt ->
            if (runCatching { isListening(port) }.getOrDefault(false)) return true
            if (attempt < attempts - 1 && pollMs > 0) delay(pollMs)
        }
        return false
    }

    companion object {
        internal const val DEFAULT_ATTEMPTS = 20
        internal const val DEFAULT_POLL_MS = 500L

        /** The TCP port adbd listens on for a computer right now, or 0. Opens a socket: never on the main thread. */
        fun listeningPort(): Int = LocalAdb.listeningTcpPort()

        fun create(context: Context): TcpAdbRestorer {
            val app = context.applicationContext
            return TcpAdbRestorer(
                isListening = LocalAdb::isListening,
                requestTcpip = { port -> LocalAdb.run(app, "tcpip:$port", streamTimeoutMs = 3_000) is LocalAdbResult.Ran },
            )
        }
    }
}
