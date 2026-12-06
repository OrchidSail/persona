package modelbulk

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// BalancedUnknownHeadroomPenalty is the neutral fallback penalty added to windowless
// pay-as-you-go candidates inside a balanced pacing pool. It matches the upper bound of
// the headroom curve (scoreMu = 30.0 at H = 0), so any healthy windowed subscription with
// remaining headroom > 0 is preferred first, while windowless APIs automatically absorb
// overflow once windowed quotas are exhausted or unavailable.
const BalancedUnknownHeadroomPenalty = 30.0

// UniqueProfileID returns base if unused among existing profile IDs, else base-2, base-3, ...
// Always conforms to modelProfileID (^[a-z0-9][a-z0-9_-]{0,31}$).
func UniqueProfileID(existing []string, base string) assistantwire.ModelProfileID {
	base = strings.ToLower(strings.TrimSpace(base))
	if base == "" {
		base = "balanced"
	}
	if !slices.Contains(existing, base) {
		return assistantwire.ModelProfileID(base)
	}
	for n := 2; n < 1000; n++ {
		cand := base + "-" + strconv.Itoa(n)
		if !slices.Contains(existing, cand) {
			return assistantwire.ModelProfileID(cand)
		}
	}
	return assistantwire.ModelProfileID(base + "-x")
}

// ResidentConversationInfo represents the main conversation, background supervisor, or a resident direction lead
// for smooth preview and immediate handoff planning.
type ResidentConversationInfo = assistantwire.ModelSwitchResidentInfo

// BulkApplyOptions carries all atomic mutations produced by SwitchAll v4.
type BulkApplyOptions = assistantwire.ModelBulkApplyOptions

// BulkApplyResult reports what an atomic SwitchAll v4 apply wrote.
type BulkApplyResult = assistantwire.ModelBulkApplyResult

// SwitchV4Host is the extended host interface implemented by the assistant service for v4 one-click switching.
type SwitchV4Host interface {
	SwitchSourcesHost
	DirectionPinsHost
	BatchHost
	ListResidentConversations(ctx context.Context) ([]ResidentConversationInfo, error)
	ApplyBulkChangesV4(ctx context.Context, actorKind, actorName string, opts BulkApplyOptions) (BulkApplyResult, error)
	IsDirectAPIFallbackCallable(ctx context.Context, provider assistantwire.ModelProviderID, model, effort string) bool
	SourceNotLoggedIn(ctx context.Context, provider assistantwire.ModelProviderID) bool
}
