package persona.platform.phonetools.control

import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.SafePauseGrantState
import persona.core.contracts.api.TcpAdbRestoreOutcome

class SafePauseAdbTest {

    @Test
    fun grantRunsPmGrantThroughLocalAdbAndChecksThePermissionAfterwards() = runTest {
        var granted = false
        var command = ""
        var awaited = false
        val sut = WriteSecureSettingsGrant(
            granted = { granted },
            runShell = { cmd, _, onAwaiting ->
                command = cmd
                onAwaiting()
                granted = true
                LocalAdbResult.Ran("")
            },
            packageName = "com.example.persona",
        )
        assertEquals(SafePauseGrantState.Idle, sut.grant(30_000) { awaited = true })
        assertEquals("pm grant com.example.persona android.permission.WRITE_SECURE_SETTINGS", command)
        assertTrue(awaited)
    }

    @Test
    fun grantSaysWhyItFailed() = runTest {
        fun grant(result: LocalAdbResult) = WriteSecureSettingsGrant(
            granted = { false },
            runShell = { _, _, _ -> result },
            packageName = "com.example.persona",
        )
        assertEquals(SafePauseGrantState.FailedNoLocalAdb, grant(LocalAdbResult.NoLocalAdb).grant(1_000))
        assertEquals(SafePauseGrantState.FailedNotApproved, grant(LocalAdbResult.NotApproved).grant(1_000))
        assertEquals(SafePauseGrantState.FailedNotGranted, grant(LocalAdbResult.Ran("Security exception")).grant(1_000))
    }

    @Test
    fun grantDoesNothingWhenAlreadyHeld() = runTest {
        var ran = false
        val sut = WriteSecureSettingsGrant(
            granted = { true },
            runShell = { _, _, _ ->
                ran = true
                LocalAdbResult.Ran("")
            },
            packageName = "com.example.persona",
        )
        assertEquals(SafePauseGrantState.Idle, sut.grant(1_000))
        assertFalse(ran)
    }

    @Test
    fun tcpAdbComesBackByItselfWithoutAskingAdbd() = runTest {
        var probes = 0
        var asked = false
        val sut = TcpAdbRestorer(
            isListening = { probes += 1; probes >= 3 },
            requestTcpip = { asked = true; true },
            attempts = 5,
            pollMs = 0,
        )
        assertEquals(TcpAdbRestoreOutcome.Restored, sut.restore(5555))
        assertFalse(asked)
    }

    @Test
    fun tcpAdbIsAskedForAgainWhenAdbdCameBackWithoutIt() = runTest {
        var listening = false
        var askedPort = 0
        val sut = TcpAdbRestorer(
            isListening = { listening },
            requestTcpip = { port -> askedPort = port; listening = true; true },
            attempts = 3,
            pollMs = 0,
        )
        assertEquals(TcpAdbRestoreOutcome.Restored, sut.restore(5555))
        assertEquals(5555, askedPort)
    }

    @Test
    fun tcpAdbThatCannotComeBackAsksTheUser() = runTest {
        val sut = TcpAdbRestorer(isListening = { false }, requestTcpip = { false }, attempts = 2, pollMs = 0)
        assertEquals(TcpAdbRestoreOutcome.ManualRequired, sut.restore(5555))
        assertEquals(TcpAdbRestoreOutcome.NotNeeded, sut.restore(0))
    }
}
