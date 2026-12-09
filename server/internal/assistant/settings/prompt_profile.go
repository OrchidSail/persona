package settings

import (
	"encoding/json"

	"github.com/nwverse/persona/server/internal/i18n"
)

// The main conversation's prompt profile (docs/assistant/assistant.md "Prompt profiles"). standard, the default, is
// every instruction, supervision policy and snapshot as before. direct makes Persona only the medium: the main
// conversation's instruction file is the minimal one (prompts.AssistantClaudeMD.Direct), its supervision policy a short
// pointer to the complete one in a file (prompts.RenderSupervisionPointer), its per-turn snapshot the time and what
// needs the owner (prompts.RenderSnapshotDirect), and its Claude process runs with Claude Code's own tools and skills.
// Leaders, side chats, task Agents, orchestration policies and the autonomy gate are the same under both.
const (
	PromptProfileKey      = "assistant.prompt_profile"
	PromptProfileStandard = "standard"
	PromptProfileDirect   = "direct"
)

// PromptProfileOf is the profile a stored value selects: direct, or standard for anything else ("" included).
func PromptProfileOf(stored string) string {
	if stored == PromptProfileDirect {
		return PromptProfileDirect
	}
	return PromptProfileStandard
}

// DirectPromptProfile reports whether a stored value selects the direct profile.
func DirectPromptProfile(stored string) bool { return PromptProfileOf(stored) == PromptProfileDirect }

// ParsePromptProfile reads a persona_settings value: the JSON string standard or direct.
func ParsePromptProfile(raw json.RawMessage) (string, error) {
	var profile string
	if err := json.Unmarshal(raw, &profile); err != nil || (profile != PromptProfileStandard && profile != PromptProfileDirect) {
		return "", i18n.Err("assistant-settings_tool.bad_prompt_profile")
	}
	return profile, nil
}

// PromptProfileCard is what the approval card for a change from before to after says in l.
func PromptProfileCard(l i18n.Lang, before, after string) string {
	return i18n.T(l, "assistant-settings_tool.change_prompt_profile", i18n.Args{"before": before, "after": after})
}

// PromptProfileApplied is what the assistant is told once a change to profile is saved.
func PromptProfileApplied(profile string) string {
	return PromptProfileKey + " is " + profile + "; the main conversation takes it when it next restarts while idle"
}
