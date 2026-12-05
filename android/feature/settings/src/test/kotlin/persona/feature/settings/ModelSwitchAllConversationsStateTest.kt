package persona.feature.settings

import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.ModelBindingSummary
import persona.core.contracts.api.ModelBulkConversationChange
import persona.core.contracts.api.ModelBulkConversationRef
import persona.core.contracts.api.ModelBulkConversationsReport
import persona.core.contracts.api.ModelBulkPurposeChange
import persona.core.contracts.api.ModelCatalog
import persona.core.contracts.api.ModelConfiguration
import persona.core.contracts.api.ModelConfigurationDraft
import persona.core.contracts.api.ModelOverridesSummary
import persona.core.contracts.api.ModelProvider
import persona.core.contracts.api.ModelPurpose
import persona.core.contracts.api.ModelPurposeDetail
import persona.core.contracts.api.ModelPurposeNotFound
import persona.core.contracts.api.ModelPurposeSave
import persona.core.contracts.api.ModelSwitchAllRequest
import persona.core.contracts.api.ModelSwitchAllResponse
import persona.core.contracts.api.ProviderModels

class ModelSwitchAllConversationsStateTest {
    private val providers = listOf(ModelProvider(id = "launcher.codex", name = "Codex", kind = "launcher", hidden = false))
    private val before = ModelBindingSummary(provider = "launcher.claude", providerName = "Claude Code", model = "claude-sonnet-4-6")
    private val after = ModelBindingSummary(provider = "launcher.codex", providerName = "Codex", model = "gpt-5.4")
    private val planned = listOf(
        ModelBulkConversationChange(machineId = "m1", sessionId = "main-1", role = "main", title = "Persona", before = before, after = after,
            launcherChange = true, level = "handoff", outcome = "ready"),
        ModelBulkConversationChange(machineId = "m2", sessionId = "lead-1", role = "supervisor", title = "Travel", before = before, after = after,
            launcherChange = true, level = "handoff", outcome = "queued"),
        ModelBulkConversationChange(machineId = "m1", sessionId = "lead-2", role = "supervisor", title = "Home", before = after, after = after,
            outcome = "unchanged"),
    )

    private class Calls {
        val switches = mutableListOf<ModelSwitchAllRequest>()
        val batches = mutableListOf<String>()
        val restores = mutableListOf<String>()
    }

    private fun api(calls: Calls, supported: Boolean) = object : ModelConfiguration {
        override suspend fun catalog() = ModelCatalog(providers = providers)
        override suspend fun purpose(id: String): ModelPurposeDetail = throw ModelPurposeNotFound(id)
        override suspend fun save(purpose: ModelPurpose, draft: ModelConfigurationDraft) = ModelPurposeSave.Conflict
        override suspend fun providerModels(provider: String, refresh: Boolean, machine: String?): ProviderModels? = null
        override suspend fun modelOverrides() = ModelOverridesSummary()
        override suspend fun switchAllModels(request: ModelSwitchAllRequest): ModelSwitchAllResponse {
            calls.switches += request
            val purposes = listOf(ModelBulkPurposeChange(purposeId = "assistant", name = "Conversation defaults"))
            if (!supported) return ModelSwitchAllResponse(dryRun = request.dryRun, applied = !request.dryRun, target = after, purposes = purposes)
            return ModelSwitchAllResponse(
                dryRun = request.dryRun,
                applied = !request.dryRun,
                target = after,
                purposes = purposes,
                conversationsSupported = true,
                activeAgents = 2,
                conversations = if (request.dryRun) planned else listOf(
                    planned[0].copy(outcome = "refused", reason = "another logical switch is still running"),
                    planned[1].copy(outcome = "excluded"),
                    planned[2],
                ),
                conversationBatchId = if (request.dryRun) null else "batch-1",
                conversationsSettled = false,
            )
        }
        override suspend fun bulkConversationBatch(batchId: String): ModelBulkConversationsReport {
            calls.batches += batchId
            return ModelBulkConversationsReport(batchId = batchId, settled = true, conversations = listOf(
                ModelBulkConversationChange(machineId = "m1", sessionId = "main-1", outcome = "refused", reason = "another logical switch is still running"),
            ))
        }
        override suspend fun restoreBulkConversations(batchId: String): ModelBulkConversationsReport {
            calls.restores += batchId
            return ModelBulkConversationsReport(batchId = "batch-2", restoreOf = batchId, settled = false, conversations = listOf(
                ModelBulkConversationChange(machineId = "m1", sessionId = "main-1", outcome = "switching"),
            ))
        }
    }

