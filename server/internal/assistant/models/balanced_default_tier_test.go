package models

import (
	"context"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/launch/launchadapt"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// balancedTierHost is a hub with a settings store, one space whose dispatch defaults the test sets, and no computers
// (machine "" so availability is not judged on a launcher list).
type balancedTierHost struct {
	*launcherDefaultsHost
	spaceDefs map[string]assistantwire.LaunchDefaultsInput
}

func (h *balancedTierHost) SpaceDispatchDefaults(_ context.Context, space string) assistantwire.LaunchDefaultsInput {
	return h.spaceDefs[space]
}

func (h *balancedTierHost) Store() platform.Store {
	return &h.store
}

func (*balancedTierHost) NodeSessionsWhere(string, func(*proto.Session) bool) ([]proto.Session, int) {
	return nil, 0
}

func (*balancedTierHost) GatewayPool(context.Context, string) (GatewayQuotaPool, bool) {
	return GatewayQuotaPool{}, false
}

func (*balancedTierHost) AdmissionLauncherGroups(context.Context) ([]LauncherGroup, bool) {
	return nil, false
}

func (*balancedTierHost) LauncherNow(context.Context) string {
	return ""
}

func (*balancedTierHost) LogicalLiveTarget(string) (string, string, bool) {
	return "", "", false
}

func (*balancedTierHost) PhysicalDeviceLayer() DeviceLayer {
	return nil
}

func (*balancedTierHost) PlacementCandidate(context.Context, string, *int) {
}

func (*balancedTierHost) PlacementHit(context.Context, string, string, i18n.Args) {
}

func (*balancedTierHost) PlacementReason(context.Context, string) {
}

func (*balancedTierHost) SameMachine(a, b string) bool {
	return a == b
}

func (*balancedTierHost) Standalone() bool {
	return false
}

func (*balancedTierHost) Logf(string, ...any) {
}

func (*balancedTierHost) AgentStartListTimeout() time.Duration {
	return time.Second
}

func (*balancedTierHost) TaskStartTimeout() time.Duration {
	return time.Second
}

func (*balancedTierHost) LimitOfTurn(sess proto.Session) proto.Session {
	return sess
}

func (*balancedTierHost) LatestTurnError(proto.Session) (string, string) {
	return "", ""
}

func (*balancedTierHost) MissingCode(string) string {
	return ""
}

func (*balancedTierHost) TransientStartErr(error) bool {
	return false
}

func (*balancedTierHost) LogicalRefusal(context.Context, string) error {
	return nil
}

func (*balancedTierHost) ConversationMachine(_ context.Context, _, machine string) string {
	return machine
}

func (*balancedTierHost) MachineByName(context.Context, string) (assistantwire.Device, bool) {
	return assistantwire.Device{}, false
}

func (*balancedTierHost) AgyNodeConfigureCall(context.Context, string) (devicewire.NodeCall, bool) {
	return devicewire.NodeCall{}, false
}

func (*balancedTierHost) TaskModelBaseline(context.Context, string) (assistantwire.ModelBinding, error) {
	return assistantwire.ModelBinding{}, nil
}

func (*balancedTierHost) WithRequestDevices(ctx context.Context, _ ...assistantwire.Device) context.Context {
	return ctx
}

func (*balancedTierHost) AssistantDefaultLauncher(context.Context) string {
	return ""
}

func (*balancedTierHost) MachinePending(context.Context, string) bool {
	return false
}

func (*balancedTierHost) MainMachine(context.Context) string {
	return ""
}

func (*balancedTierHost) FleetOn() bool {
	return false
}

func (*balancedTierHost) SavedLauncher(context.Context) (string, bool) {
	return "", false
}

func (*balancedTierHost) SavedEffectiveLauncher(context.Context) (string, bool) {
	return "", false
}

func pair(a, b string) []TierCandidate {
	return []TierCandidate{{Launcher: a}, {Launcher: b}}
}

// balancedProfile is the "balanced use (agy + claude)" profile: the given tiers balanced over two candidates, plus a
// single-candidate core that is never a pool.
func balancedProfile(balanced ...string) ModelProfile {
	tiers := map[string]ModelTier{"core": {Launcher: "claude"}}
	for _, name := range balanced {
		tiers[name] = ModelTier{Launcher: "agy", Balanced: true, Candidates: pair("agy", "claude")}
	}
	return ModelProfile{ID: "bal", Name: "Balanced", Tiers: tiers}
}

func newBalancedTierComponent(t *testing.T, profile *ModelProfile) (*Component, *balancedTierHost) {
	t.Helper()
	h := &balancedTierHost{launcherDefaultsHost: newLauncherDefaultsHost(t), spaceDefs: map[string]assistantwire.LaunchDefaultsInput{}}
	h.store = platformtest.MemStore{}
	c := New(h)
	ctx := t.Context()
	if err := c.SaveModelRecord(ctx, "agent.new", 0, assistantwire.ModelBinding{Provider: "launcher.claude"}); err != nil {
		t.Fatal(err)
	}
	if profile != nil {
		if err := h.store.PutSetting(ctx, ModelProfilesKey, ModelProfiles{Profiles: []ModelProfile{*profile}}); err != nil {
			t.Fatal(err)
		}
		if err := h.store.PutSetting(ctx, ModelProfileStateKey, ModelProfileState{Active: profile.ID}); err != nil {
			t.Fatal(err)
		}
	}
	return c, h
}

// The default pool is dev, else standard, coding, core, else the first balanced tier by name; a tier counts only when
// it is balanced and lists two or more candidates.
func TestBalancedDefaultTierPriority(t *testing.T) {
	one := ModelTier{Launcher: "agy", Balanced: true}
	unbalanced := ModelTier{Launcher: "agy", Candidates: pair("agy", "claude")}
	for _, tc := range []struct {
		name  string
		tiers map[string]ModelTier
		want  string
	}{
		{"dev first", balancedProfile("dev", "standard", "coding", "zz").Tiers, "dev"},
		{"standard without dev", balancedProfile("standard", "coding").Tiers, "standard"},
		{"coding without dev or standard", balancedProfile("coding", "aa").Tiers, "coding"},
		{"core when it is the pool", map[string]ModelTier{"core": {Balanced: true, Candidates: pair("agy", "claude")}, "aa": {Balanced: true, Candidates: pair("agy", "claude")}}, "core"},
		{"first by name otherwise", balancedProfile("research", "bulk").Tiers, "bulk"},
		{"one candidate is no pool", map[string]ModelTier{"dev": one, "standard": {Balanced: true, Candidates: pair("agy", "claude")}}, "standard"},
		{"two candidates without balanced is no pool", map[string]ModelTier{"dev": unbalanced}, ""},
		{"no tiers", map[string]ModelTier{}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := balancedDefaultTierOf(&ModelProfile{Tiers: tc.tiers}); got != tc.want {
				t.Fatalf("balancedDefaultTierOf = %q, want %q", got, tc.want)
			}
		})
	}
}

