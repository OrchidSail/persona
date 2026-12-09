package settings

import (
	"context"
	"encoding/json"
	"errors"
	"iter"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	approvalops "github.com/nwverse/persona/server/internal/approval"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

type tierTestHost struct {
	*platformtest.FakeBase
	revision int64
	paths    []string
}

func (h *tierTestHost) ReadTierProfiles(ctx context.Context, _ string) (int64, []assistantwire.ModelProfile, error) {
	var profiles []assistantwire.ModelProfile
	_, err := h.Store().Setting(ctx, "model_profiles", &profiles)
	return h.revision, profiles, err
}

func (h *tierTestHost) ListTierProfiles(ctx context.Context) (string, []assistantwire.ModelProfile, error) {
	_, profiles, err := h.ReadTierProfiles(ctx, "")
	return "economy", profiles, err
}

func (h *tierTestHost) SaveTierProfiles(ctx context.Context, _ bool, edit func(int64, []assistantwire.ModelProfile, time.Time) ([]string, error)) (string, error) {
	revision, profiles, err := h.ReadTierProfiles(ctx, "")
	if err != nil {
		return "", err
	}
	paths, err := edit(revision, profiles, time.Now())
	if err != nil {
		return "", err
	}
	if err := h.Store().PutSetting(ctx, "model_profiles", profiles); err != nil {
		return "", err
	}
	h.revision++
	h.paths = paths
	return "economy", nil
}

func (h *tierTestHost) CheckEditedTiers(context.Context, map[string]assistantwire.ModelTier, string, *assistantwire.ModelTier) error {
	return nil
}

func (h *tierTestHost) ManagedTierLaunchers(context.Context) iter.Seq2[string, bool] {
	return maps.All(map[string]bool{"fast": true, "connection": false})
}

func (h *tierTestHost) ComputerTierLaunchers(_ context.Context, refresh bool) []string {
	if refresh {
		return []string{"codex"}
	}
	return nil
}

func (h *tierTestHost) TierPermissionModes(context.Context, string) []string {
	return []string{"auto"}
}

func TestModelTiersSetting(t *testing.T) {
	h := &tierTestHost{FakeBase: platformtest.NewBase(t), revision: 1}
	profiles := []assistantwire.ModelProfile{
		{ID: "economy", Name: "Economy", Tiers: map[string]assistantwire.ModelTier{"dev": {Launcher: "claude", Aliases: []string{"standard"}}}},
		{ID: "performance", Name: "Performance"},
	}
	ctx := t.Context()
	if err := h.Store().PutSetting(ctx, "model_profiles", profiles); err != nil {
		t.Fatal(err)
	}
	prepare := func(value string) *TierProposal {
		t.Helper()
		p, err := PrepareTierEdit(ctx, h, json.RawMessage(value))
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	apply := func(p *TierProposal) string {
		t.Helper()
		text, err := p.Apply(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return text
	}

	for _, bad := range []string{
		`{"tier":"review","launcher":"does-not-exist"}`, `{"tier":"review","launcher":"connection"}`,
		`{"tier":"review"}`, `{"tier":"Review","launcher":"fast"}`,
		`{"tier":"review","launcher":"fast","colour":"red"}`, `{"tier":"review","remove":true,"launcher":"fast"}`,
	} {
		if _, err := PrepareTierEdit(ctx, h, json.RawMessage(bad)); err == nil {
			t.Errorf("prepared invalid edit %s", bad)
		}
	}
	add := prepare(`{"tier":"review","launcher":"fast","model":"m-review","effort":"high","description":"Code review","permission_mode":"auto"}`)
	for _, want := range []string{"Economy · review", "Performance · review", "fast · m-review · high · auto — Code review"} {
		if card := add.CardText(i18n.En); !strings.Contains(card, want) {
			t.Errorf("card %q lacks %q", card, want)
		}
	}
	if _, current, err := h.ReadTierProfiles(ctx, ""); err != nil || len(current[0].Tiers) != 1 || len(current[1].Tiers) != 0 {
		t.Fatalf("preview changed the saved profiles: %v, %v", current, err)
	}
	if text := apply(add); !strings.Contains(text, "economy, performance") ||
		!slices.Equal(h.paths, []string{"economy.tiers.review", "performance.tiers.review"}) {
		t.Fatalf("applied edit: %q, paths %v", text, h.paths)
	}
	apply(prepare(`{"tier":"review","description":"Careful review","profiles":["economy"]}`))
	switchLauncher := prepare(`{"tier":"review","launcher":"codex","profiles":["performance"]}`)
	want := assistantwire.ModelTier{Launcher: "codex", Description: "Code review"}
	if got := switchLauncher.ProfilesAfter()["performance"].Tiers["review"]; !got.Equal(want) {
		t.Fatalf("new launcher kept a prior candidate's options: %+v", got)
	}
	apply(switchLauncher)
	if got := prepare(`{"tier":"review","launcher":"codex","profiles":["performance"]}`).Summary(); !strings.Contains(got, "Nothing to change") {
		t.Fatalf("same value: %q", got)
	}
	if _, err := PrepareTierEdit(ctx, h, json.RawMessage(`{"tier":"bulk","model":"m-fast"}`)); err == nil || !strings.Contains(err.Error(), "give its launcher") {
		t.Fatalf("missing launcher: %v", err)
	}
	remove := prepare(`{"tier":"review","remove":true}`)
	apply(prepare(`{"tier":"standard","description":"Default work","profiles":["economy"]}`))
	if _, err := remove.Apply(ctx); !errors.Is(err, approvalops.ErrStale) {
		t.Fatalf("stale removal: %v", err)
	}
	out, err := ListModelTiers(ctx, h)
	if err != nil || !strings.Contains(out, "Careful review") || !strings.Contains(out, "codex") {
		t.Fatalf("stale removal or partial edit changed the wrong profiles: %q, %v", out, err)
	}
	if text := apply(prepare(`{"tier":"review","remove":true}`)); !strings.Contains(text, "Removed") {
		t.Fatalf("remove: %q", text)
	}
	out, err = ListModelTiers(ctx, h)
	if err != nil || !strings.Contains(out, "- Economy (economy), in use:\n  - @dev = claude — Default work (also answers to standard)") ||
		!strings.Contains(out, "- Performance (performance): no tiers") {
		t.Fatalf("list: %q, %v", out, err)
	}
}

// TestModelTiersSettingBalanced: persona_settings model_profiles.tiers reads and writes a tier's balanced pool, keeps it
// when an edit leaves balanced out, and refuses a balanced pool that cannot pace.
func TestModelTiersSettingBalanced(t *testing.T) {
	h := &tierTestHost{FakeBase: platformtest.NewBase(t), revision: 1}
	pool := []assistantwire.TierCandidate{{Launcher: "agy", Model: "gemini-3-pro", Effort: "high"}, {Launcher: "claude", Model: "claude-opus-4-6", Effort: "xhigh"}}
	core := assistantwire.ModelTier{Launcher: "agy", Model: "gemini-3-pro", Effort: "high", Candidates: pool, Balanced: true}
	profiles := []assistantwire.ModelProfile{{ID: "economy", Name: "Economy", Tiers: map[string]assistantwire.ModelTier{
		"core": core,
		"dev":  {Launcher: "claude", Model: "claude-sonnet-4-6", Effort: "high"},
	}}}
	ctx := t.Context()
	if err := h.Store().PutSetting(ctx, "model_profiles", profiles); err != nil {
		t.Fatal(err)
	}
	prepare := func(value string) *TierProposal {
		t.Helper()
		p, err := PrepareTierEdit(ctx, h, json.RawMessage(value))
		if err != nil {
			t.Fatalf("%s: %v", value, err)
		}
		return p
	}
	apply := func(value string) {
		t.Helper()
		if _, err := prepare(value).Apply(ctx); err != nil {
			t.Fatalf("%s: %v", value, err)
		}
	}
	tier := func(name string) assistantwire.ModelTier {
		t.Helper()
		_, current, err := h.ReadTierProfiles(ctx, "")
		if err != nil {
			t.Fatal(err)
		}
		return current[0].Tiers[name]
	}

	out, err := ListModelTiers(ctx, h)
	if err != nil || !strings.Contains(out, "core = agy · gemini-3-pro · high / claude · claude-opus-4-6 · xhigh [balanced pool]") ||
		strings.Contains(out, "dev = claude · claude-sonnet-4-6 · high [balanced pool]") {
		t.Fatalf("get does not mark the balanced pool: %q, %v", out, err)
	}

	// Left out, balanced keeps the tier's own.
	apply(`{"tier":"core","description":"Hard problems"}`)
	if got := tier("core"); !got.Balanced || got.Description != "Hard problems" {
		t.Fatalf("an edit without balanced changed it: %+v", got)
	}

	// Cleared, then set again: the card says what changes, and the value round-trips.
	off := prepare(`{"tier":"core","balanced":false}`)
	if card := off.CardText(i18n.En); !strings.Contains(card, "balanced pool") {
		t.Fatalf("the card does not show the balanced pool being cleared: %q", card)
	}
	if _, err := off.Apply(ctx); err != nil {
		t.Fatal(err)
	}
	if got := tier("core"); got.Balanced || len(got.Candidates) != 2 {
		t.Fatalf("balanced false: %+v", got)
	}
	if got := prepare(`{"tier":"core","balanced":false}`).Summary(); !strings.Contains(got, "Nothing to change") {
		t.Fatalf("clearing it twice: %q", got)
	}
	apply(`{"tier":"core","balanced":true}`)
	if got := tier("core"); !got.Balanced || !got.Equal(assistantwire.ModelTier{Launcher: "agy", Model: "gemini-3-pro", Effort: "high", Candidates: pool, Balanced: true, Description: "Hard problems"}) {
		t.Fatalf("balanced true: %+v", got)
	}

	// A pool that cannot pace is refused, and so is turning an ordered or single tier into one.
	for value, want := range map[string]string{
		`{"tier":"core","candidate_policy":"ordered"}`:                             "ordered",
		`{"tier":"core","candidates":[{"launcher":"agy","model":"gemini-3-pro"}]}`: "at least two candidates",
		`{"tier":"dev","balanced":true}`:                                           "at least two candidates",
		`{"tier":"core","balanced":true,"candidate_policy":"ordered"}`:             "ordered",
	} {
		if _, err := PrepareTierEdit(ctx, h, json.RawMessage(value)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err %v, want %q", value, err, want)
		}
	}
	// Ordered with balanced cleared in the same edit is fine.
	apply(`{"tier":"core","balanced":false,"candidate_policy":"ordered"}`)
	if got := tier("core"); got.Balanced || got.CandidatePolicy != assistantwire.CandidatePolicyOrdered {
		t.Fatalf("ordered without the pool: %+v", got)
	}
	// An edit of something else never trips over a tier that is already like that.
	if err := h.Store().PutSetting(ctx, "model_profiles", []assistantwire.ModelProfile{{ID: "economy", Name: "Economy", Tiers: map[string]assistantwire.ModelTier{
		"core": {Launcher: "agy", Balanced: true},
	}}}); err != nil {
		t.Fatal(err)
	}
	apply(`{"tier":"core","description":"Saved before"}`)
	if got := tier("core"); !got.Balanced || got.Description != "Saved before" {
		t.Fatalf("an older tier: %+v", got)
	}
}
