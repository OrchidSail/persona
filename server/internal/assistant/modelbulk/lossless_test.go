package modelbulk_test

import (
	"context"
	"net/http"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/modelbulk"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// losslessHost is a v4 host that knows each model's thinking levels and keeps a saved balanced plan.
type losslessHost struct {
	*fakeV4Host

	levels   map[string][]string // by launcher/model ("" the launcher's default model)
	noEffort map[string]bool
	refuse   map[string]bool // launcher/model/effort the host's tier check refuses

	plan  assistantwire.ModelSavedBalancedPlan
	saves int
}

func newLosslessHost() *losslessHost {
	h := &losslessHost{fakeV4Host: newFakeV4Host(), levels: map[string][]string{}, noEffort: map[string]bool{}, refuse: map[string]bool{}}
	h.activeProfileID, h.activeProfile = "work", "Work"
	h.tiers = []assistantwire.ModelBulkTierSnapshot{
		{Tier: "core", Launcher: "claude", Current: assistantwire.ModelBindingSummary{Provider: "launcher.claude", Model: "claude-opus-4-6", Effort: "xhigh"}},
		{Tier: "dev", Launcher: "claude", Current: assistantwire.ModelBindingSummary{Provider: "launcher.claude", Model: "claude-sonnet-4-6", Effort: "high"}},
		{Tier: "economy", Launcher: "claude", Current: assistantwire.ModelBindingSummary{Provider: "launcher.claude", Model: "claude-haiku-4-5", Effort: "low"}},
		{Tier: "review", Launcher: "claude", Current: assistantwire.ModelBindingSummary{Provider: "launcher.claude", Model: "claude-sonnet-4-6"}},
	}
	return h
}

func (h *losslessHost) TierEffortLevels(_ context.Context, launcher, model string) ([]string, bool) {
	key := launcher + "/" + model
	if h.noEffort[key] {
		return nil, true
	}
	if l, ok := h.levels[key]; ok {
		return l, false
	}
	return proto.EffortLevels, false
}

func (h *losslessHost) ValidateTierTarget(ctx context.Context, tier assistantwire.ModelTierName, launcher, model, effort string) (assistantwire.ModelBulkSkipCode, string, error) {
	if effort != "" && h.refuse[launcher+"/"+model+"/"+effort] {
		return assistantwire.ModelBulkSkipIncompatible, "effort refused", nil
	}
	if levels, none := h.TierEffortLevels(ctx, launcher, model); effort != "" && (none || !slices.Contains(levels, effort)) {
		return assistantwire.ModelBulkSkipIncompatible, "effort not taken", nil
	}
	return h.fakeHost.ValidateTierTarget(ctx, tier, launcher, model, effort)
}

func (h *losslessHost) SavedBalancedPlan(context.Context) (assistantwire.ModelSavedBalancedPlan, error) {
	return h.plan, nil
}

func (h *losslessHost) ApplyBulkChangesV4(ctx context.Context, actorKind, actorName string, opts modelbulk.BulkApplyOptions) (modelbulk.BulkApplyResult, error) {
	res, err := h.fakeV4Host.ApplyBulkChangesV4(ctx, actorKind, actorName, opts)
	if opts.SaveBalancedProfile {
		h.saves++
		res.SavedBalancedProfileNew = !h.plan.Exists
		h.plan.Exists = true
	}
	return res, err
}

func tierEfforts(changes []assistantwire.ModelBulkTierChange) map[assistantwire.ModelTierName]string {
	out := map[assistantwire.ModelTierName]string{}
	for _, c := range changes {
		out[c.Tier] = c.After.Effort
	}
	return out
}

func writeEfforts(writes []assistantwire.ModelBulkTierWrite) map[assistantwire.ModelTierName]string {
	out := map[assistantwire.ModelTierName]string{}
	for _, w := range writes {
		out[w.Tier] = w.Effort
	}
	return out
}

func sameEfforts(a, b map[assistantwire.ModelTierName]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if w, ok := b[k]; !ok || w != v {
			return false
		}
	}
	return true
}

