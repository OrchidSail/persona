package persona.core.domain.externalsources

import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.ExternalBinding
import persona.core.contracts.api.ExternalBindingInput
import persona.core.contracts.api.ExternalBindingLookup
import persona.core.contracts.api.ExternalBindingMatch
import persona.core.contracts.api.ExternalBindingSummary
import persona.core.contracts.api.ExternalDirectionInfo
import persona.core.contracts.api.ExternalEffectivePolicy
import persona.core.contracts.api.ExternalNode
import persona.core.contracts.api.ExternalPolicy
import persona.core.contracts.api.ExternalPolicyBatchReadResponse
import persona.core.contracts.api.ExternalPreFilter
import persona.core.contracts.api.ExternalRef
import persona.core.contracts.api.ExternalScopedPolicy
import persona.core.contracts.api.ExternalSourcesApi
import persona.core.contracts.api.ExternalSummaryPage
import persona.core.contracts.api.ExternalSummaryRange
import persona.core.contracts.api.ExternalSummaryWindow
import persona.core.contracts.api.ExternalTargetStatus

class ExternalSourcesDraftTest {
    @Test fun usesExactInboxReferenceAtEachSelectedLevel() {
        val ref = ExternalRef(
            provider = "lark",
            channel = "2",
            container = ExternalNode("chat", "oc_example"),
            item = ExternalNode("thread", "topic/AbC"),
        )
        val draft = ExternalSourcesDraft.referenceDraft(ref)
        assertEquals(ref, ExternalSourcesDraft.referenceInput(draft))
        assertEquals(
            ExternalRef(provider = "lark", channel = "2", container = ref.container),
            ExternalSourcesDraft.referenceInput(draft.copy(scope = ExternalReferenceScope.Container)),
        )
        assertEquals(
            ExternalRef(provider = "lark", channel = "2"),
            ExternalSourcesDraft.referenceInput(draft.copy(scope = ExternalReferenceScope.Channel)),
        )
    }

    @Test fun keepsMailAccountWideThreadsAndRequiresAccountAndValidNodes() {
        val ref = ExternalRef(provider = "mail", channel = "mail-1", item = ExternalNode("thread", "Conversation/42"))
        assertEquals(ref, ExternalSourcesDraft.referenceInput(ExternalSourcesDraft.referenceDraft(ref)))
        assertNull(ExternalSourcesDraft.referenceInput(ExternalSourcesDraft.referenceDraft(ref.copy(channel = ""))))
        assertNull(ExternalSourcesDraft.referenceInput(ExternalSourcesDraft.referenceDraft(ref.copy(provider = "lark"))))
        assertNull(
            ExternalSourcesDraft.referenceInput(
                ExternalSourcesDraft.referenceDraft(ExternalRef(provider = "github", item = ExternalNode("issue", "17"))),
            ),
        )
    }

    @Test fun omitsInheritedFieldsAndPreservesExplicitEmptyFilter() {
        assertEquals(ExternalPolicy(), ExternalSourcesDraft.policyInput(ExternalSourcesDraft.EMPTY_POLICY_DRAFT))
        assertEquals(
            ExternalPolicy(preFilter = ExternalPreFilter()),
            ExternalSourcesDraft.policyInput(ExternalSourcesDraft.EMPTY_POLICY_DRAFT.copy(filter = ExternalPolicyFilterMode.Replace)),
        )
        val full = ExternalSourcesDraft.policyInput(
            ExternalSourcesDraft.EMPTY_POLICY_DRAFT.copy(
                mode = "digest",
                interval = "30",
                role = "owner",
                newItem = "auto_todo",
                filter = ExternalPolicyFilterMode.Replace,
                keywords = " release\n \nrelease\nreview ",
                mentions = "team",
                senders = "sender",
            ),
        )
        assertEquals(
            ExternalPolicy(
                mode = "digest",
                digestIntervalMinutes = 30,
                actionRole = "owner",
                newItemPolicy = "auto_todo",
                preFilter = ExternalPreFilter(
                    keywords = listOf("release", "review"),
                    mentions = listOf("team"),
                    senders = listOf("sender"),
                ),
            ),
            full,
        )
    }

    @Test fun supportsIntervalOverrideOnInheritedModeAndRejectsInvalidValues() {
        assertEquals(
            ExternalPolicy(digestIntervalMinutes = 60),
            ExternalSourcesDraft.policyInput(ExternalSourcesDraft.EMPTY_POLICY_DRAFT.copy(interval = "60")),
        )
        assertEquals(
            ExternalPolicy(mode = "realtime"),
            ExternalSourcesDraft.policyInput(ExternalSourcesDraft.EMPTY_POLICY_DRAFT.copy(mode = "realtime", interval = "60")),
        )
        assertNull(ExternalSourcesDraft.policyInput(ExternalSourcesDraft.EMPTY_POLICY_DRAFT.copy(mode = "digest", interval = "525601")))
        assertNull(ExternalSourcesDraft.policyInput(ExternalSourcesDraft.EMPTY_POLICY_DRAFT.copy(mode = "digest", interval = "0")))
        assertNull(ExternalSourcesDraft.policyInput(ExternalSourcesDraft.EMPTY_POLICY_DRAFT.copy(mode = "digest", interval = "3.5")))
        // 86 * 3 UTF-8 bytes = 258 > 256
        assertNull(
            ExternalSourcesDraft.policyInput(
                ExternalSourcesDraft.EMPTY_POLICY_DRAFT.copy(
                    filter = ExternalPolicyFilterMode.Replace,
                    keywords = "経".repeat(86),
                ),
            ),
        )
        // > 32 unique terms rejected
        assertNull(
            ExternalSourcesDraft.policyInput(
                ExternalSourcesDraft.EMPTY_POLICY_DRAFT.copy(
                    filter = ExternalPolicyFilterMode.Replace,
                    keywords = (1..33).joinToString("\n") { "k$it" },
                ),
            ),
        )
    }

