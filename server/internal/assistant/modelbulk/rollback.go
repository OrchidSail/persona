package modelbulk

import (
	"maps"
	"slices"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// ProfileImage is the durable before-image of a model profile or bulk switch, extended for v4 balanced mode
// (CreatedProfileID, PurposeFallbacks) and optional inline direction pin updates (DirectionPins).
type ProfileImage = assistantwire.ModelProfileImage

func cloneStringPtr(p *string) *string {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

// CloneLauncherModels deep-copies a LauncherModels struct.
func CloneLauncherModels(m assistantwire.LauncherModels) assistantwire.LauncherModels {
	return assistantwire.LauncherModels{
		Model:         cloneStringPtr(m.Model),
		SmallModel:    cloneStringPtr(m.SmallModel),
		SubagentModel: cloneStringPtr(m.SubagentModel),
		OpusModel:     cloneStringPtr(m.OpusModel),
		SonnetModel:   cloneStringPtr(m.SonnetModel),
		HaikuModel:    cloneStringPtr(m.HaikuModel),
		FableModel:    cloneStringPtr(m.FableModel),
		Effort:        cloneStringPtr(m.Effort),
	}
}

// CloneModelProfile detaches every mutable map, pointer, and slice of p.
func CloneModelProfile(p assistantwire.ModelProfile) assistantwire.ModelProfile {
	p.Purposes = maps.Clone(p.Purposes)
	if p.Launchers != nil {
		launchers := make(map[string]assistantwire.LauncherModels, len(p.Launchers))
		for name, fields := range p.Launchers {
			launchers[name] = CloneLauncherModels(fields)
		}
		p.Launchers = launchers
	}
	if p.Tiers != nil {
		tiers := make(map[string]assistantwire.ModelTier, len(p.Tiers))
		for name, tier := range p.Tiers {
			tier.Host = cloneStringPtr(tier.Host)
			tier.Candidates = slices.Clone(tier.Candidates)
			tier.Aliases = slices.Clone(tier.Aliases)
			tiers[name] = tier
		}
		p.Tiers = tiers
	}
	return p
}

// ClonePurposeFallbacksMap deep-copies a purpose fallback map.
func ClonePurposeFallbacksMap(m map[string][]assistantwire.PurposeFallbackBinding) map[string][]assistantwire.PurposeFallbackBinding {
	out := make(map[string][]assistantwire.PurposeFallbackBinding, len(m))
	for k, v := range m {
		out[k] = slices.Clone(v)
	}
	return out
}

// CloneProfileImage deep-copies img.
func CloneProfileImage(img ProfileImage) ProfileImage {
	out := img
	if img.Purposes != nil {
		out.Purposes = maps.Clone(img.Purposes)
	}
	if img.Launchers != nil {
		out.Launchers = make(map[string]assistantwire.LauncherModels, len(img.Launchers))
		for name, m := range img.Launchers {
			out.Launchers[name] = CloneLauncherModels(m)
		}
	}
	if img.ProfileTiers != nil {
		out.ProfileTiers = make(map[string]map[string]assistantwire.ModelTier, len(img.ProfileTiers))
		for pid, tiers := range img.ProfileTiers {
			out.ProfileTiers[pid] = CloneModelProfile(assistantwire.ModelProfile{Tiers: tiers}).Tiers
		}
	}
	if img.CreatedProfileIDs != nil {
		out.CreatedProfileIDs = slices.Clone(img.CreatedProfileIDs)
	}
	if img.PurposeFallbacks != nil {
		cp := ClonePurposeFallbacksMap(*img.PurposeFallbacks)
		out.PurposeFallbacks = &cp
	}
	if img.DirectionPins != nil {
		cp := maps.Clone(*img.DirectionPins)
		out.DirectionPins = &cp
	}
	return out
}

// ComposeRollbackImage folds the delta images from the top of stack down to targetIdx into one atomic restore image.
func ComposeRollbackImage(stack []ProfileImage, targetIdx int) ProfileImage {
	target := stack[targetIdx]
	out := ProfileImage{
		ID:        target.ID,
		Profile:   target.Profile,
		At:        target.At,
		Purposes:  map[string]assistantwire.ModelBinding{},
		Launchers: map[string]assistantwire.LauncherModels{},
		Redo:      target.Redo,
	}
	addCreated := func(id assistantwire.ModelProfileID) {
		if id == "" || slices.Contains(out.CreatedProfileIDs, id) {
			return
		}
		if out.CreatedProfileID == "" {
			out.CreatedProfileID = id
		}
		out.CreatedProfileIDs = append(out.CreatedProfileIDs, id)
	}
	for i := len(stack) - 1; i >= targetIdx; i-- {
		for cat, b := range stack[i].Purposes {
			out.Purposes[cat] = b
		}
		for name, m := range stack[i].Launchers {
			cur := out.Launchers[name]
			if m.Model != nil {
				cur.Model = cloneStringPtr(m.Model)
			}
			if m.SmallModel != nil {
				cur.SmallModel = cloneStringPtr(m.SmallModel)
			}
			if m.SubagentModel != nil {
				cur.SubagentModel = cloneStringPtr(m.SubagentModel)
			}
			if m.OpusModel != nil {
				cur.OpusModel = cloneStringPtr(m.OpusModel)
			}
			if m.SonnetModel != nil {
				cur.SonnetModel = cloneStringPtr(m.SonnetModel)
			}
			if m.HaikuModel != nil {
				cur.HaikuModel = cloneStringPtr(m.HaikuModel)
			}
			if m.FableModel != nil {
				cur.FableModel = cloneStringPtr(m.FableModel)
			}
			if m.Effort != nil {
				cur.Effort = cloneStringPtr(m.Effort)
			}
			out.Launchers[name] = cur
		}
		for pid, tiers := range stack[i].ProfileTiers {
			if out.ProfileTiers == nil {
				out.ProfileTiers = map[string]map[string]assistantwire.ModelTier{}
			}
			if out.ProfileTiers[pid] == nil {
				out.ProfileTiers[pid] = map[string]assistantwire.ModelTier{}
			}
			maps.Copy(out.ProfileTiers[pid], CloneModelProfile(assistantwire.ModelProfile{Tiers: tiers}).Tiers)
		}
		addCreated(stack[i].CreatedProfileID)
		for _, id := range stack[i].CreatedProfileIDs {
			addCreated(id)
		}
		if stack[i].PurposeFallbacks != nil {
			cp := ClonePurposeFallbacksMap(*stack[i].PurposeFallbacks)
			out.PurposeFallbacks = &cp
		}
		if stack[i].DirectionPins != nil {
			cp := maps.Clone(*stack[i].DirectionPins)
			out.DirectionPins = &cp
		}
	}
	return out
}

// FindRollbackIndex returns the index of id in stack (searching newest first; "" returns top).
func FindRollbackIndex(stack []ProfileImage, id, legacyID string) int {
	if len(stack) == 0 {
		return -1
	}
	if id == "" {
		return len(stack) - 1
	}
	for i := len(stack) - 1; i >= 0; i-- {
		eid := string(stack[i].ID)
		if eid == "" {
			eid = legacyID
		}
		if eid == id {
			return i
		}
	}
	return -1
}