// DefaultBalancedTier reads the profile in use: none, or one in no balanced mode, gives "".
func TestDefaultBalancedTierActiveProfile(t *testing.T) {
	if c, _ := newBalancedTierComponent(t, nil); c.DefaultBalancedTier(t.Context()) != "" {
		t.Fatal("no profile in use must give no pool")
	}
	plain := ModelProfile{ID: "plain", Tiers: map[string]ModelTier{"dev": {Launcher: "claude", Candidates: pair("claude", "codex")}}}
	if c, _ := newBalancedTierComponent(t, &plain); c.DefaultBalancedTier(t.Context()) != "" {
		t.Fatal("a profile without balanced tiers must give no pool")
	}
	p := balancedProfile("dev", "standard")
	if c, _ := newBalancedTierComponent(t, &p); c.DefaultBalancedTier(t.Context()) != "dev" {
		t.Fatal("balanced profile must give dev")
	}
}

// Only a start that chose nothing joins the pool: an explicit launcher, model, runtime, channel or tier, a space (or
// direction pin) launcher or model, skipped model defaults, and a read-only side start all keep their own path.
func TestAutoBalancedPresetPrecedence(t *testing.T) {
	p := balancedProfile("dev")
	c, _ := newBalancedTierComponent(t, &p)
	ctx := t.Context()
	none := assistantwire.LaunchDefaultsInput{}
	for _, tc := range []struct {
		name  string
		req   LaunchResolveReq
		draft assistantwire.LaunchDraftInput
		space assistantwire.LaunchDefaultsInput
		want  string
	}{
		{"empty draft joins the pool", LaunchResolveReq{}, assistantwire.LaunchDraftInput{Machine: "m1"}, none, "dev"},
		{"task dispatch joins the pool", LaunchResolveReq{TaskDispatch: true}, assistantwire.LaunchDraftInput{}, none, "dev"},
		{"read-only task dispatch joins the pool", LaunchResolveReq{TaskDispatch: true}, assistantwire.LaunchDraftInput{ReadonlyWork: true}, none, "dev"},
		{"effort alone joins the pool", LaunchResolveReq{}, assistantwire.LaunchDraftInput{Effort: "high"}, none, "dev"},
		{"explicit tier", LaunchResolveReq{}, assistantwire.LaunchDraftInput{Preset: "core"}, none, ""},
		{"explicit launcher", LaunchResolveReq{}, assistantwire.LaunchDraftInput{Launcher: "codex"}, none, ""},
		{"explicit model", LaunchResolveReq{}, assistantwire.LaunchDraftInput{Model: "m"}, none, ""},
		{"explicit runtime", LaunchResolveReq{}, assistantwire.LaunchDraftInput{Runtime: "claude"}, none, ""},
		{"explicit channel", LaunchResolveReq{}, assistantwire.LaunchDraftInput{Channel: "gw"}, none, ""},
		{"direction pin or space launcher", LaunchResolveReq{}, assistantwire.LaunchDraftInput{}, assistantwire.LaunchDefaultsInput{Launcher: "codex"}, ""},
		{"space model", LaunchResolveReq{}, assistantwire.LaunchDraftInput{}, assistantwire.LaunchDefaultsInput{Model: "m"}, ""},
		{"space effort alone joins the pool", LaunchResolveReq{}, assistantwire.LaunchDraftInput{}, assistantwire.LaunchDefaultsInput{Effort: "low"}, "dev"},
		{"skipped model defaults", LaunchResolveReq{SkipModelDefaults: true}, assistantwire.LaunchDraftInput{}, none, ""},
		{"read-only review", LaunchResolveReq{}, assistantwire.LaunchDraftInput{ReadonlyWork: true}, none, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := c.autoBalancedPreset(ctx, tc.req, tc.draft, tc.space); got != tc.want {
				t.Fatalf("autoBalancedPreset = %q, want %q", got, tc.want)
			}
		})
	}
	plain := ModelProfile{ID: "plain", Tiers: map[string]ModelTier{"dev": {Launcher: "claude"}}}
	off, _ := newBalancedTierComponent(t, &plain)
	if got := off.autoBalancedPreset(ctx, LaunchResolveReq{TaskDispatch: true}, assistantwire.LaunchDraftInput{}, none); got != "" {
		t.Fatalf("non-balanced mode filled tier %q; an untiered start must stay on agent.new", got)
	}
}