    @Test fun trimsBlankIntervalsAndRejectsNonDecimalIntervalLiterals() {
        assertEquals(ExternalPolicy(), ExternalSourcesDraft.policyInput(ExternalSourcesDraft.EMPTY_POLICY_DRAFT.copy(interval = "   ")))
        assertEquals(
            ExternalPolicy(mode = "digest"),
            ExternalSourcesDraft.policyInput(ExternalSourcesDraft.EMPTY_POLICY_DRAFT.copy(mode = "digest", interval = "   ")),
        )
        assertEquals(
            ExternalPolicy(mode = "digest", digestIntervalMinutes = 45),
            ExternalSourcesDraft.policyInput(ExternalSourcesDraft.EMPTY_POLICY_DRAFT.copy(mode = "digest", interval = " 45 ")),
        )
        listOf("0x10", "1e2", "10.0", "+10", "0b11", "-5").forEach { bad ->
            assertNull(
                "Expected $bad to be rejected",
                ExternalSourcesDraft.policyInput(ExternalSourcesDraft.EMPTY_POLICY_DRAFT.copy(mode = "digest", interval = bad)),
            )
        }
    }

    @Test fun normalizesAliasedAndMixedCaseProvidersInReferenceDraftAndRefKey() {
        val feishu = ExternalSourcesDraft.referenceDraft(ExternalRef(provider = "feishu", channel = "2"))
        assertEquals("lark", feishu.provider)
        assertEquals("chat", feishu.container.kind)
        assertEquals("thread", feishu.item.kind)
        assertEquals(
            ExternalRef(provider = "lark", channel = "2", container = ExternalNode("chat", "oc_1")),
            ExternalSourcesDraft.referenceInput(
                feishu.copy(scope = ExternalReferenceScope.Container, container = feishu.container.copy(id = "oc_1")),
            ),
        )

        val email = ExternalSourcesDraft.referenceDraft(ExternalRef(provider = "email", channel = "mail-1"))
        assertEquals("mail", email.provider)
        assertEquals("mailbox", email.container.kind)
        assertEquals("thread", email.item.kind)

        val upper = ExternalSourcesDraft.referenceDraft(
            ExternalRef(
                provider = " GitHub ",
                container = ExternalNode(" Repository ", "example/web"),
                item = ExternalNode(" Pull_Request ", "7"),
            ),
        )
        assertEquals("github", upper.provider)
        assertEquals("repository", upper.container.kind)
        assertEquals("pull_request", upper.item.kind)

        assertEquals(
            ExternalSourcesDraft.refKey(ExternalRef("feishu", "2")),
            ExternalSourcesDraft.refKey(ExternalRef("lark", " 2 ")),
        )
        assertEquals(
            ExternalSourcesDraft.refKey(ExternalRef("email", "acct", container = ExternalNode("Mailbox", " INBOX "))),
            ExternalSourcesDraft.refKey(ExternalRef("mail", "acct", container = ExternalNode("mailbox", "INBOX"))),
        )
        assertEquals(
            ExternalSourcesDraft.refKey(ExternalRef("lark", "2", container = ExternalNode("chat", "   "))),
            ExternalSourcesDraft.refKey(ExternalRef("lark", "2")),
        )
        assertEquals("lark", ExternalSourcesDraft.externalProviderForConnector("feishu-bot"))
        assertEquals("lark", ExternalSourcesDraft.externalProviderForConnector("larkcli"))
        assertEquals("mail", ExternalSourcesDraft.externalProviderForConnector("email"))
    }

