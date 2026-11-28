package persona.feature.chat

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test
import persona.core.contracts.Session

class ChatHostAbilitiesTest {
    @Test fun chatRenameNoteHidesTabSyncNoticeWhenHostCannotRenameTabs() {
        val herdrCore = Session("m1", "s1", paneId = "herdr-core:t1", spaceKind = "herdr-core")
        val orca = Session("m1", "s2", paneId = "orca:p1", spaceKind = "orca")
        assertNull(chatRenameNote(herdrCore))
        assertEquals(R.string.chat_chrome_rename_text, chatRenameNote(orca))
        assertNull(chatRenameNote(orca, canRenameTab = false))
        assertEquals(R.string.chat_chrome_rename_text, chatRenameNote(herdrCore, canRenameTab = true))
        assertEquals(R.string.chat_chrome_rename_text, chatRenameNote(null))
    }
}
