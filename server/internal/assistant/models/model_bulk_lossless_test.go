package models

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/modelbulk"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// losslessTierHost is balancedTierHost that also takes the notices a profile switch or rollback sends.
type losslessTierHost struct{ *balancedTierHost }

func (losslessTierHost) ProfileChanged(context.Context)        {}
func (losslessTierHost) Event(context.Context, map[string]any) {}

// newLosslessComponent is newBalancedTierComponent on losslessTierHost, with profile in use.
func newLosslessComponent(t *testing.T, profile ModelProfile) *Component {
	t.Helper()
	h := losslessTierHost{&balancedTierHost{launcherDefaultsHost: newLauncherDefaultsHost(t), spaceDefs: map[string]assistantwire.LaunchDefaultsInput{}}}
	h.store = platformtest.MemStore{}
	c := New(h)
	ctx := t.Context()
	if err := c.SaveModelRecord(ctx, "agent.new", 0, assistantwire.ModelBinding{Provider: "launcher.claude"}); err != nil {
		t.Fatal(err)
	}
	if err := h.store.PutSetting(ctx, ModelProfilesKey, ModelProfiles{Profiles: []ModelProfile{profile}}); err != nil {
		t.Fatal(err)
	}
	if err := h.store.PutSetting(ctx, ModelProfileStateKey, ModelProfileState{Active: profile.ID}); err != nil {
		t.Fatal(err)
	}
	return c
}

