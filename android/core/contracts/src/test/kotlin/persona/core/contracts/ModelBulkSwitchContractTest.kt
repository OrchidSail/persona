package persona.core.contracts

import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.DirectionModelPinPutRequest
import persona.core.contracts.api.DirectionModelPinPutResponse
import persona.core.contracts.api.DirectionModelPinUpdate
import persona.core.contracts.api.DirectionModelPinView
import persona.core.contracts.api.DirectionModelPinsResponse
import persona.core.contracts.api.DirectionPinHandoffState
import persona.core.contracts.api.ModelBindingSummary
import persona.core.contracts.api.ModelConfiguration
import persona.core.contracts.api.ModelConfigurationDraft
import persona.core.contracts.api.ModelOverridesSummary
import persona.core.contracts.api.ModelProfilesView
import persona.core.contracts.api.ModelPurpose
import persona.core.contracts.api.ModelPurposeDetail
import persona.core.contracts.api.ModelPurposeSave
import persona.core.contracts.api.ModelResetOverridesRequest
import persona.core.contracts.api.ModelResetOverridesResponse
import persona.core.contracts.api.ModelSwitchAllRequest
import persona.core.contracts.api.ModelSwitchAllResponse
import persona.core.contracts.api.ModelSwitchBatchItemState
import persona.core.contracts.api.ModelSwitchBatchState
import persona.core.contracts.api.ModelSwitchBatchStatus
import persona.core.contracts.api.ModelSwitchCapability
import persona.core.contracts.api.ModelSwitchGroupKind
import persona.core.contracts.api.ModelSwitchMode
import persona.core.contracts.api.ModelSwitchSourcesResponse
import persona.core.contracts.api.ModelSwitchTarget
import persona.core.contracts.api.ProviderModels
import persona.core.contracts.api.RequestManager

