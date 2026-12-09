package assistantwire

import (
	"time"

	"github.com/nwverse/persona/server/internal/wireids"
)

// ModelPurposeID names one model configuration purpose (e.g. "assistant", "agent.new", "kb", "meeting.room").
type ModelPurposeID string

// ModelProviderID names one model configuration provider (e.g. "launcher.claude", "launcher.openai-api").
type ModelProviderID string

// ModelTierName names one Agent preset tier inside a model profile (e.g. "core", "dev", "economy").
type ModelTierName string

// ModelProfileID names a saved model profile.
type ModelProfileID string

// ModelRollbackID names a rollback point in the model profile rollback stack.
type ModelRollbackID string

// ModelBulkSkipCode explains why one purpose or tier was skipped during a bulk model switch.
type ModelBulkSkipCode string

const (
	ModelBulkSkipAlreadyMatches   ModelBulkSkipCode = "already_matches"
	ModelBulkSkipIncompatible     ModelBulkSkipCode = "incompatible"
	ModelBulkSkipReadOnly         ModelBulkSkipCode = "read_only"
	ModelBulkSkipTriageInUse      ModelBulkSkipCode = "triage_in_use"
	ModelBulkSkipNoActiveProfile  ModelBulkSkipCode = "no_active_profile"
	ModelBulkSkipLauncherRequired ModelBulkSkipCode = "launcher_required"
	ModelBulkSkipInvalidModel     ModelBulkSkipCode = "invalid_model"
	// ModelBulkSkipBalancedKept: a balanced pool tier a switch left as it is (tiers_mode keep_balanced, or the saved
	// balanced plan in use with no profile to switch the single model into).
	ModelBulkSkipBalancedKept ModelBulkSkipCode = "balanced_kept"
)

// ModelSwitchTiersMode says what a single-model switch-all does to the active profile's Agent preset tiers.
type ModelSwitchTiersMode string

const (
	// ModelSwitchTiersAll (the default, also "") switches every tier, saving a balanced pool it replaces first.
	ModelSwitchTiersAll ModelSwitchTiersMode = "all"
	// ModelSwitchTiersKeepBalanced switches only single-model tiers and leaves balanced pool tiers as they are.
	ModelSwitchTiersKeepBalanced ModelSwitchTiersMode = "keep_balanced"
)

// ModelBindingSummary is a compact display summary of a provider/model/effort choice.
type ModelBindingSummary struct {
	Provider     ModelProviderID `json:"provider,omitempty"`
	ProviderName string          `json:"provider_name,omitempty"`
	Model        string          `json:"model,omitempty"`
	Effort       string          `json:"effort,omitempty"`
}

// ModelSwitchAllRequest is the payload for POST /api/v1/model-config/switch-all.
type ModelSwitchAllRequest struct {
	Mode                   ModelSwitchMode           `json:"mode,omitempty"`
	Provider               ModelProviderID           `json:"provider,omitempty"`
	Model                  string                    `json:"model,omitempty"`
	Effort                 string                    `json:"effort,omitempty"`
	Sources                []ModelSwitchTarget       `json:"sources,omitempty"`
	IncludeSubPurposes     bool                      `json:"include_sub_purposes"`
	IncludeTiers           bool                      `json:"include_tiers"`
	ClearConversationPicks bool                      `json:"clear_conversation_picks"`
	ClearRoutineOverrides  bool                      `json:"clear_routine_overrides"`
	DryRun                 bool                      `json:"dry_run"`
	DirectionPinUpdates    []DirectionModelPinUpdate `json:"direction_pin_updates,omitempty"`
	// TiersMode applies to smooth and immediate switches with include_tiers; "" is all.
	TiersMode ModelSwitchTiersMode `json:"tiers_mode,omitempty"`
}

// ModelBulkPurposeChange describes one purpose whose configuration will change (or changed).
type ModelBulkPurposeChange struct {
	PurposeID  ModelPurposeID      `json:"purpose_id"`
	Name       string              `json:"name"`
	SubPurpose bool                `json:"sub_purpose,omitempty"`
	Before     ModelBindingSummary `json:"before"`
	After      ModelBindingSummary `json:"after"`
}

// ModelBulkTierChange describes one active-profile Agent preset tier that will change (or changed).
type ModelBulkTierChange struct {
	Tier            ModelTierName         `json:"tier"`
	Before          ModelBindingSummary   `json:"before"`
	After           ModelBindingSummary   `json:"after"`
	AfterCandidates []ModelBindingSummary `json:"after_candidates,omitempty"`
	CandidatePolicy string                `json:"candidate_policy,omitempty"`
	Balanced        bool                  `json:"balanced,omitempty"`
}