// A single-model switch over a balanced pool keeps the pool in one saved plan: made the first time, updated in place
// after that, never copied; an undo of the switch that made it takes it away again and puts the pool back; and while
// the saved plan is in use, the profile it was switched to from is where the next single-model switch goes.
func TestBulkSwitchSavesTheBalancedPlanOnce(t *testing.T) {
	pool := ModelTier{Launcher: "agy", Effort: "high", Balanced: true, Candidates: []TierCandidate{{Launcher: "agy", Effort: "high"}, {Launcher: "claude", Effort: "xhigh"}}}
	profile := balancedProfile()
	profile.Tiers["dev"] = pool
	c := newLosslessComponent(t, profile)
	h := modelBulkHost{c: c}
	ctx := t.Context()
	saved := modelbulk.SavedBalancedProfileID
	opts := modelbulk.BulkApplyOptions{
		ProfileID: "bal", Tiers: []assistantwire.ModelBulkTierWrite{{Tier: "dev", Launcher: "claude", Effort: "high"}},
		SaveBalancedProfile: true, SavedBalancedProfileID: saved, SaveBalancedProfileName: "Saved balanced plan",
	}
	apply := func(opts modelbulk.BulkApplyOptions) modelbulk.BulkApplyResult {
		t.Helper()
		unlock := h.LockModels()
		defer unlock()
		res, err := h.ApplyBulkChangesV4(ctx, "hub", "", opts)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	profiles := func() []ModelProfile {
		t.Helper()
		unlock := h.LockModels()
		defer unlock()
		ps, err := c.ModelProfilesLocked(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return ps.Profiles
	}
	find := func(id assistantwire.ModelProfileID) (ModelProfile, int) {
		ps := profiles()
		n, at := 0, -1
		for i, p := range ps {
			if p.ID == string(id) {
				n, at = n+1, i
			}
		}
		if at < 0 {
			return ModelProfile{}, 0
		}
		return ps[at], n
	}

	if res := apply(opts); !res.SavedBalancedProfileNew || res.ActiveProfileID != "bal" {
		t.Fatalf("first save: %+v", res)
	}
	plan, n := find(saved)
	if n != 1 || plan.Name != "Saved balanced plan" || !plan.Tiers["dev"].Equal(pool) || len(plan.Purposes) == 0 {
		t.Fatalf("saved plan %d× %+v", n, plan)
	}
	if work, _ := find("bal"); work.Tiers["dev"].Balanced || work.Tiers["dev"].Launcher != "claude" || work.Tiers["dev"].Effort != "high" {
		t.Fatalf("the switch did not write the single model: %+v", work.Tiers["dev"])
	}

	// Undo: the plan this switch made goes, the pool comes back.
	if _, err := c.RollbackModelProfile(ctx, ProfileActor{Kind: "hub"}); err != nil {
		t.Fatal(err)
	}
	if _, n := find(saved); n != 0 {
		t.Fatal("the undo left the plan its switch made")
	}
	if work, _ := find("bal"); !work.Tiers["dev"].Equal(pool) {
		t.Fatalf("the undo did not put the pool back: %+v", work.Tiers["dev"])
	}

	// Twice: one plan, updated in place.
	apply(opts)
	other := pool
	other.Candidates = []TierCandidate{{Launcher: "agy", Effort: "high"}, {Launcher: "codex", Effort: "medium"}}
	unlock := h.LockModels()
	ps, err := c.ModelProfilesLocked(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ps.Profiles[slices.IndexFunc(ps.Profiles, func(p ModelProfile) bool { return p.ID == "bal" })].Tiers["dev"] = other
	if err := c.host.Store().PutSetting(ctx, ModelProfilesKey, ps); err != nil {
		t.Fatal(err)
	}
	unlock()
	if res := apply(opts); res.SavedBalancedProfileNew {
		t.Fatalf("the second save made a new plan: %+v", res)
	}
	if plan, n := find(saved); n != 1 || !plan.Tiers["dev"].Equal(other) {
		t.Fatalf("second save: %d× %+v", n, plan.Tiers["dev"])
	}

	// The saved plan in use: the next single-model switch goes back to bal.
	unlock = h.LockModels()
	none, err := h.SavedBalancedPlan(ctx)
	unlock()
	if err != nil || !none.Exists || none.ReturnProfileID != "" {
		t.Fatalf("plan not in use: %+v %v", none, err)
	}
	if _, err := c.ApplyModelProfile(ctx, string(saved), ProfileActor{Kind: "hub"}); err != nil {
		t.Fatal(err)
	}
	unlock = h.LockModels()
	back, err := h.SavedBalancedPlan(ctx)
	unlock()
	if err != nil || back.ReturnProfileID != "bal" || back.ReturnProfileName != "Balanced" || len(back.ReturnTiers) != 2 {
		t.Fatalf("plan in use: %+v %v", back, err)
	}
	res := apply(modelbulk.BulkApplyOptions{ProfileID: "bal", ActivateProfile: true,
		Tiers: []assistantwire.ModelBulkTierWrite{{Tier: "dev", Launcher: "codex", Effort: "medium"}}})
	if res.ActiveProfileID != "bal" {
		t.Fatalf("activate: %+v", res)
	}
	if plan, _ := find(saved); !plan.Tiers["dev"].Equal(other) {
		t.Fatalf("switching away wrote over the saved plan: %+v", plan.Tiers["dev"])
	}
}

// The levels a tier write may use come from what the model catalog says the model takes.
func TestTierEffortLevelsFollowTheModel(t *testing.T) {
	c, hh := newBalancedTierComponent(t, nil)
	ctx := t.Context()
	catalog := []proto.ProviderModel{{ID: "m-default", Efforts: []string{"low", "medium", "high"}}, {ID: "m-plain", NoEffort: true}, {ID: "m-any"}}
	// A catalog synced just now: no background gateway refresh starts during the test.
	if err := hh.store.PutSetting(ctx, LaunchersManagedKey, []StoredLauncher{{ManagedLauncher: proto.ManagedLauncher{
		Name: "gw", Agent: "claude", BaseURL: "https://gw.example", Model: "m-default", Models: catalog,
	}, GatewayCatalog: &gatewayModelCatalog{Models: catalog, SyncedAt: time.Now().UTC()}}}); err != nil {
		t.Fatal(err)
	}
	h := modelBulkHost{c: c}
	for _, tc := range []struct {
		model string
		want  []string
		none  bool
	}{
		{"", []string{"low", "medium", "high"}, false},
		{"m-plain", nil, true},
		{"m-any", proto.EffortLevels, false},
	} {
		levels, none := h.TierEffortLevels(ctx, "gw", tc.model)
		if none != tc.none || !slices.Equal(levels, tc.want) {
			t.Errorf("%q: %v none=%v, want %v none=%v", tc.model, levels, none, tc.want, tc.none)
		}
	}
}
