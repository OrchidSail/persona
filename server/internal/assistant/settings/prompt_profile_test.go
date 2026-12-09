package settings

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/i18n"
)

func TestPromptProfileOfDefaultsToStandard(t *testing.T) {
	for stored, want := range map[string]string{"": "standard", "standard": "standard", "direct": "direct", "Direct": "standard", "bogus": "standard"} {
		if got := PromptProfileOf(stored); got != want {
			t.Fatalf("PromptProfileOf(%q) = %q, want %q", stored, got, want)
		}
		if DirectPromptProfile(stored) != (want == PromptProfileDirect) {
			t.Fatalf("DirectPromptProfile(%q) disagrees with PromptProfileOf", stored)
		}
	}
}

func TestParsePromptProfile(t *testing.T) {
	for _, raw := range []string{`"standard"`, `"direct"`} {
		got, err := ParsePromptProfile(json.RawMessage(raw))
		if err != nil || `"`+got+`"` != raw {
			t.Fatalf("ParsePromptProfile(%s) = %q, %v", raw, got, err)
		}
	}
	for _, raw := range []string{`""`, `"Direct"`, `"slim"`, `true`, `null`, `{"profile":"direct"}`} {
		if _, err := ParsePromptProfile(json.RawMessage(raw)); err == nil {
			t.Fatalf("ParsePromptProfile(%s) accepted a value that is neither standard nor direct", raw)
		}
	}
}

func TestPromptProfileCatalogAndCopy(t *testing.T) {
	entry := ManagerEntry(PromptProfileKey, []string{"get", "set"})
	if entry.Value != "standard or direct" || !strings.Contains(entry.About, "leaders, side chats and task Agents are not affected") {
		t.Fatalf("catalog entry = %+v", entry)
	}
	if CardTitleKeys[PromptProfileKey] != "title_prompt_profile" {
		t.Fatal("no card title for assistant.prompt_profile")
	}
	for _, l := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		if card := PromptProfileCard(l, "standard", "direct"); !strings.Contains(card, "standard -> direct") {
			t.Fatalf("%s card = %q", l, card)
		}
	}
	if got := PromptProfileApplied("direct"); !strings.HasPrefix(got, "assistant.prompt_profile is direct") {
		t.Fatalf("applied = %q", got)
	}
}
