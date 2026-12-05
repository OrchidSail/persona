package modelbulk_test

import (
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/modelbulk"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestRestoreTiersPutsBackOnlyWhatChanged(t *testing.T) {
	saved := map[string]assistantwire.ModelTier{
		"core": {Launcher: "claude", Model: "claude-sonnet-4-6"},
		"dev":  {Launcher: "codex", Model: "gpt-5.4"},
		"gone": {Launcher: "claude", Model: "haiku"},
	}
	tiers := map[string]assistantwire.ModelTier{
		"core": {Launcher: "codex", Model: "gpt-5.4", Aliases: []string{"strong"}},
		"dev":  {Launcher: "codex", Model: "gpt-5.4"},
	}
	next, replaced, changed := modelbulk.RestoreTiers(tiers, saved)
	if !slices.Equal(changed, []string{"core", "gone"}) {
		t.Fatalf("changed = %v, want core and gone (dev already equal)", changed)
	}
	if next["core"].Model != "claude-sonnet-4-6" || next["gone"].Model != "haiku" || next["dev"].Model != "gpt-5.4" {
		t.Fatalf("next = %+v", next)
	}
	if len(replaced) != 1 || replaced["core"].Model != "gpt-5.4" {
		t.Fatalf("replaced = %+v, want only the tier that was there", replaced)
	}
	replaced["core"].Aliases[0] = "changed"
	if tiers["core"].Aliases[0] != "strong" || tiers["core"].Model != "gpt-5.4" {
		t.Fatalf("the profile's own tiers changed: %+v", tiers)
	}
	if _, replaced, changed := modelbulk.RestoreTiers(nil, nil); replaced == nil || len(changed) != 0 {
		t.Fatalf("an empty restore = %v %v", replaced, changed)
	}
}

func TestMergeProfileTiersDetachesWhatItCopies(t *testing.T) {
	if modelbulk.MergeProfileTiers(nil, nil) != nil || modelbulk.CloneTiers(nil) != nil {
		t.Fatal("nothing to merge made a map")
	}
	src := map[string]map[string]assistantwire.ModelTier{"work": {"core": {Launcher: "claude", Candidates: []assistantwire.TierCandidate{{Launcher: "claude"}}}}}
	dst := modelbulk.MergeProfileTiers(map[string]map[string]assistantwire.ModelTier{"work": {"dev": {Launcher: "codex"}}}, src)
	if len(dst["work"]) != 2 || dst["work"]["core"].Launcher != "claude" {
		t.Fatalf("merged = %+v", dst)
	}
	dst["work"]["core"].Candidates[0].Launcher = "codex"
	if src["work"]["core"].Candidates[0].Launcher != "claude" {
		t.Fatal("the merge shares a candidate slice with its source")
	}
}
