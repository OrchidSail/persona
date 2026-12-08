package models

import (
	"context"
	"maps"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// Balanced default tier: when the profile in use has a balanced tier (a cross-family fair headroom pool with at
// least two candidates), a start that names no tier, launcher, model, runtime or channel, and has no direction pin or
// space default, goes to that pool instead of the agent.new binding. Callers then never need a prompt to steer them
// into filling `tier`: the pool's own pacing (PickTierCandidate) spreads the work and the pick is recorded as usual.

// balancedTierPreference is the order tiers are tried in; any other balanced tier follows in name order.
var balancedTierPreference = []string{"dev", "standard", "coding", "core"}

// DefaultBalancedTier is the tier an untiered start falls into in the profile in use, "" when it has no balanced
// tier with two or more candidates (the profile is not in balanced mode).
func (c *Component) DefaultBalancedTier(ctx context.Context) string {
	p, _, err := c.ActiveModelProfile(ctx)
	if err != nil || p == nil {
		return ""
	}
	return balancedDefaultTierOf(p)
}

// balancedDefaultTierOf is DefaultBalancedTier for profile p.
func balancedDefaultTierOf(p *ModelProfile) string {
	ok := func(name string) bool {
		t, found := p.Tiers[name]
		return found && t.Balanced && len(t.List()) >= 2
	}
	for _, name := range balancedTierPreference {
		if ok(name) {
			return name
		}
	}
	for _, name := range slices.Sorted(maps.Keys(p.Tiers)) {
		if ok(name) {
			return name
		}
	}
	return ""
}

// autoBalancedPreset is the tier ResolveLaunch fills into a draft that chose nothing itself: only when the draft
// names no preset, launcher, model, runtime or channel, the space (or a direction pin) sets no launcher or model,
// model defaults are not skipped, and the start is not a read-only side start (a review) outside task dispatch.
func (c *Component) autoBalancedPreset(ctx context.Context, req LaunchResolveReq, draft assistantwire.LaunchDraftInput, space assistantwire.LaunchDefaultsInput) string {
	if strings.TrimSpace(draft.Preset) != "" || strings.TrimSpace(draft.Launcher) != "" || strings.TrimSpace(draft.Model) != "" ||
		strings.TrimSpace(draft.Runtime) != "" || strings.TrimSpace(draft.Channel) != "" ||
		strings.TrimSpace(space.Launcher) != "" || strings.TrimSpace(space.Model) != "" || req.SkipModelDefaults ||
		(draft.ReadonlyWork && !req.TaskDispatch) {
		return ""
	}
	return c.DefaultBalancedTier(ctx)
}

// TaskStartLauncher is the launcher a queued task would start on machine, judged the way ResolveLaunch will start
// it: its own launcher; else its tier's pick; else direction dir's pinned launcher or space's dispatch-default
// launcher ("" for none); else, in balanced mode, the default balanced tier's pick; else the agent.new default.
func (c *Component) TaskStartLauncher(ctx context.Context, launcher, tier, machine, dir, space string) (string, error) {
	if launcher != "" {
		return c.StartLauncher(ctx, launcher), nil
	}
	if tier == "" {
		if dir = strings.TrimSpace(dir); dir != "" {
			if pin, ok := c.DirectionModelPin(ctx, dir); ok {
				if l, ok := strings.CutPrefix(string(pin.Provider), "launcher."); ok && l != "" {
					return l, nil
				}
			}
		}
		if space != "" {
			if defs := c.host.SpaceDispatchDefaults(ctx, space); defs.Launcher != "" || defs.Model != "" {
				return c.StartLauncher(ctx, defs.Launcher), nil
			}
		}
		tier = c.DefaultBalancedTier(ctx)
	}
	if tier != "" {
		pick, err := c.PickTierCandidate(ctx, tier, TierFacts{Machine: machine})
		if err != nil {
			return "", err
		}
		return c.StartLauncher(ctx, pick.Tier.Launcher), nil
	}
	return c.StartLauncher(ctx, ""), nil
}
