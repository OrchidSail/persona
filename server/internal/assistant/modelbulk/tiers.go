package modelbulk

import (
	"maps"
	"slices"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// CloneTiers is tiers with every pointer and slice of each tier detached; nil stays nil.
func CloneTiers(tiers map[string]assistantwire.ModelTier) map[string]assistantwire.ModelTier {
	if tiers == nil {
		return nil
	}
	out := make(map[string]assistantwire.ModelTier, len(tiers))
	for name, tier := range tiers {
		if tier.Host != nil {
			tier.Host = new(*tier.Host)
		}
		tier.Candidates = slices.Clone(tier.Candidates)
		tier.Aliases = slices.Clone(tier.Aliases)
		out[name] = tier
	}
	return out
}

// MergeProfileTiers copies each profile's tiers in src over those in dst, detached, and returns dst (made when src
// has any).
func MergeProfileTiers(dst, src map[string]map[string]assistantwire.ModelTier) map[string]map[string]assistantwire.ModelTier {
	for pid, tiers := range src {
		if dst == nil {
			dst = map[string]map[string]assistantwire.ModelTier{}
		}
		if dst[pid] == nil {
			dst[pid] = map[string]assistantwire.ModelTier{}
		}
		maps.Copy(dst[pid], CloneTiers(tiers))
	}
	return dst
}

// RestoreTiers puts each tier of saved (what a bulk switch replaced) back into a profile's tiers: next is the
// profile's tiers after it, replaced what it overwrote (the tiers that were there, detached, never nil), and changed
// the names it changed, sorted. A tier already equal to its saved value is left as it is.
func RestoreTiers(tiers, saved map[string]assistantwire.ModelTier) (next, replaced map[string]assistantwire.ModelTier, changed []string) {
	next, replaced = maps.Clone(tiers), map[string]assistantwire.ModelTier{}
	if next == nil {
		next = map[string]assistantwire.ModelTier{}
	}
	for _, name := range slices.Sorted(maps.Keys(saved)) {
		cur, had := next[name]
		if had && cur.Equal(saved[name]) {
			continue
		}
		if had {
			replaced[name] = CloneTiers(map[string]assistantwire.ModelTier{name: cur})[name]
		}
		next[name] = saved[name]
		changed = append(changed, name)
	}
	return next, replaced, changed
}