// ModelBulkSkippedItem describes a purpose or tier skipped during bulk switch with a user-readable reason.
type ModelBulkSkippedItem struct {
	PurposeID  ModelPurposeID    `json:"purpose_id,omitempty"`
	Tier       ModelTierName     `json:"tier,omitempty"`
	Name       string            `json:"name"`
	SubPurpose bool              `json:"sub_purpose,omitempty"`
	Code       ModelBulkSkipCode `json:"code"`
	Reason     string            `json:"reason"`
}

// ModelConversationRole is what a conversation with its own model is to the assistant: its main conversation, a
// resident direction's supervisor, or "" for any other conversation.
type ModelConversationRole string

const (
	ModelConversationMain       ModelConversationRole = "main"
	ModelConversationSupervisor ModelConversationRole = "supervisor"
	ModelConversationBackground ModelConversationRole = "background"
)

// ModelPickSource is how a conversation came to run on a model of its own instead of the defaults; "" is a pick
// saved before the hub recorded it, or a segment's model (Logical).
type ModelPickSource string

const (
	ModelPickByApp      ModelPickSource = "app"       // chosen in the conversation's model picker
	ModelPickByStart    ModelPickSource = "start"     // the model the conversation was started on
	ModelPickByTier     ModelPickSource = "tier"      // the tier the assistant started it on
	ModelPickBySwitch   ModelPickSource = "switch"    // a conversation switch moved it there
	ModelPickByChat     ModelPickSource = "chat"      // a chat command, such as Lark's /model
	ModelPickByLastGood ModelPickSource = "last_good" // put back on the last setting that worked
)

// ModelConversationPickOverride is a conversation that currently pins its own model override. Clearing it makes the
// conversation follow the defaults from its next turn (Main chat's for the main conversation, the conversation
// defaults' for any other). LauncherChange: that turn runs on another launcher of the same kind of agent.
// OtherEngine: the defaults run another kind of agent (Claude Code and Codex, say): the conversation is handed off to
// it with its next message, through the conversation switch, still with no model of its own.
type ModelConversationPickOverride struct {
	SessionID      wireids.SessionID     `json:"session_id"`
	MachineID      wireids.MachineID     `json:"machine_id,omitempty"`
	Title          string                `json:"title"`
	Current        ModelBindingSummary   `json:"current"`
	Logical        bool                  `json:"logical,omitempty"`
	Role           ModelConversationRole `json:"role,omitempty"`
	Source         ModelPickSource       `json:"source,omitempty"`
	PickedAt       time.Time             `json:"picked_at,omitzero"`
	LauncherChange bool                  `json:"launcher_change,omitempty"`
	OtherEngine    bool                  `json:"other_engine,omitempty"`
}

// ModelRoutineOverride is a scheduled task that currently pins its own model override.
type ModelRoutineOverride struct {
	TaskID  ScheduledTaskID     `json:"task_id"`
	Title   string              `json:"title"`
	Current ModelBindingSummary `json:"current"`
}

// ModelOverridesSummary is the response for GET /api/v1/model-config/overrides.
type ModelOverridesSummary struct {
	ConversationPicks []ModelConversationPickOverride `json:"conversation_picks"`
	RoutineOverrides  []ModelRoutineOverride          `json:"routine_overrides"`
}

