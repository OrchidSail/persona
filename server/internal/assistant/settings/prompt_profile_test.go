package settings

import (
	"strings"
	"testing"
)

func TestDirectPromptFollowsOrchestrationPolicy(t *testing.T) {
	for policy, want := range map[string]bool{"": false, OrchestrationGuided: false, LegacyOrchestrationModelLed: false, OrchestrationAutonomous: true, "bogus": false} {
		if got := DirectPromptFor(policy); got != want {
			t.Fatalf("DirectPromptFor(%q) = %v, want %v", policy, got, want)
		}
	}
}

func TestPromptProfileIsNotInTheCatalog(t *testing.T) {
	if _, ok := managerCatalog()[RetiredPromptProfileKey]; ok {
		t.Fatal("assistant.prompt_profile is still in the settings catalog")
	}
	if _, ok := CardTitleKeys[RetiredPromptProfileKey]; ok {
		t.Fatal("assistant.prompt_profile still has a card title")
	}
	if about := ManagerEntry("assistant.orchestration_policy", []string{"get", "set"}).About; !strings.Contains(about, "autonomous also gives the main chat the slim (direct) prompt") {
		t.Fatalf("orchestration_policy does not say autonomous uses the slim prompt: %s", about)
	}
	if msg := ErrPromptProfileMerged.Error(); !strings.Contains(msg, "assistant.orchestration_policy is autonomous") || !strings.Contains(msg, "standard prompt under guided.") {
		t.Fatalf("merge notice = %q", msg)
	}
}