// A switch that names no effort keeps each tier's own level where the new model takes it and puts the rest on the
// tier's rung of the ladder; the preview shows exactly what the apply writes; a named effort still applies to all.
func TestSwitchAllKeepsTheThinkingLadder(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name   string
		setup  func(h *losslessHost)
		req    assistantwire.ModelSwitchAllRequest
		want   map[assistantwire.ModelTierName]string
		writes bool
	}{
		{
			name: "every level kept, a tier without one on the middle rung",
			req:  assistantwire.ModelSwitchAllRequest{Provider: "launcher.codex", Model: "gpt-5.4"},
			want: map[assistantwire.ModelTierName]string{"core": "xhigh", "dev": "high", "economy": "low", "review": "medium"},
		},
		{
			name: "a model with fewer levels: core steps down its ladder, never to dev's level by accident",
			setup: func(h *losslessHost) {
				h.levels["codex/gpt-5.4-mini"] = []string{"minimal", "low", "medium", "high"}
			},
			req:  assistantwire.ModelSwitchAllRequest{Provider: "launcher.codex", Model: "gpt-5.4-mini"},
			want: map[assistantwire.ModelTierName]string{"core": "high", "dev": "high", "economy": "low", "review": "medium"},
		},
		{
			name: "a level the host refuses is passed over",
			setup: func(h *losslessHost) {
				h.refuse["codex/gpt-5.4/xhigh"] = true
			},
			req:  assistantwire.ModelSwitchAllRequest{Provider: "launcher.codex", Model: "gpt-5.4"},
			want: map[assistantwire.ModelTierName]string{"core": "high", "dev": "high", "economy": "low", "review": "medium"},
		},
		{
			name: "a tier with no level of its own gets its rung",
			setup: func(h *losslessHost) {
				for i := range h.tiers {
					h.tiers[i].Current.Effort = ""
				}
			},
			req:  assistantwire.ModelSwitchAllRequest{Provider: "launcher.codex", Model: "gpt-5.4"},
			want: map[assistantwire.ModelTierName]string{"core": "xhigh", "dev": "high", "economy": "low", "review": "medium"},
		},
		{
			name: "a model that takes no level gets none",
			setup: func(h *losslessHost) {
				h.noEffort["codex/gpt-5.4-plain"] = true
			},
			req:  assistantwire.ModelSwitchAllRequest{Provider: "launcher.codex", Model: "gpt-5.4-plain"},
			want: map[assistantwire.ModelTierName]string{"core": "", "dev": "", "economy": "", "review": ""},
		},
		{
			name: "a named effort applies to every tier",
			req:  assistantwire.ModelSwitchAllRequest{Provider: "launcher.codex", Model: "gpt-5.4", Effort: "medium"},
			want: map[assistantwire.ModelTierName]string{"core": "medium", "dev": "medium", "economy": "medium", "review": "medium"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newLosslessHost()
			if tc.setup != nil {
				tc.setup(h)
			}
			comp := modelbulk.New(h)
			req := tc.req
			req.IncludeTiers, req.DryRun = true, true
			preview, status, err := comp.SwitchAll(ctx, req, "device", "Web")
			if err != nil || status != http.StatusOK {
				t.Fatalf("preview: %d %v", status, err)
			}
			if got := tierEfforts(preview.Tiers); !sameEfforts(got, tc.want) {
				t.Fatalf("preview efforts %v, want %v", got, tc.want)
			}
			if h.applyV4Cnt != 0 {
				t.Fatal("the preview wrote")
			}
			req.DryRun = false
			if _, status, err := comp.SwitchAll(ctx, req, "device", "Web"); err != nil || status != http.StatusOK {
				t.Fatalf("apply: %d %v", status, err)
			}
			if got := writeEfforts(h.lastApplyV4.Tiers); !sameEfforts(got, tc.want) {
				t.Fatalf("written efforts %v, want %v (the preview showed something else)", got, tc.want)
			}
		})
	}
}

