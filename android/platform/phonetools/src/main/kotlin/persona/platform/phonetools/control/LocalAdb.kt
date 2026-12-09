package persona.platform.phonetools.control

import android.annotation.SuppressLint
import android.content.Context
import android.util.Log
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import persona.platform.phonetools.control.adb.AdbAuth
import persona.platform.phonetools.control.adb.AdbConnectPort
import persona.platform.phonetools.control.adb.AdbConnection
import persona.platform.phonetools.control.adb.AdbConnectionException
import persona.platform.phonetools.control.adb.AdbConnectionReason
import persona.platform.phonetools.control.adb.AndroidAdb
import persona.platform.phonetools.control.shell.PrivilegedBackendKind
import persona.platform.phonetools.control.shell.PrivilegedShellRegistry
import java.net.InetSocketAddress
import java.net.Socket
import java.util.concurrent.atomic.AtomicReference

/** How a request to the phone's own adbd ended. */
internal sealed interface LocalAdbResult {
    data class Ran(val output: String) : LocalAdbResult
    /** Neither classic TCP ADB on loopback nor paired wireless debugging answered. */
    data object NoLocalAdb : LocalAdbResult
    /** adbd asked the user to allow Persona's key and the user refused or did not answer in time. */
    data object NotApproved : LocalAdbResult
}

/**
 * Talks to this phone's own adbd with Persona's built-in ADB client: classic TCP ADB on `127.0.0.1` first
 * (`adb tcpip <port>`, the port the computer uses), then paired wireless debugging on loopback. Never reaches
 * another device.
 */
internal object LocalAdb {
    private const val TAG = "LocalAdb"
    private const val SHELL_PREFS = "persona_phone_control_shell"
    private const val KEY_CONNECT_PORT = "connect_port"
    private const val TCP_PORT_PROPERTY = "service.adb.tcp.port"
    private const val TLS_PORT_PROPERTY = "service.adb.tls.port"
    private const val PROBE_TIMEOUT_MS = 300
    const val DEFAULT_APPROVAL_TIMEOUT_MS = 2_000

    /** Persona's key was approved before (classic TCP or paired wireless debugging), so no prompt will show. */
    fun approvedBefore(context: Context): Boolean {
        val mgr = PrivilegedShellRegistry.get(context.applicationContext)
        return mgr.isLoopbackTcpAuthorized || mgr.isWirelessPaired
    }

    /**
     * Opens [destination] (`shell:<command>`, `tcpip:<port>`) and reads its output until adbd closes it.
     * [authApprovalTimeoutMs] is how long to wait for the user to allow Persona's key when adbd asks (never 0, which
     * would wait forever).
     */
    suspend fun run(
        context: Context,
        destination: String,
        authApprovalTimeoutMs: Int = DEFAULT_APPROVAL_TIMEOUT_MS,
        connectTimeoutMs: Int = 800,
        handshakeTimeoutMs: Int = 1_000,
        streamTimeoutMs: Int = 3_000,
        onAwaitingApproval: () -> Unit = {},
    ): LocalAdbResult = withContext(Dispatchers.IO) {
        val app = context.applicationContext
        val mgr = PrivilegedShellRegistry.get(app)
        val identity = runCatching { AndroidAdb.identity(app) }.getOrElse { e ->
            Log.w(TAG, "no ADB identity: ${e.message}")
            return@withContext LocalAdbResult.NoLocalAdb
        }
        val activeSocket = AtomicReference<Socket?>(null)
        var notApproved = false
        try {
            val tcpPort = AdbAuth.parseValidPort(systemProperty(TCP_PORT_PROPERTY))
            val tryLoopbackTcp = tcpPort != null ||
                mgr.isLoopbackTcpAuthorized ||
                mgr.currentBackend() == PrivilegedBackendKind.BuiltinLoopbackTcpAdb
            if (tryLoopbackTcp) {
                val port = tcpPort ?: AdbAuth.resolveLoopbackTcpPort(null)
                val output = runCatching {
                    AdbConnection.openLoopbackTcp(
                        host = AdbConnectPort.LOCALHOST,
                        port = port,
                        identity = identity,
                        connectTimeoutMs = connectTimeoutMs,
                        handshakeTimeoutMs = handshakeTimeoutMs,
                        authApprovalTimeoutMs = authApprovalTimeoutMs,
                        streamTimeoutMs = streamTimeoutMs,
                        onSocketOpened = { sock -> activeSocket.set(sock) },
                        onAwaitingAuthorization = onAwaitingApproval,
                    ).use { conn -> readAll(conn, destination) }
                }.onFailure { e ->
                    Log.d(TAG, "loopback TCP ADB ended: ${e.message}")
                    if (e is AdbConnectionException &&
                        (e.reason == AdbConnectionReason.UNAUTHORIZED || e.reason == AdbConnectionReason.AUTH_TIMEOUT)
                    ) {
                        notApproved = true
                    }
                }.getOrNull()
                activeSocket.getAndSet(null)
                if (output != null) return@withContext LocalAdbResult.Ran(output)
            }

            if (mgr.isWirelessPaired) {
                val tlsPort = AdbAuth.parseValidPort(systemProperty(TLS_PORT_PROPERTY))
                    ?: app.getSharedPreferences(SHELL_PREFS, Context.MODE_PRIVATE)
                        .getInt(KEY_CONNECT_PORT, 0)
                        .takeIf { it in 1..65535 }
                if (tlsPort != null) {
                    val output = runCatching {
                        AdbConnection.open(
                            host = AdbConnectPort.LOCALHOST,
                            port = tlsPort,
                            tls = AndroidAdb.tls(identity),
                            timeoutMs = streamTimeoutMs,
                        ).use { conn -> readAll(conn, destination) }
                    }.onFailure { e -> Log.d(TAG, "local wireless ADB ended: ${e.message}") }.getOrNull()
                    if (output != null) return@withContext LocalAdbResult.Ran(output)
                }
            }
        } finally {
            activeSocket.getAndSet(null)?.let { sock -> val _ = runCatching { sock.close() } }
        }
        if (notApproved) LocalAdbResult.NotApproved else LocalAdbResult.NoLocalAdb
    }

    /** The TCP port adbd listens on for computers (`adb tcpip <port>`), or 0 when it does not. */
    fun listeningTcpPort(): Int {
        val port = AdbAuth.parseValidPort(systemProperty(TCP_PORT_PROPERTY)) ?: AdbAuth.resolveLoopbackTcpPort(null)
        return if (isListening(port)) port else 0
    }

    fun isListening(port: Int): Boolean = port in 1..65535 && runCatching {
        Socket().use { it.connect(InetSocketAddress(AdbConnectPort.LOCALHOST, port), PROBE_TIMEOUT_MS) }
        true
    }.getOrDefault(false)

    private fun readAll(conn: AdbConnection, destination: String): String =
        conn.open(destination).use { stream ->
            runCatching { stream.readAll().toString(Charsets.UTF_8) }.getOrDefault("")
        }

    @SuppressLint("PrivateApi")
    private fun systemProperty(key: String): String? = runCatching {
        Class.forName("android.os.SystemProperties").getMethod("get", String::class.java)
            .invoke(null, key) as String?
    }.getOrNull()
}
