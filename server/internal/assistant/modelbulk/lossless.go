package modelbulk

import (
	"context"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// A one-click switch is meant to be quick and to lose nothing. Two things make it so:
//
//   - The thinking-level ladder: a tier the request names no effort for keeps its own level while the new model still
//     takes it, else gets its rung of the ladder (core deep, dev medium-high, economy light) in the levels the new
//     model takes, so core / dev / economy never collapse into one level.
//   - The saved balanced plan: a single-model switch that replaces a balanced pool tier first copies the profile as it
//     was into one saved profile (SavedBalancedProfileID, updated in place, never copied again), so switching to it
//     brings the pool back; tiers_mode keep_balanced leaves the pools alone instead.

// SavedBalancedProfileID is the one profile a single-model switch keeps the balanced pool it replaces in.
const SavedBalancedProfileID assistantwire.ModelProfileID = "balanced-saved"

// TierEffortHost is the optional host surface that tells which thinking levels a launcher's model takes.
type TierEffortHost interface {
	// TierEffortLevels is the levels launcher's model (its default model when model is "") takes, weakest first, and
	// whether the model takes none at all. A model the catalog does not know gets the launcher's whole vocabulary.
	TierEffortLevels(ctx context.Context, launcher, model string) (levels []string, none bool)
}

// SavedBalancedHost is the optional host surface SwitchAll reads the saved balanced plan through.
type SavedBalancedHost interface {
	SavedBalancedPlan(ctx context.Context) (assistantwire.ModelSavedBalancedPlan, error)
}

// The ladders, strongest preference first. A rung the model does not take is passed over.
var (
	deepEffortLadder  = []string{"xhigh", "high", "max", "ultra", "medium", "low", "minimal"}
	midEffortLadder   = []string{"high", "medium", "xhigh", "low", "max", "minimal"}
	lightEffortLadder = []string{"low", "medium", "minimal", "high"}
	// otherEffortLadder is for a tier whose name says nothing about depth: the middle of the scale.
	otherEffortLadder = []string{"medium", "high", "low", "xhigh", "minimal", "max"}
)

// effortLadder is tier's rungs by what its name (or a usual older name) says about depth.
func effortLadder(tier assistantwire.ModelTierName) []string {
	switch strings.ToLower(strings.TrimSpace(string(tier))) {
	case "core", "strong", "deep", "heavy", "max":
		return deepEffortLadder
	case "dev", "standard", "default", "normal":
		return midEffortLadder
	case "economy", "eco", "fast", "cheap", "light", "lite", "quick", "mini":
		return lightEffortLadder
	}
	return otherEffortLadder
}

// isBalancedPool reports whether tier is a balanced pacing pool: balanced, or several candidates paced.
func isBalancedPool(tier assistantwire.ModelBulkTierSnapshot) bool {
	return tier.Balanced || (tier.MultiCandidate && tier.CandidatePolicy != assistantwire.CandidatePolicyOrdered)
}

// normalizeTiersMode reads the request's tiers_mode: "" is all, keep and preserve_balanced are keep_balanced.
func normalizeTiersMode(raw assistantwire.ModelSwitchTiersMode) (assistantwire.ModelSwitchTiersMode, bool) {
	switch strings.ToLower(strings.TrimSpace(string(raw))) {
	case "", string(assistantwire.ModelSwitchTiersAll):
		return assistantwire.ModelSwitchTiersAll, true
	case string(assistantwire.ModelSwitchTiersKeepBalanced), "keep", "preserve_balanced":
		return assistantwire.ModelSwitchTiersKeepBalanced, true
	}
	return "", false
}

func (c *Component) tierEffortLevels(ctx context.Context, launcher, model string) ([]string, bool) {
	if eh, ok := c.host.(TierEffortHost); ok {
		return eh.TierEffortLevels(ctx, launcher, model)
	}
	return proto.EffortLevels, false
}

// tierEffort is the thinking level a write gives tier on launcher/model when the request names none: was (the tier's
// own) while the model takes it, else the first rung of the tier's ladder the model takes, else "" (the launcher's
// default, as for a model that takes no level). Every level is checked by the host's tier check first, so nothing it
// would refuse is written.
func (c *Component) tierEffort(ctx context.Context, tier assistantwire.ModelTierName, launcher, model, was string) (string, error) {
	levels, none := c.tierEffortLevels(ctx, launcher, model)
	if none {
		return "", nil
	}
	tries := make([]string, 0, 8)
	if was = strings.TrimSpace(was); was != "" {
		tries = append(tries, was)
	}
	for _, e := range append(tries, effortLadder(tier)...) {
		if !slices.Contains(levels, e) {
			continue
		}
		code, _, err := c.host.ValidateTierTarget(ctx, tier, launcher, model, e)
		if err != nil {
			return "", err
		}
		if code == "" {
			return e, nil
		}
	}
	return "", nil
}

// poolCandidateEffort is the level a pool tier's candidate on launcher had: that launcher's own candidate's, else the
// tier's first candidate's.
func poolCandidateEffort(tier assistantwire.ModelBulkTierSnapshot, provider assistantwire.ModelProviderID) string {
	for _, cand := range tier.Candidates {
		if cand.Provider == provider && cand.Effort != "" {
			return cand.Effort
		}
	}
	return tier.Current.Effort
}