// Balanced mode: each source with no effort of its own keeps the level its launcher had in the pool, else the rung.
func TestBalancedSwitchKeepsEachCandidatesLevel(t *testing.T) {
	h := newLosslessHost()
	h.tiers = []assistantwire.ModelBulkTierSnapshot{{
		Tier: "core", Launcher: "claude", MultiCandidate: true, Balanced: true,
		Current: assistantwire.ModelBindingSummary{Provider: "launcher.claude", Effort: "max"},
		Candidates: []assistantwire.ModelBindingSummary{
			{Provider: "launcher.claude", Effort: "max"},
			{Provider: "launcher.codex", Effort: "ultra"},
		},
	}, {
		Tier: "economy", Launcher: "claude", Current: assistantwire.ModelBindingSummary{Provider: "launcher.claude"},
	}}
	h.levels["codex/gpt-5.4"] = proto.CodexEffortLevels
	res, status, err := modelbulk.New(h).SwitchAll(context.Background(), assistantwire.ModelSwitchAllRequest{
		Mode:    assistantwire.ModelSwitchModeBalanced,
		Sources: []assistantwire.ModelSwitchTarget{{Provider: "launcher.claude"}, {Provider: "launcher.codex", Model: "gpt-5.4"}},
		DryRun:  true,
	}, "device", "Web")
	if err != nil || status != http.StatusOK || len(res.Tiers) != 2 {
		t.Fatalf("balanced preview: %d %v %+v", status, err, res.Tiers)
	}
	want := map[assistantwire.ModelTierName][]string{"core": {"max", "ultra"}, "economy": {"low", "low"}}
	for _, tc := range res.Tiers {
		var got []string
		for _, c := range tc.AfterCandidates {
			got = append(got, c.Effort)
		}
		if !slices.Equal(got, want[tc.Tier]) || tc.After.Effort != want[tc.Tier][0] {
			t.Errorf("%s candidates %v (after %q), want %v", tc.Tier, got, tc.After.Effort, want[tc.Tier])
		}
	}
}

func poolTiers() []assistantwire.ModelBulkTierSnapshot {
	return []assistantwire.ModelBulkTierSnapshot{
		{
			Tier: "core", Launcher: "agy", MultiCandidate: true, Balanced: true,
			Current: assistantwire.ModelBindingSummary{Provider: "launcher.agy", Effort: "high"},
			Candidates: []assistantwire.ModelBindingSummary{
				{Provider: "launcher.agy", Effort: "high"}, {Provider: "launcher.claude", Effort: "xhigh"},
			},
		},
		{
			Tier: "dev", Launcher: "agy", MultiCandidate: true,
			Current: assistantwire.ModelBindingSummary{Provider: "launcher.agy", Effort: "medium"},
			Candidates: []assistantwire.ModelBindingSummary{
				{Provider: "launcher.agy", Effort: "medium"}, {Provider: "launcher.claude", Effort: "high"},
			},
		},
		{
			Tier: "economy", Launcher: "claude",
			Current: assistantwire.ModelBindingSummary{Provider: "launcher.claude", Model: "claude-haiku-4-5", Effort: "low"},
		},
	}
}

func skipCodes(res assistantwire.ModelSwitchAllResponse) map[assistantwire.ModelTierName]assistantwire.ModelBulkSkipCode {
	out := map[assistantwire.ModelTierName]assistantwire.ModelBulkSkipCode{}
	for _, s := range res.Skipped {
		if s.Tier != "" {
			out[s.Tier] = s.Code
		}
	}
	return out
}

// A single model replacing balanced pools keeps them in one saved plan: the preview says so, the apply asks for it, a
// second switch updates the same plan instead of adding another.
func TestSingleSwitchSavesTheBalancedPlan(t *testing.T) {
	h := newLosslessHost()
	h.providers["launcher.agy"] = fakeProvider{name: "Antigravity", isLauncher: true, defaultModel: "gemini-3-pro"}
	h.tiers = poolTiers()
	comp := modelbulk.New(h)
	ctx := context.Background()
	req := assistantwire.ModelSwitchAllRequest{Provider: "launcher.claude", Model: "claude-opus-4-6", IncludeTiers: true, DryRun: true}

	preview, status, err := comp.SwitchAll(ctx, req, "device", "Web")
	if err != nil || status != http.StatusOK {
		t.Fatalf("preview: %d %v", status, err)
	}
	if preview.SavedBalancedProfileID != modelbulk.SavedBalancedProfileID || !preview.SavedBalancedProfileNew ||
		preview.SavedBalancedProfileName == "" || preview.TiersMode != assistantwire.ModelSwitchTiersAll || len(preview.Tiers) != 3 {
		t.Fatalf("preview: %+v", preview)
	}
	if got := tierEfforts(preview.Tiers); !sameEfforts(got, map[assistantwire.ModelTierName]string{"core": "high", "dev": "medium", "economy": "low"}) {
		t.Fatalf("efforts %v", got)
	}
	if h.saves != 0 {
		t.Fatal("the preview saved")
	}

	req.DryRun = false
	applied, _, err := comp.SwitchAll(ctx, req, "device", "Web")
	if err != nil || !applied.Applied || !h.lastApplyV4.SaveBalancedProfile || h.lastApplyV4.SavedBalancedProfileID != modelbulk.SavedBalancedProfileID ||
		h.lastApplyV4.ProfileID != "work" || h.lastApplyV4.ActivateProfile || !applied.SavedBalancedProfileNew || applied.RollbackID == "" {
		t.Fatalf("apply: %+v opts %+v err %v", applied, h.lastApplyV4, err)
	}

	again, _, err := comp.SwitchAll(ctx, req, "device", "Web")
	if err != nil || again.SavedBalancedProfileID != modelbulk.SavedBalancedProfileID || again.SavedBalancedProfileNew || h.saves != 2 {
		t.Fatalf("a second switch made another plan: %+v saves=%d err=%v", again, h.saves, err)
	}

	// No pool replaced, nothing saved.
	h.tiers = poolTiers()[2:]
	plain, _, err := comp.SwitchAll(ctx, assistantwire.ModelSwitchAllRequest{Provider: "launcher.codex", IncludeTiers: true}, "device", "Web")
	if err != nil || plain.SavedBalancedProfileID != "" || h.lastApplyV4.SaveBalancedProfile {
		t.Fatalf("a switch with no pool saved a plan: %+v err %v", plain, err)
	}
}

