package settings

import "errors"

// The main conversation's prompt profile (docs/assistant/assistant.md "Prompt profiles") follows the orchestration
// policy; it is not a setting of its own. Under autonomous the main conversation is direct: Persona is only the medium,
// its instruction file is the minimal one (prompts.AssistantClaudeMD.Direct), its supervision policy a short pointer to
// the complete one in a file (prompts.RenderSupervisionPointer), its per-turn snapshot the time and what needs the owner
// (prompts.RenderSnapshotDirect), and its Claude process runs with Claude Code's own tools and skills. The direction
// leaders follow the same tier: their per-turn context is the direct one (their role line, the direct snapshot of their
// own scope, the owner's rulebooks and decisions) and a Claude leader gets the same launch, while their complete role
// policy and direction notes stay in their system prompt unchanged. Under guided and model_led every conversation is
// standard, byte for byte as before. Side chats, scheduled runs, task Agents and the autonomy gate are the same under both.
const (
	// PromptProfileDirect is what assistant.prepare's prompt_profile carries to the node for the direct profile.
	PromptProfileDirect = "direct"
	// RetiredPromptProfileKey was the separate switch; a value still stored under it is never read.
	RetiredPromptProfileKey = "assistant.prompt_profile"
)

// DirectPromptFor reports whether the main conversation and the direction leaders use the direct profile under an
// orchestration policy.
func DirectPromptFor(orchestrationPolicy string) bool {
	return IsAutonomousOrchestration(orchestrationPolicy)
}

// ErrPromptProfileMerged is persona_settings' answer to any action on the retired assistant.prompt_profile.
var ErrPromptProfileMerged = errors.New(RetiredPromptProfileKey + " no longer exists: it is part of assistant.orchestration_policy. " +
	"The main conversation uses the direct (slim) prompt exactly when assistant.orchestration_policy is autonomous, which only " +
	"the owner can turn on in App or Web Settings, and the standard prompt under guided and model_led. Read or change " +
	"assistant.orchestration_policy instead")