    @Test fun dedupesSummaryPreferringDeliveryRepoLinksAndFallsBackOnOlderHubs() = runBlocking {
        val repoRef = ExternalRef("github", container = ExternalNode("repository", "example/web"), item = ExternalNode("pull_request", "7"))
        val summary = ExternalBindingSummary(
            bindings = listOf(
                ExternalBindingMatch(repoRef, "todo", "t-1", source = "repository_link", repositoryRole = "reference", targetTitle = "PR 7", targetStatus = "open"),
                ExternalBindingMatch(repoRef, "todo", "t-1", source = "repository_link", repositoryRole = "delivery", targetTitle = ""),
                ExternalBindingMatch(repoRef, "todo", "t-1", source = "explicit", bindingId = "b-1", targetStatus = "open"),
                ExternalBindingMatch(repoRef, "todo", "t-1", source = "explicit", bindingId = "b-1", targetStatus = "open"),
            ),
            omittedDoneCount = 2,
            totalCount = 2,
            doneOnlySupported = false,
        )
        val normalized = ExternalSourcesDraft.normalizeExternalBindingSummary(summary)
        assertEquals(2, normalized.bindings.size)
        assertEquals("delivery", normalized.bindings[0].repositoryRole)
        assertEquals("PR 7", normalized.bindings[0].targetTitle)
        assertEquals("open", normalized.bindings[0].targetStatus)
        assertEquals(2, normalized.omittedDoneCount)
        assertFalse(normalized.doneOnlySupported)

        val stubApi = object : ExternalSourcesApi {
            val requestedRanges = mutableListOf<ExternalSummaryRange>()
            override suspend fun listBindings(targetKind: String?, targetId: String?, provider: String?, externalRef: ExternalRef?): List<ExternalBinding> = emptyList()
            override suspend fun saveBinding(input: ExternalBindingInput, id: String?): ExternalBinding = error("unused")
            override suspend fun deleteBinding(id: String) = Unit
            override suspend fun lookupBindings(externalRef: ExternalRef): ExternalBindingLookup = ExternalBindingLookup()
            override suspend fun bindingSummary(provider: String?, channel: String?, range: ExternalSummaryRange, window: ExternalSummaryWindow?): ExternalBindingSummary {
                requestedRanges.add(range)
                return when (range) {
                    ExternalSummaryRange.Finished -> ExternalBindingSummary(doneOnlySupported = false)
                    ExternalSummaryRange.All -> ExternalBindingSummary(
                        bindings = listOf(
                            ExternalBindingMatch(repoRef, "todo", "t-open", source = "explicit", bindingId = "b-open", targetStatus = "open"),
                            ExternalBindingMatch(repoRef, "todo", "t-done", source = "explicit", bindingId = "b-done", targetStatus = "completed"),
                            ExternalBindingMatch(repoRef, "todo", "t-cancel", source = "explicit", bindingId = "b-cancel", targetStatus = "cancelled"),
                        ),
                    )
                    else -> ExternalBindingSummary()
                }
            }
            override suspend fun readPolicy(externalRef: ExternalRef): ExternalScopedPolicy = ExternalScopedPolicy(externalRef)
            override suspend fun readPoliciesBatch(externalRefs: List<ExternalRef>): ExternalPolicyBatchReadResponse = ExternalPolicyBatchReadResponse()
            override suspend fun savePolicy(externalRef: ExternalRef, policy: ExternalPolicy): ExternalScopedPolicy = ExternalScopedPolicy(externalRef, policy)
            override suspend fun effectivePolicy(externalRef: ExternalRef, bindingId: String?): ExternalEffectivePolicy = ExternalEffectivePolicy(externalRef)
            override suspend fun directions(): List<ExternalDirectionInfo> = emptyList()
        }

        val finished = ExternalSourcesDraft.fetchFinishedBindingSummary(stubApi, provider = "github", channel = null, doneOnlySupported = true, window = ExternalSummaryWindow(5, 0))
        assertEquals(listOf(ExternalSummaryRange.Finished, ExternalSummaryRange.All), stubApi.requestedRanges)
        assertEquals(listOf("t-done", "t-cancel"), finished.bindings.map { it.targetId })
        assertEquals(ExternalTargetStatus.Completed, ExternalSourcesDraft.externalTargetStatus(finished.bindings[0]))
        assertEquals(ExternalTargetStatus.Cancelled, ExternalSourcesDraft.externalTargetStatus(finished.bindings[1]))
    }

    @Test fun channelChoicesDeduplicatesAccountsProvidersAndBindingRefs() {
        val choices = ExternalSourcesDraft.channelChoices(
            provider = "mail",
            accounts = listOf("acct-1" to "Work Mail"),
            refs = listOf(ExternalRef("mail", "acct-1"), ExternalRef("mail", "acct-2")),
            labelFor = { "${it.provider}:${it.channel.orEmpty()}" },
        )
        assertEquals(2, choices.size)
        assertEquals("Work Mail", choices[0].label)
        assertEquals("acct-2", choices[1].ref.channel)

        val defaultChoices = ExternalSourcesDraft.channelChoices(
            provider = null,
            accounts = emptyList(),
            refs = listOf(ExternalRef("lark", "2")),
            labelFor = { it.provider + (it.channel?.let { ch -> " · $ch" } ?: "") },
        )
        // mail without channel is excluded by channelInput; lark, github, subscription + lark · 2
        assertTrue(defaultChoices.any { it.ref.provider == "lark" && it.ref.channel == null })
        assertTrue(defaultChoices.any { it.ref.provider == "github" })
        assertTrue(defaultChoices.any { it.ref.provider == "subscription" })
        assertTrue(defaultChoices.any { it.ref.provider == "lark" && it.ref.channel == "2" })
        assertFalse(defaultChoices.any { it.ref.provider == "mail" && it.ref.channel == null })
    }
}
