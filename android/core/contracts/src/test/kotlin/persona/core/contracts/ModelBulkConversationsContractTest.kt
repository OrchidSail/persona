package persona.core.contracts

import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.ModelBulkConversationChange
import persona.core.contracts.api.ModelBulkConversationRef
import persona.core.contracts.api.ModelBulkConversationsReport
import persona.core.contracts.api.ModelConfiguration
import persona.core.contracts.api.ModelConfigurationDraft
import persona.core.contracts.api.ModelPurpose
import persona.core.contracts.api.ModelPurposeDetail
import persona.core.contracts.api.ModelPurposeSave
import persona.core.contracts.api.ModelSwitchAllRequest
import persona.core.contracts.api.ModelSwitchAllResponse
import persona.core.contracts.api.ProviderModels
import persona.core.contracts.api.RequestManager
import persona.core.contracts.api.forManager

class ModelBulkConversationsContractTest {
    @Test fun decodesTheConversationSection() {
        val raw = """
            {
              "dry_run": true, "applied": false, "target": { "provider": "launcher.codex" },
              "purposes": [], "tiers": [], "skipped": [], "conversation_picks": [], "routine_overrides": [],
              "rollback_available": false,
              "conversations_supported": true,
              "active_agents": 2,
              "conversations": [
                {
                  "machine_id": "m1", "session_id": "main-1", "role": "main", "title": "Persona",
                  "before": { "provider": "launcher.claude", "model": "claude-sonnet-4-6" },
                  "after": { "provider": "launcher.codex", "model": "gpt-5.4" },
                  "launcher_change": true, "level": "handoff", "outcome": "ready", "future_field": 1
                },
                { "machine_id": "m2", "session_id": "lead-1", "role": "supervisor", "title": "Travel", "outcome": "unchanged",
                  "before": {}, "after": {} },
                { "machine_id": "m2", "session_id": "lead-2", "role": "supervisor", "title": "Home", "outcome": "refused",
                  "reason": "another logical switch is still running", "before": {}, "after": {} }
              ]
            }
        """.trimIndent()
        val res = JsonCodec.decodeFromString<ModelSwitchAllResponse>(raw)
        assertTrue(res.conversationsSupported)
        assertEquals(2, res.activeAgents)
        assertEquals(3, res.conversations.size)
        val main = res.conversations[0]
        assertTrue(main.isMain && main.launcherChange && main.selectable)
        assertEquals(ModelBulkConversationChange.LEVEL_HANDOFF, main.level)
        assertEquals(listOf("main-1"), res.selectableConversations.map { it.sessionId })
        assertTrue(res.conversations[2].failed)

        // An older hub sends none of it.
        val old = JsonCodec.decodeFromString<ModelSwitchAllResponse>("""{"dry_run":true,"target":{}}""")
        assertFalse(old.conversationsSupported)
        assertTrue(old.conversations.isEmpty())

        val report = JsonCodec.decodeFromString<ModelBulkConversationsReport>(
            """{"batch_id":"b2","restore_of":"b1","settled":false,"conversations":[{"machine_id":"m1","session_id":"main-1","outcome":"switching"}]}""",
        )
        assertEquals("b1", report.restoreOf)
        assertFalse(report.settled)
        assertEquals(ModelBulkConversationChange.OUTCOME_SWITCHING, report.conversations.single().outcome)
    }

    @Test fun sendsTheConversationFieldsOnlyWhenAsked() {
        val plain = ModelSwitchAllRequest(provider = "launcher.codex", dryRun = false).toJson()
        assertFalse(plain.containsKey("include_conversations"))
        assertFalse(plain.containsKey("exclude_conversations"))

        val withConversations = ModelSwitchAllRequest(
            provider = "launcher.codex",
            dryRun = false,
            includeConversations = true,
            excludeConversations = listOf(ModelBulkConversationRef(machineId = "m2", sessionId = "lead-1")),
        ).toJson()
        assertEquals("true", withConversations["include_conversations"]?.jsonPrimitive?.content)
        val excluded = withConversations["exclude_conversations"] as JsonArray
        val ref = excluded.single().jsonObject
        assertEquals("m2", ref["machine_id"]?.jsonPrimitive?.content)
        assertEquals("lead-1", ref["session_id"]?.jsonPrimitive?.content)
        assertTrue(excluded.single() is JsonObject)
    }

    @Test fun forManagerForwardsTheConversationBatchEndpoints() = runBlocking {
        val seen = mutableListOf<String?>()
        val base = object : ModelConfiguration {
            override suspend fun catalog() = error("unused")
            override suspend fun purpose(id: String): ModelPurposeDetail = error("unused")
            override suspend fun save(purpose: ModelPurpose, draft: ModelConfigurationDraft): ModelPurposeSave = error("unused")
            override suspend fun providerModels(provider: String, refresh: Boolean, machine: String?): ProviderModels? = null
            override suspend fun bulkConversationBatch(batchId: String): ModelBulkConversationsReport {
                seen += currentCoroutineContext()[RequestManager]?.id
                return ModelBulkConversationsReport(batchId = batchId, settled = true)
            }
            override suspend fun restoreBulkConversations(batchId: String): ModelBulkConversationsReport {
                seen += currentCoroutineContext()[RequestManager]?.id
                return ModelBulkConversationsReport(batchId = "restore", restoreOf = batchId)
            }
        }
        val scoped = base.forManager("work")
        assertEquals("b1", scoped.bulkConversationBatch("b1").batchId)
        assertEquals("b1", scoped.restoreBulkConversations("b1").restoreOf)
        assertEquals(listOf("work", "work"), seen)
    }
}