// tiers_mode keep_balanced leaves the pools and switches the rest; anything else is refused.
func TestSingleSwitchKeepBalancedTiersMode(t *testing.T) {
	ctx := context.Background()
	for _, mode := range []assistantwire.ModelSwitchTiersMode{"keep_balanced", "keep", "preserve_balanced", " KEEP_BALANCED "} {
		h := newLosslessHost()
		h.providers["launcher.agy"] = fakeProvider{name: "Antigravity", isLauncher: true}
		h.tiers = poolTiers()
		res, status, err := modelbulk.New(h).SwitchAll(ctx, assistantwire.ModelSwitchAllRequest{
			Provider: "launcher.codex", Model: "gpt-5.4", IncludeTiers: true, TiersMode: mode,
		}, "device", "Web")
		if err != nil || status != http.StatusOK {
			t.Fatalf("%q: %d %v", mode, status, err)
		}
		codes := skipCodes(res)
		if codes["core"] != assistantwire.ModelBulkSkipBalancedKept || codes["dev"] != assistantwire.ModelBulkSkipBalancedKept ||
			len(res.Tiers) != 1 || res.Tiers[0].Tier != "economy" || res.TiersMode != assistantwire.ModelSwitchTiersKeepBalanced {
			t.Fatalf("%q: tiers %+v skipped %v", mode, res.Tiers, codes)
		}
		if res.SavedBalancedProfileID != "" || h.lastApplyV4.SaveBalancedProfile || len(h.lastApplyV4.Tiers) != 1 || len(h.lastApplyV4.Purposes) == 0 {
			t.Fatalf("%q: kept pools still saved or wrote them: %+v", mode, h.lastApplyV4)
		}
	}
	if _, status, err := modelbulk.New(newLosslessHost()).SwitchAll(ctx, assistantwire.ModelSwitchAllRequest{
		Provider: "launcher.codex", IncludeTiers: true, TiersMode: "half", DryRun: true,
	}, "device", "Web"); err == nil || status != http.StatusBadRequest {
		t.Fatalf("an unknown tiers_mode: %d %v", status, err)
	}
	// Balanced mode ignores it.
	h := newLosslessHost()
	h.tiers = poolTiers()[2:]
	if res, status, err := modelbulk.New(h).SwitchAll(ctx, assistantwire.ModelSwitchAllRequest{
		Mode: assistantwire.ModelSwitchModeBalanced, TiersMode: "keep_balanced", DryRun: true,
		Sources: []assistantwire.ModelSwitchTarget{{Provider: "launcher.claude"}, {Provider: "launcher.codex"}},
	}, "device", "Web"); err != nil || status != http.StatusOK || res.TiersMode != "" || len(res.Tiers) != 1 {
		t.Fatalf("balanced mode with tiers_mode: %d %v %+v", status, err, res)
	}
}