class ModelBulkSwitchContractTest {
    @Test fun decodesSwitchSourcesResponseWithThreeGroupsQuotaAndDirectionPins() {
        val raw = """
            {
              "groups": [
                {
                  "kind": "native",
                  "label": "Local sign-in",
                  "hint": "Official CLI logins on paired computers",
                  "sources": [
                    {
                      "id": "native:claude",
                      "group": "native",
                      "provider_id": "launcher.claude",
                      "label": "Claude Code",
                      "runtime": "claude",
                      "default_model": "claude-opus-4-6",
                      "capability": "all_purposes",
                      "health": { "state": "ok", "checked_at": "2026-12-06T12:00:00Z" },
                      "quota_windows": [
                        { "label": "5h", "window_minutes": 300, "used_percent": 18.0, "remaining_percent": 82.0, "resets_at": "2026-12-06T15:00:00Z" }
                      ],
                      "has_window_quota": true,
                      "machines": [
                        { "machine_id": "m-1", "machine_name": "MacBook", "online": true, "health": { "state": "ok" } }
                      ],
                      "selectable": true,
                      "supports_pin": true,
                      "current_default": true
                    },
                    {
                      "id": "native:codex",
                      "group": "native",
                      "provider_id": "launcher.codex",
                      "label": "Codex",
                      "runtime": "codex",
                      "capability": "all_purposes",
                      "health": { "state": "not_logged_in", "kind": "not_logged_in" },
                      "has_window_quota": false,
                      "selectable": false,
                      "disabled_reason": "Sign in on a paired computer first.",
                      "supports_pin": false
                    }
                  ]
                },
                {
                  "kind": "managed",
                  "label": "Managed gateways",
                  "hint": "Shared gateway channels",
                  "sources": [
                    {
                      "id": "managed:gw",
                      "group": "managed",
                      "provider_id": "launcher.gw-claude",
                      "channel_name": "gw",
                      "label": "Acme Gateway",
                      "subtitle": "Claude Code · Codex · Responses",
                      "capability": "all_purposes",
                      "health": { "state": "ok" },
                      "has_window_quota": false,
                      "extension_sync": { "extension_id": "ext-gw", "mode": "live", "health_state": "healthy" },
                      "entries": [
                        {
                          "provider_id": "launcher.gw-claude",
                          "runtime": "claude",
                          "label": "Claude Code",
                          "default_model": "claude-sonnet-4-6",
                          "capability": "all_purposes",
                          "health": { "state": "ok" },
                          "selectable": true,
                          "supports_pin": true
                        },
                        {
                          "provider_id": "launcher.gw-responses",
                          "api": "responses",
                          "label": "Responses API",
                          "capability": "background_only",
                          "health": { "state": "ok" },
                          "selectable": true,
                          "supports_pin": false
                        }
                      ],
                      "selectable": true,
                      "supports_pin": true
                    }
                  ]
                },
                {
                  "kind": "direct",
                  "label": "Direct API & extensions",
                  "hint": "Direct HTTP endpoints",
                  "sources": [
                    {
                      "id": "direct:api.openai",
                      "group": "direct",
                      "provider_id": "api.openai",
                      "label": "OpenAI Responses",
                      "api": "responses",
                      "default_model": "gpt-5-mini",
                      "models": [{ "id": "gpt-5-mini", "name": "GPT-5 Mini" }],
                      "capability": "background_only",
                      "health": { "state": "ok" },
                      "has_window_quota": false,
                      "selectable": true,
                      "supports_pin": false
                    }
                  ]
                }
              ],
              "active_profile_id": "perf",
              "active_profile_name": "Performance",
              "balanced_active": true,
              "balanced_sources": ["launcher.claude", "launcher.codex"],
              "direction_pins": [
                {
                  "direction_id": "dir-1",
                  "machine_id": "m-1",
                  "name": "Persona Lead",
                  "project": "persona",
                  "pinned": true,
                  "pin": { "provider": "launcher.claude", "provider_name": "Claude Code", "model": "claude-opus-4-6" },
                  "current": { "provider": "launcher.claude", "provider_name": "Claude Code", "model": "claude-opus-4-6" },
                  "updated_at": "2026-12-06T12:00:00Z"
                }
              ],
              "future_key": "ignored"
            }
        """.trimIndent()

        val resp = JsonCodec.decodeFromString<ModelSwitchSourcesResponse>(raw)
        assertEquals(3, resp.groups.size)
        assertEquals(ModelSwitchGroupKind.Native, resp.groups[0].kind)
        assertEquals(2, resp.groups[0].sources.size)
        val claude = resp.groups[0].sources[0]
        assertTrue(claude.selectable)
        assertTrue(claude.currentDefault)
        assertEquals(82.0, claude.quotaWindows.first().remainingPercent, 0.01)
        val codex = resp.groups[0].sources[1]
        assertFalse(codex.selectable)
        assertEquals("not_logged_in", codex.health.state)

        val gw = resp.groups[1].sources.first()
        assertEquals(2, gw.entries.size)
        assertEquals("healthy", gw.extensionSync?.healthState)
        assertEquals(ModelSwitchCapability.BackgroundOnly, gw.entries[1].capability)
        assertFalse(gw.entries[1].supportsPin)

        val direct = resp.groups[2].sources.first()
        assertEquals(ModelSwitchCapability.BackgroundOnly, direct.capability)
        assertEquals("gpt-5-mini", direct.models.first().id)

        assertTrue(resp.balancedActive)
        assertEquals(listOf("launcher.claude", "launcher.codex"), resp.balancedSources)
        assertEquals(1, resp.directionPins.size)
        assertTrue(resp.directionPins.first().pinned)
        assertEquals("claude-opus-4-6", resp.directionPins.first().pin?.model)
    }