// ModelSwitchAllResponse is the response for POST /api/v1/model-config/switch-all (both preview and apply).
type ModelSwitchAllResponse struct {
	Mode                    ModelSwitchMode                 `json:"mode,omitempty"`
	DryRun                  bool                            `json:"dry_run"`
	Applied                 bool                            `json:"applied"`
	Target                  ModelBindingSummary             `json:"target"`
	Targets                 []ModelBindingSummary           `json:"targets,omitempty"`
	ActiveProfileID         ModelProfileID                  `json:"active_profile_id,omitempty"`
	ActiveProfileName       string                          `json:"active_profile_name,omitempty"`
	WillCreateProfile       bool                            `json:"will_create_profile,omitempty"`
	CreatedProfileID        ModelProfileID                  `json:"created_profile_id,omitempty"`
	Purposes                []ModelBulkPurposeChange        `json:"purposes"`
	Tiers                   []ModelBulkTierChange           `json:"tiers"`
	Skipped                 []ModelBulkSkippedItem          `json:"skipped"`
	ConversationPicks       []ModelConversationPickOverride `json:"conversation_picks"`
	AutoHandoffs            []ModelSwitchAutoHandoffItem    `json:"auto_handoffs,omitempty"`
	PinnedDirectionsSkipped []PinnedDirectionSkipped        `json:"pinned_directions_skipped,omitempty"`
	RoutineOverrides        []ModelRoutineOverride          `json:"routine_overrides"`
	BatchID                 ModelSwitchBatchID              `json:"batch_id,omitempty"`
	Batch                   *ModelSwitchBatchStatus         `json:"batch,omitempty"`
	RollbackAvailable       bool                            `json:"rollback_available"`
	RollbackID              ModelRollbackID                 `json:"rollback_id,omitempty"`
	// TiersMode is the tiers mode the switch used (a single-model switch with tiers only).
	TiersMode ModelSwitchTiersMode `json:"tiers_mode,omitempty"`
	// SavedBalancedProfileID is the saved balanced plan a single-model switch keeps (will keep, in a preview) the
	// balanced pool it replaces in: one profile, updated in place each time. Switching to it brings the pool back.
	SavedBalancedProfileID   ModelProfileID `json:"saved_balanced_profile_id,omitempty"`
	SavedBalancedProfileName string         `json:"saved_balanced_profile_name,omitempty"`
	// SavedBalancedProfileNew: the saved balanced plan is created by this switch rather than updated.
	SavedBalancedProfileNew bool `json:"saved_balanced_profile_new,omitempty"`
	// LeftSavedBalancedProfile: the saved balanced plan was in use; it stays as it is and the switch moves the tiers
	// to ActiveProfileID, the profile it was switched to from.
	LeftSavedBalancedProfile bool `json:"left_saved_balanced_profile,omitempty"`
}

// ModelResetOverridesRequest is the payload for POST /api/v1/model-config/reset-overrides.
type ModelResetOverridesRequest struct {
	ClearConversationPicks bool `json:"clear_conversation_picks"`
	ClearRoutineOverrides  bool `json:"clear_routine_overrides"`
	DryRun                 bool `json:"dry_run"`
}

// ModelResetOverridesResponse is the response for POST /api/v1/model-config/reset-overrides.
type ModelResetOverridesResponse struct {
	DryRun            bool                            `json:"dry_run"`
	Applied           bool                            `json:"applied"`
	ConversationPicks []ModelConversationPickOverride `json:"conversation_picks"`
	RoutineOverrides  []ModelRoutineOverride          `json:"routine_overrides"`
}

// ModelBulkTierSnapshot is a read-only summary of one tier in the active model profile used by modelbulk planning.
type ModelBulkTierSnapshot struct {
	Tier            ModelTierName         `json:"tier"`
	Launcher        string                `json:"launcher"`
	Current         ModelBindingSummary   `json:"current"`
	MultiCandidate  bool                  `json:"multi_candidate,omitempty"`
	Balanced        bool                  `json:"balanced,omitempty"`
	CandidatePolicy string                `json:"candidate_policy,omitempty"`
	Candidates      []ModelBindingSummary `json:"candidates,omitempty"`
}

// ModelBulkPurposeWrite is one planned purpose mutation handed by modelbulk to the assistant store.
type ModelBulkPurposeWrite struct {
	PurposeID     ModelPurposeID  `json:"purpose_id"`
	Provider      ModelProviderID `json:"provider,omitempty"`
	Model         string          `json:"model,omitempty"`
	Effort        string          `json:"effort,omitempty"`
	ClearOverride bool            `json:"clear_override,omitempty"`
}

// ModelBulkTierCandidateWrite is one candidate inside a planned multi-candidate tier write.
type ModelBulkTierCandidateWrite struct {
	Launcher string `json:"launcher"`
	Model    string `json:"model,omitempty"`
	Effort   string `json:"effort,omitempty"`
}

// ModelBulkTierWrite is one planned active-profile tier mutation handed by modelbulk to the assistant store.
type ModelBulkTierWrite struct {
	Tier            ModelTierName                 `json:"tier"`
	Launcher        string                        `json:"launcher"`
	Model           string                        `json:"model,omitempty"`
	Effort          string                        `json:"effort,omitempty"`
	Candidates      []ModelBulkTierCandidateWrite `json:"candidates,omitempty"`
	CandidatePolicy string                        `json:"candidate_policy,omitempty"`
	Balanced        bool                          `json:"balanced,omitempty"`
}