// The saved plan in use is never written over: the switch moves to the profile it came from, or, with none, keeps the
// pools and still switches the rest.
func TestSingleSwitchFromTheSavedPlan(t *testing.T) {
	ctx := context.Background()
	h := newLosslessHost()
	h.providers["launcher.agy"] = fakeProvider{name: "Antigravity", isLauncher: true}
	h.activeProfileID, h.activeProfile, h.tiers = modelbulk.SavedBalancedProfileID, "Saved balanced plan", poolTiers()
	h.plan = assistantwire.ModelSavedBalancedPlan{Exists: true, ReturnProfileID: "work", ReturnProfileName: "Work", ReturnTiers: []assistantwire.ModelBulkTierSnapshot{
		{Tier: "core", Launcher: "claude", Current: assistantwire.ModelBindingSummary{Provider: "launcher.claude", Model: "claude-opus-4-6", Effort: "xhigh"}},
		{Tier: "dev", Launcher: "claude", Current: assistantwire.ModelBindingSummary{Provider: "launcher.claude", Model: "claude-opus-4-6", Effort: "high"}},
	}}
	comp := modelbulk.New(h)
	req := assistantwire.ModelSwitchAllRequest{Provider: "launcher.codex", Model: "gpt-5.4", IncludeTiers: true, DryRun: true}
	preview, _, err := comp.SwitchAll(ctx, req, "device", "Web")
	if err != nil || !preview.LeftSavedBalancedProfile || preview.ActiveProfileID != "work" || preview.ActiveProfileName != "Work" ||
		preview.SavedBalancedProfileID != "" || len(preview.Tiers) != 2 || !preview.RollbackAvailable {
		t.Fatalf("preview: %+v err %v", preview, err)
	}
	if got := tierEfforts(preview.Tiers); !sameEfforts(got, map[assistantwire.ModelTierName]string{"core": "xhigh", "dev": "high"}) {
		t.Fatalf("efforts %v", got)
	}
	req.DryRun = false
	res, _, err := comp.SwitchAll(ctx, req, "device", "Web")
	if err != nil || !res.Applied || !h.lastApplyV4.ActivateProfile || h.lastApplyV4.ProfileID != "work" || h.lastApplyV4.SaveBalancedProfile || res.ActiveProfileID != "work" {
		t.Fatalf("apply: %+v opts %+v err %v", res, h.lastApplyV4, err)
	}

	// Already on the target everywhere: switching back to work is still a change.
	h.plan.ReturnTiers = nil
	h.purposes = newLosslessHost().purposes
	for _, p := range h.purposes {
		p.effective = assistantwire.ModelBindingSummary{Provider: "launcher.codex", ProviderName: "Codex", Model: "gpt-5.4"}
		p.hasOverride = false
	}
	idle, _, err := comp.SwitchAll(ctx, assistantwire.ModelSwitchAllRequest{Provider: "launcher.codex", Model: "gpt-5.4", IncludeTiers: true}, "device", "Web")
	if err != nil || !idle.Applied || !h.lastApplyV4.ActivateProfile {
		t.Fatalf("activation alone: %+v err %v", idle, err)
	}

	// No profile to go back to: the pools stay, the single tier switches.
	h2 := newLosslessHost()
	h2.providers["launcher.agy"] = fakeProvider{name: "Antigravity", isLauncher: true}
	h2.activeProfileID, h2.tiers = modelbulk.SavedBalancedProfileID, poolTiers()
	h2.plan = assistantwire.ModelSavedBalancedPlan{Exists: true}
	kept, _, err := modelbulk.New(h2).SwitchAll(ctx, assistantwire.ModelSwitchAllRequest{Provider: "launcher.codex", Model: "gpt-5.4", IncludeTiers: true}, "device", "Web")
	codes := skipCodes(kept)
	if err != nil || kept.LeftSavedBalancedProfile || kept.TiersMode != assistantwire.ModelSwitchTiersKeepBalanced ||
		codes["core"] != assistantwire.ModelBulkSkipBalancedKept || codes["dev"] != assistantwire.ModelBulkSkipBalancedKept ||
		len(h2.lastApplyV4.Tiers) != 1 || h2.lastApplyV4.SaveBalancedProfile || h2.lastApplyV4.ActivateProfile {
		t.Fatalf("no return profile: %+v opts %+v err %v", kept, h2.lastApplyV4, err)
	}
}