    @Test fun decodesSwitchAllV4ResponsesAndEncodesRequests() {
        val raw = """
            {
              "mode": "immediate",
              "dry_run": true,
              "applied": false,
              "target": { "provider": "launcher.claude", "provider_name": "Claude Code", "model": "claude-sonnet-4-6", "effort": "high" },
              "targets": [
                { "provider": "launcher.claude", "provider_name": "Claude Code", "model": "claude-sonnet-4-6" },
                { "provider": "launcher.codex", "provider_name": "Codex", "model": "gpt-5.4" }
              ],
              "active_profile_id": "perf",
              "active_profile_name": "Performance",
              "will_create_profile": true,
              "created_profile_id": "balanced",
              "purposes": [
                {
                  "purpose_id": "assistant",
                  "name": "Main chat",
                  "sub_purpose": false,
                  "before": { "provider": "launcher.codex", "provider_name": "Codex", "model": "gpt-5.4" },
                  "after": { "provider": "launcher.claude", "provider_name": "Claude Code", "model": "claude-sonnet-4-6", "effort": "high" }
                }
              ],
              "tiers": [
                {
                  "tier": "strong",
                  "before": { "provider": "launcher.codex", "model": "gpt-5.4" },
                  "after": { "provider": "launcher.claude", "model": "claude-sonnet-4-6", "effort": "high" },
                  "after_candidates": [
                    { "provider": "launcher.claude", "provider_name": "Claude Code", "model": "claude-sonnet-4-6" },
                    { "provider": "launcher.codex", "provider_name": "Codex", "model": "gpt-5.4" }
                  ],
                  "candidate_policy": "pace",
                  "balanced": true
                }
              ],
              "skipped": [
                {
                  "purpose_id": "inbox.triage",
                  "name": "Information screening",
                  "sub_purpose": false,
                  "code": "incompatible",
                  "reason": "Requires an API provider."
                }
              ],
              "conversation_picks": [
                {
                  "session_id": "sess-1",
                  "machine_id": "mac-1",
                  "title": "Design review",
                  "current": { "provider": "launcher.codex", "model": "gpt-5.4" },
                  "logical": false,
                  "role": "supervisor",
                  "source": "switch",
                  "picked_at": "2026-12-01T08:00:00Z",
                  "launcher_change": true,
                  "other_engine": true
                }
              ],
              "auto_handoffs": [
                {
                  "session_id": "main-1",
                  "machine_id": "mac-1",
                  "title": "Main chat",
                  "role": "main",
                  "current": { "provider": "launcher.codex", "provider_name": "Codex" },
                  "target": { "provider": "launcher.claude", "provider_name": "Claude Code" },
                  "other_engine": true,
                  "had_lock": false,
                  "immediate": true,
                  "busy": true
                }
              ],
              "pinned_directions_skipped": [
                {
                  "direction_id": "dir-9",
                  "name": "Infra Lead",
                  "pin": { "provider": "launcher.codex", "provider_name": "Codex", "model": "gpt-5.4" }
                }
              ],
              "routine_overrides": [
                {
                  "task_id": "task-1",
                  "title": "Morning brief",
                  "current": { "provider": "launcher.claude", "model": "haiku" }
                }
              ],
              "batch_id": "swb_abc",
              "batch": {
                "batch_id": "swb_abc",
                "mode": "immediate",
                "state": "partial",
                "target": { "provider": "launcher.claude", "provider_name": "Claude Code" },
                "total": 2,
                "done": 1,
                "deferred_busy": 1,
                "failed": 0,
                "items": [
                  { "session_id": "main-1", "title": "Main chat", "role": "main", "state": "handed_off" },
                  { "session_id": "sup-1", "title": "Build Lead", "role": "supervisor", "state": "deferred_busy", "fallback": "follow_defaults_next_turn" }
                ],
                "created_at": "2026-12-06T12:00:00Z",
                "updated_at": "2026-12-06T12:00:05Z"
              },
              "rollback_available": true,
              "rollback_id": "rb-42",
              "future_field": true
            }
        """.trimIndent()

        val resp = JsonCodec.decodeFromString<ModelSwitchAllResponse>(raw)
        assertEquals(ModelSwitchMode.Immediate, resp.mode)
        assertTrue(resp.dryRun)
        assertFalse(resp.applied)
        assertTrue(resp.willCreateProfile)
        assertEquals("balanced", resp.createdProfileId)
        assertEquals(2, resp.targets.size)
        assertEquals("Claude Code", resp.target.providerName)
        assertEquals(1, resp.tiers.size)
        assertTrue(resp.tiers.first().balanced)
        assertEquals(2, resp.tiers.first().afterCandidates.size)
        assertEquals(1, resp.autoHandoffs.size)
        assertTrue(resp.autoHandoffs.first().immediate)
        assertTrue(resp.autoHandoffs.first().busy)
        assertEquals(1, resp.pinnedDirectionsSkipped.size)
        assertEquals("Infra Lead", resp.pinnedDirectionsSkipped.first().name)
        assertEquals("swb_abc", resp.batchId)
        assertNotNull(resp.batch)
        assertEquals(ModelSwitchBatchState.Partial, resp.batch?.state)
        assertEquals(1, resp.batch?.deferredBusy)
        assertEquals(ModelSwitchBatchItemState.DeferredBusy, resp.batch?.items?.get(1)?.state)
        assertTrue(resp.rollbackAvailable)
        assertEquals("rb-42", resp.rollbackId)

        val balancedJson = ModelSwitchAllRequest(
            mode = ModelSwitchMode.Balanced,
            sources = listOf(
                ModelSwitchTarget(provider = "launcher.claude", model = "claude-sonnet-4-6"),
                ModelSwitchTarget(provider = "launcher.codex", model = "gpt-5.4", effort = "high"),
            ),
            includeSubPurposes = true,
            includeTiers = true,
            clearConversationPicks = true,
            clearRoutineOverrides = false,
            dryRun = true,
            directionPinUpdates = listOf(
                DirectionModelPinUpdate(directionId = "dir-1", provider = "launcher.claude", model = "opus"),
            ),
        ).toJson().toString()
        assertTrue(balancedJson.contains("\"mode\":\"balanced\""))
        assertTrue(balancedJson.contains("\"sources\":["))
        assertTrue(balancedJson.contains("\"direction_pin_updates\":["))
        assertFalse(balancedJson.contains("\"provider\":\"\""))

        val pinPutJson = DirectionModelPinPutRequest(
            provider = " launcher.claude ",
            model = " claude-opus-4-6 ",
            effort = "",
        ).toJson().toString()
        assertTrue(pinPutJson.contains("\"provider\":\"launcher.claude\""))
        assertTrue(pinPutJson.contains("\"model\":\"claude-opus-4-6\""))
        assertFalse(pinPutJson.contains("\"effort\""))

        val resetJson = ModelResetOverridesRequest(
            clearConversationPicks = true,
            clearRoutineOverrides = false,
            dryRun = false,
        ).toJson().toString()
        assertTrue(resetJson.contains("\"clear_conversation_picks\":true"))
        assertTrue(resetJson.contains("\"clear_routine_overrides\":false"))
        assertTrue(resetJson.contains("\"dry_run\":false"))
    }