    @Test fun theMasterSwitchStartsOffAndAnApplyThenLeavesConversationsAlone() = runBlocking {
        val calls = Calls()
        val model = ModelSwitchAllModel(api(calls, supported = true))
        model.syncDefaults(providers, hasActiveProfile = false)
        assertNotNull(model.previewSwitch())
        val state = model.state.value
        assertFalse(state.switchConversations)
        assertTrue(state.conversationSwitchOffered)
        // The off note counts what the switch would move: the conversation already on the target is left out.
        assertEquals(2, state.switchableConversationCount)
        assertEquals(0, state.selectedConversationCount)
        assertEquals(1, state.previewChangeCount)
        model.applySwitch()
        assertFalse(calls.switches.last().includeConversations)
        assertTrue(calls.switches.last().excludeConversations.isEmpty())

        // A fresh preview turns it off again, even after it was on.
        model.setSwitchConversations(true)
        model.previewSwitch()
        assertFalse(model.state.value.switchConversations)
    }

    @Test fun switchingConversationsOnIncludesEachAndApplySendsExclusions() = runBlocking {
        val calls = Calls()
        val model = ModelSwitchAllModel(api(calls, supported = true))
        model.syncDefaults(providers, hasActiveProfile = false)
        val preview = model.previewSwitch()
        assertNotNull(preview)
        model.setSwitchConversations(true)
        val state = model.state.value
        assertTrue(planned.take(2).all(state::conversationIncluded))
        assertFalse(state.conversationIncluded(planned[2]))
        assertEquals(2, state.selectedConversationCount)
        assertEquals(3, state.previewChangeCount)
        // The preview never names the conversation fields: an older hub would refuse them.
        assertFalse(calls.switches.single().includeConversations)

        model.setConversationIncluded(planned[1], included = false)
        assertEquals(1, model.state.value.selectedConversationCount)
        val applied = model.applySwitch()
        assertNotNull(applied)
        val apply = calls.switches.last()
        assertTrue(apply.includeConversations)
        assertEquals(listOf(ModelBulkConversationRef(machineId = "m2", sessionId = "lead-1")), apply.excludeConversations)

        // Each conversation's outcome and reason is echoed; one already on the target is left out.
        val result = model.state.value.conversationResult
        assertNotNull(result)
        assertEquals("batch-1", result!!.batchId)
        assertEquals(listOf("refused", "excluded"), result.conversations.map { it.outcome })
        assertEquals("another logical switch is still running", result.conversations[0].reason)

        // A status poll keeps each conversation's role and title.
        model.refreshConversationResult()
        val polled = model.state.value.conversationResult!!
        assertEquals(listOf("batch-1"), calls.batches)
        assertEquals("Persona", polled.conversations.single().title)
        assertEquals("main", polled.conversations.single().role)

        // Restore switches them back once; the restore is not restored again.
        assertTrue(model.restoreConversations())
        assertEquals(listOf("batch-1"), calls.restores)
        assertEquals("batch-1", model.state.value.conversationResult!!.restoreOf)
        assertFalse(model.restoreConversations())
        model.refreshConversationResult()
        assertEquals(listOf("batch-1", "batch-2"), calls.batches)
        assertEquals("batch-1", model.state.value.conversationResult!!.restoreOf)

        model.dismissConversationResult()
        assertNull(model.state.value.conversationResult)
    }

    @Test fun anOlderHubIsNeverSentTheConversationFields() = runBlocking {
        val calls = Calls()
        val model = ModelSwitchAllModel(api(calls, supported = false))
        model.syncDefaults(providers, hasActiveProfile = false)
        model.previewSwitch()
        assertFalse(model.state.value.conversationSwitchOffered)
        model.setSwitchConversations(true)
        assertEquals(1, model.state.value.previewChangeCount)
        model.applySwitch()
        assertFalse(calls.switches.last().includeConversations)
        assertTrue(calls.switches.last().excludeConversations.isEmpty())
        assertNull(model.state.value.conversationResult)
    }
}
