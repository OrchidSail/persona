package models

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/modelbulk"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// tierSnapshots is p's tiers as modelbulk plans them, by name.
func (h modelBulkHost) tierSnapshots(ctx context.Context, p ModelProfile) []assistantwire.ModelBulkTierSnapshot {
	providers := h.c.ModelProviders(ctx)
	out := make([]assistantwire.ModelBulkTierSnapshot, 0, len(p.Tiers))
	for _, name := range slices.Sorted(maps.Keys(p.Tiers)) {
		t := p.Tiers[name]
		var cands []assistantwire.ModelBindingSummary
		for _, cand := range t.List() {
			cands = append(cands, h.c.BindingSummary(assistantwire.ModelBinding{Provider: LauncherProvider(cand.Launcher), Model: cand.Model, Effort: cand.Effort}, providers))
		}
		out = append(out, assistantwire.ModelBulkTierSnapshot{
			Tier: assistantwire.ModelTierName(name), Launcher: t.Launcher, MultiCandidate: len(t.Candidates) > 1,
			Balanced: t.Balanced, CandidatePolicy: t.CandidatePolicy, Candidates: cands,
			Current: h.c.BindingSummary(assistantwire.ModelBinding{Provider: LauncherProvider(t.Launcher), Model: t.Model, Effort: t.Effort}, providers),
		})
	}
	return out
}

// TierEffortLevels is the thinking levels a tier on launcher takes with model (the launcher's default model for ""):
// the levels a tier check accepts for the launcher's agent (Codex's own words for Codex), narrowed to what the model
// catalog says the model takes. A model the catalog marks as taking none reports none.
func (h modelBulkHost) TierEffortLevels(ctx context.Context, launcher, model string) ([]string, bool) {
	var provider *ModelProvider
	providers := h.c.ModelProviders(ctx)
	if i := slices.IndexFunc(providers, func(p ModelProvider) bool { return p.ID == LauncherProvider(launcher) }); i >= 0 {
		provider = &providers[i]
	}
	vocab := proto.EffortLevels
	agent := h.c.LauncherAgent(ctx, h.c.host.Settings(ctx).machineID, launcher)
	if provider != nil {
		agent = cmp.Or(provider.Agent, agent)
	}
	if AssistantKind(agent) == "codex" {
		vocab = proto.CodexEffortLevels
	}
	if provider == nil {
		return vocab, false
	}
	model = strings.TrimSpace(cmp.Or(model, provider.Model))
	if proto.IsOrchestratorModelID(model) {
		return nil, true
	}
	trimmed := strings.TrimSpace(proto.TrimModelWindow(model))
	for _, m := range provider.Models {
		if !strings.EqualFold(m.ID, model) && !strings.EqualFold(strings.TrimSpace(proto.TrimModelWindow(m.ID)), trimmed) {
			continue
		}
		if m.NoEffort {
			return nil, true
		}
		known := m.AllEfforts
		if len(known) == 0 {
			known = m.Efforts
		}
		if len(known) > 0 {
			return proto.ProjectEfforts(known, vocab), false
		}
		break
	}
	if known := provider.ModelEfforts[model]; len(known) > 0 {
		return proto.ProjectEfforts(known, vocab), false
	}
	return vocab, false
}

// SavedBalancedPlan says whether the saved balanced plan exists and, while it is the profile in use, which profile
// it was switched to from: the latest switch or rollback into it whose source profile still exists.
func (h modelBulkHost) SavedBalancedPlan(ctx context.Context) (assistantwire.ModelSavedBalancedPlan, error) {
	var out assistantwire.ModelSavedBalancedPlan
	state, err := h.c.ReadModelProfileState(ctx)
	if err != nil {
		return out, err
	}
	ps, err := h.c.ModelProfilesLocked(ctx)
	if err != nil {
		return out, err
	}
	saved := string(modelbulk.SavedBalancedProfileID)
	out.Exists = slices.ContainsFunc(ps.Profiles, func(p ModelProfile) bool { return p.ID == saved })
	if !out.Exists || state.Active != saved {
		return out, nil
	}
	for i := len(state.Events) - 1; i >= 0; i-- {
		e := state.Events[i]
		if e.To != saved || e.From == "" || e.From == saved {
			continue
		}
		if pi := slices.IndexFunc(ps.Profiles, func(p ModelProfile) bool { return p.ID == e.From }); pi >= 0 {
			p := ps.Profiles[pi]
			out.ReturnProfileID, out.ReturnProfileName, out.ReturnTiers = assistantwire.ModelProfileID(p.ID), p.Name, h.tierSnapshots(ctx, p)
		}
		break
	}
	return out, nil
}

// saveBalancedProfile copies profile from (its tiers as they are before this switch's writes, the purposes and launcher
// models as they are now) into the saved balanced plan, replacing it in place or adding it. It reports whether it
// saved and whether the plan is new.
func (h modelBulkHost) saveBalancedProfile(ctx context.Context, ps *ModelProfiles, from assistantwire.ModelProfileID, opts modelbulk.BulkApplyOptions, now time.Time) (bool, bool, error) {
	fi := slices.IndexFunc(ps.Profiles, func(p ModelProfile) bool { return p.ID == string(from) })
	if fi < 0 {
		return false, false, nil
	}
	purposes, launchers, _, err := h.c.CaptureModels(ctx)
	if err != nil {
		return false, false, err
	}
	src := modelbulk.CloneModelProfile(ps.Profiles[fi])
	plan := ModelProfile{
		ID: string(opts.SavedBalancedProfileID), Name: cmp.Or(opts.SaveBalancedProfileName, "Saved balanced plan"),
		Description: opts.SaveBalancedProfileDesc, Purposes: purposes, Launchers: launchers, Tiers: src.Tiers, UpdatedAt: now,
	}
	if si := slices.IndexFunc(ps.Profiles, func(p ModelProfile) bool { return p.ID == plan.ID }); si >= 0 {
		ps.Profiles[si] = plan
		return true, false, nil
	}
	ps.Profiles = append(ps.Profiles, plan)
	return true, true, nil
}