    @Test fun forManagerForwardsAllV4BulkAndDirectionPinEndpoints() = runBlocking {
        val seenManagers = mutableListOf<String?>()
        val base = object : ModelConfiguration {
            override suspend fun catalog() = error("unused")
            override suspend fun purpose(id: String): ModelPurposeDetail = error("unused")
            override suspend fun save(purpose: ModelPurpose, draft: ModelConfigurationDraft): ModelPurposeSave = error("unused")
            override suspend fun providerModels(provider: String, refresh: Boolean, machine: String?): ProviderModels? = null
            override suspend fun rollbackProfileTo(rollbackId: String?): ModelProfilesView {
                seenManagers += currentCoroutineContext()[RequestManager]?.id
                return ModelProfilesView()
            }
            override suspend fun switchSources(): ModelSwitchSourcesResponse {
                seenManagers += currentCoroutineContext()[RequestManager]?.id
                return ModelSwitchSourcesResponse()
            }
            override suspend fun switchBatch(batchId: String): ModelSwitchBatchStatus {
                seenManagers += currentCoroutineContext()[RequestManager]?.id
                return ModelSwitchBatchStatus(batchId = batchId, state = ModelSwitchBatchState.Completed)
            }
            override suspend fun directionModelPins(): DirectionModelPinsResponse {
                seenManagers += currentCoroutineContext()[RequestManager]?.id
                return DirectionModelPinsResponse()
            }
            override suspend fun putDirectionModelPin(
                directionId: String,
                request: DirectionModelPinPutRequest,
            ): DirectionModelPinPutResponse {
                seenManagers += currentCoroutineContext()[RequestManager]?.id
                return DirectionModelPinPutResponse(
                    direction = DirectionModelPinView(directionId = directionId, pinned = true),
                    handoffState = DirectionPinHandoffState.Started,
                )
            }
            override suspend fun deleteDirectionModelPin(directionId: String): DirectionModelPinPutResponse {
                seenManagers += currentCoroutineContext()[RequestManager]?.id
                return DirectionModelPinPutResponse(
                    direction = DirectionModelPinView(directionId = directionId, pinned = false),
                    handoffState = DirectionPinHandoffState.None,
                )
            }
            override suspend fun modelOverrides(): ModelOverridesSummary {
                seenManagers += currentCoroutineContext()[RequestManager]?.id
                return ModelOverridesSummary()
            }
            override suspend fun switchAllModels(request: ModelSwitchAllRequest): ModelSwitchAllResponse {
                seenManagers += currentCoroutineContext()[RequestManager]?.id
                return ModelSwitchAllResponse(target = ModelBindingSummary(provider = request.provider))
            }
            override suspend fun resetModelOverrides(request: ModelResetOverridesRequest): ModelResetOverridesResponse {
                seenManagers += currentCoroutineContext()[RequestManager]?.id
                return ModelResetOverridesResponse(dryRun = request.dryRun, applied = !request.dryRun)
            }
        }
        val scoped = base.forManager("work")
        assertNotNull(scoped.switchSources())
        assertEquals("swb_1", scoped.switchBatch("swb_1").batchId)
        assertNotNull(scoped.directionModelPins())
        assertTrue(scoped.putDirectionModelPin("dir-1", DirectionModelPinPutRequest(provider = "launcher.claude")).direction.pinned)
        assertFalse(scoped.deleteDirectionModelPin("dir-1").direction.pinned)
        assertNotNull(scoped.rollbackProfileTo("rb-1"))
        assertEquals(0, scoped.modelOverrides()?.totalCount)
        assertEquals("launcher.claude", scoped.switchAllModels(ModelSwitchAllRequest(provider = "launcher.claude")).target.provider)
        assertTrue(scoped.resetModelOverrides(ModelResetOverridesRequest(dryRun = false)).applied)
        assertEquals(List(9) { "work" }, seenManagers)
    }
}