// headroomRanker stands in for the scorer's pacing: it takes the usable candidate with the most remaining headroom
// in a balanced pool and records what it was asked.
type headroomRanker struct {
	headroom map[string]int
	seen     []TierRankInput
}

func (r *headroomRanker) rank(_ context.Context, in TierRankInput) (int, string, bool) {
	r.seen = append(r.seen, in)
	best := -1
	for i, ch := range in.Checks {
		if ch.Available && (best < 0 || r.headroom[ch.Launcher] > r.headroom[in.Checks[best].Launcher]) {
			best = i
		}
	}
	return best, "headroom", best >= 0
}

// The pick an untiered start gets in balanced mode is the default pool's, paced by headroom, and carries what
// model_routing records (profile, tier, candidate, balanced).
func TestDefaultBalancedTierPickPacesByHeadroom(t *testing.T) {
	p := balancedProfile("dev", "standard")
	c, _ := newBalancedTierComponent(t, &p)
	ctx := t.Context()
	r := &headroomRanker{headroom: map[string]int{"agy": 10, "claude": 60}}
	c.SetTierRank(r.rank)
	tier := c.DefaultBalancedTier(ctx)
	pick, err := c.PickTierCandidate(ctx, tier, TierFacts{TaskDispatch: true})
	if err != nil {
		t.Fatal(err)
	}
	if pick.Name != "dev" || !pick.Balanced || pick.Profile != "bal" || !pick.Active || pick.Of != 2 || pick.Tier.Launcher != "claude" || pick.Candidate != 1 {
		t.Fatalf("pick = %+v; want dev's claude candidate (more headroom) in the active balanced profile", pick)
	}
	if len(r.seen) != 1 || !r.seen[0].Balanced || r.seen[0].Tier != "dev" {
		t.Fatalf("ranker saw %+v; want one balanced dev pool", r.seen)
	}
	r.headroom = map[string]int{"agy": 80, "claude": 5}
	if pick, err = c.PickTierCandidate(ctx, tier, TierFacts{TaskDispatch: true}); err != nil || pick.Tier.Launcher != "agy" {
		t.Fatalf("pick = %+v, %v; want agy once it has more headroom", pick, err)
	}
}

// fallbackTaskLauncher's judgement (TaskStartLauncher) follows ResolveLaunch's order: own launcher, own tier, a
// direction pin, the space defaults, the balanced default pool, then agent.new.
func TestTaskStartLauncherFollowsResolveOrder(t *testing.T) {
	p := balancedProfile("dev")
	c, h := newBalancedTierComponent(t, &p)
	ctx := t.Context()
	c.SetTierRank((&headroomRanker{headroom: map[string]int{"agy": 90, "claude": 1}}).rank)
	if err := c.SetDirectionModelPin(ctx, assistantwire.DirectionModelPin{DirectionID: "dir-pinned", Provider: "launcher.codex", Model: "gpt"}); err != nil {
		t.Fatal(err)
	}
	h.spaceDefs["space-codex"] = assistantwire.LaunchDefaultsInput{Launcher: "codex"}
	h.spaceDefs["space-effort"] = assistantwire.LaunchDefaultsInput{Effort: "high"}
	for _, tc := range []struct {
		name                                string
		launcher, tier, machine, dir, space string
		want                                string
	}{
		{"own launcher", "codex", "", "", "dir-pinned", "", "codex"},
		{"own tier", "", "core", "", "", "", "claude"},
		{"direction pin", "", "", "", "dir-pinned", "space-codex", "codex"},
		{"space launcher", "", "", "", "", "space-codex", "codex"},
		{"space effort only: balanced pool", "", "", "", "", "space-effort", "agy"},
		{"unpinned direction: balanced pool", "", "", "", "dir-free", "", "agy"},
		{"nothing: balanced pool", "", "", "", "", "", "agy"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := c.TaskStartLauncher(ctx, tc.launcher, tc.tier, tc.machine, tc.dir, tc.space)
			if err != nil || got != tc.want {
				t.Fatalf("TaskStartLauncher = %q, %v; want %q", got, err, tc.want)
			}
		})
	}
	plain := ModelProfile{ID: "plain", Tiers: map[string]ModelTier{"dev": {Launcher: "codex"}}}
	off, _ := newBalancedTierComponent(t, &plain)
	if got, err := off.TaskStartLauncher(ctx, "", "", "", "", ""); err != nil || got != "claude" {
		t.Fatalf("non-balanced untiered task = %q, %v; want the agent.new launcher claude", got, err)
	}
}

// ResolveLaunch, the one pipeline every start goes through, fills the default pool into an untiered draft in balanced
// mode and returns its pick for model_routing; an explicit launcher or a non-balanced profile gets no pick.
func TestResolveLaunchUntieredJoinsBalancedPool(t *testing.T) {
	p := balancedProfile("dev")
	c, _ := newBalancedTierComponent(t, &p)
	ctx := t.Context()
	c.SetTierRank((&headroomRanker{headroom: map[string]int{"agy": 90, "claude": 1}}).rank)
	resolve := func(c *Component, draft assistantwire.LaunchDraftInput) *TierPick {
		t.Helper()
		_, pick, err := c.ResolveLaunch(ctx, LaunchResolveReq{Draft: draft, DraftFn: launchadapt.DraftFromTaskPlan,
			AllowUnlistedMachine: true, TaskDispatch: true})
		if err != nil {
			t.Logf("resolve %+v: %v", draft, err)
		}
		return pick
	}
	if pick := resolve(c, assistantwire.LaunchDraftInput{}); pick == nil || pick.Name != "dev" || !pick.Balanced || pick.Tier.Launcher != "agy" {
		t.Fatalf("untiered pick = %+v; want the balanced dev pool's agy candidate", pick)
	}
	if pick := resolve(c, assistantwire.LaunchDraftInput{Launcher: "claude"}); pick != nil {
		t.Fatalf("explicit launcher got pick %+v; want none", pick)
	}
	if pick := resolve(c, assistantwire.LaunchDraftInput{Preset: "core"}); pick == nil || pick.Name != "core" || pick.Balanced {
		t.Fatalf("explicit tier pick = %+v; want core", pick)
	}
	plain := ModelProfile{ID: "plain", Tiers: map[string]ModelTier{"dev": {Launcher: "codex"}}}
	off, _ := newBalancedTierComponent(t, &plain)
	if pick := resolve(off, assistantwire.LaunchDraftInput{}); pick != nil {
		t.Fatalf("non-balanced untiered start got pick %+v; want agent.new with no tier", pick)
	}
}
