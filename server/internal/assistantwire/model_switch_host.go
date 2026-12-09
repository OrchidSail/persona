package assistantwire

import (
	"time"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

// ModelProviderKind classifies a provider catalog entry ("launcher", "api", "plugin").
type ModelProviderKind string

const (
	ModelProviderKindLauncher ModelProviderKind = "launcher"
	ModelProviderKindAPI      ModelProviderKind = "api"
	ModelProviderKindPlugin   ModelProviderKind = "plugin"
)

// Valid reports whether k is a known provider kind.
func (k ModelProviderKind) Valid() bool {
	return k == ModelProviderKindLauncher || k == ModelProviderKindAPI || k == ModelProviderKindPlugin
}

// ModelSwitchResidentInfo represents the main conversation, background supervisor, or a resident direction lead
// for smooth preview and immediate handoff planning across the modelbulk host boundary.
type ModelSwitchResidentInfo struct {
	SessionID   wireids.SessionID      `json:"session_id"`
	MachineID   wireids.MachineID      `json:"machine_id,omitempty"`
	Title       string                 `json:"title"`
	Role        ModelConversationRole  `json:"role,omitempty"`
	DirectionID wireids.ConversationID `json:"direction_id,omitempty"`
	Current     ModelBindingSummary    `json:"current"`
	Engine      string                 `json:"engine,omitempty"`
	Busy        bool                   `json:"busy,omitempty"`
}

// ModelBulkApplyOptions carries all atomic mutations produced by SwitchAll v4.
type ModelBulkApplyOptions struct {
	Purposes               []ModelBulkPurposeWrite             `json:"purposes,omitempty"`
	ProfileID              ModelProfileID                      `json:"profile_id,omitempty"`
	CreateProfile          bool                                `json:"create_profile,omitempty"`
	CreateProfileName      string                              `json:"create_profile_name,omitempty"`
	CreateProfileDesc      string                              `json:"create_profile_desc,omitempty"`
	Tiers                  []ModelBulkTierWrite                `json:"tiers,omitempty"`
	UpdatePurposeFallbacks bool                                `json:"update_purpose_fallbacks,omitempty"`
	PurposeFallbacks       map[string][]PurposeFallbackBinding `json:"purpose_fallbacks,omitempty"`
	UpdateDirectionPins    bool                                `json:"update_direction_pins,omitempty"`
	DirectionPins          map[string]DirectionModelPin        `json:"direction_pins,omitempty"`
	// SaveBalancedProfile copies ProfileID as it was before the tier writes (and the current purposes) into the saved
	// balanced plan SavedBalancedProfileID, creating it or replacing it in place.
	SaveBalancedProfile     bool           `json:"save_balanced_profile,omitempty"`
	SavedBalancedProfileID  ModelProfileID `json:"saved_balanced_profile_id,omitempty"`
	SaveBalancedProfileName string         `json:"save_balanced_profile_name,omitempty"`
	SaveBalancedProfileDesc string         `json:"save_balanced_profile_desc,omitempty"`
	// ActivateProfile makes ProfileID the profile in use (the saved balanced plan was).
	ActivateProfile bool `json:"activate_profile,omitempty"`
}

// ModelSavedBalancedPlan describes the saved balanced plan for SwitchAll planning: whether it exists, and, when it is
// the profile in use, the profile it was switched to from (ReturnProfileID, "" when none is left) and its tiers.
type ModelSavedBalancedPlan struct {
	Exists            bool                    `json:"exists,omitempty"`
	ReturnProfileID   ModelProfileID          `json:"return_profile_id,omitempty"`
	ReturnProfileName string                  `json:"return_profile_name,omitempty"`
	ReturnTiers       []ModelBulkTierSnapshot `json:"return_tiers,omitempty"`
}

// ModelBulkApplyResult reports what an atomic SwitchAll v4 apply wrote.
type ModelBulkApplyResult struct {
	RollbackID       ModelRollbackID `json:"rollback_id,omitempty"`
	ActiveProfileID  ModelProfileID  `json:"active_profile_id,omitempty"`
	CreatedProfileID ModelProfileID  `json:"created_profile_id,omitempty"`
	// SavedBalancedProfileNew: SaveBalancedProfile created the saved balanced plan rather than replacing it.
	SavedBalancedProfileNew bool `json:"saved_balanced_profile_new,omitempty"`
}

// ModelDirectionLeadInfo describes one active resident direction lead as read from the assistant service.
type ModelDirectionLeadInfo struct {
	DirectionID wireids.ConversationID `json:"direction_id"`
	MachineID   wireids.MachineID      `json:"machine_id,omitempty"`
	Name        string                 `json:"name"`
	Project     string                 `json:"project,omitempty"`
	Current     ModelBindingSummary    `json:"current"`
	Engine      string                 `json:"engine,omitempty"`
	Busy        bool                   `json:"busy,omitempty"`
}

// ModelProfileImage is the durable before-image of a model profile or bulk switch, extended for v4 balanced mode
// (CreatedProfileID, PurposeFallbacks) and optional inline direction pin updates (DirectionPins).
type ModelProfileImage struct {
	ID                ModelRollbackID                      `json:"id,omitempty"`
	Profile           string                               `json:"profile,omitempty"`
	At                time.Time                            `json:"at"`
	Purposes          map[string]ModelBinding              `json:"purposes,omitempty"`
	Launchers         map[string]LauncherModels            `json:"launchers,omitempty"`
	ProfileTiers      map[string]map[string]ModelTier      `json:"profile_tiers,omitempty"`
	CreatedProfileID  ModelProfileID                       `json:"created_profile_id,omitempty"`
	CreatedProfileIDs []ModelProfileID                     `json:"created_profile_ids,omitempty"`
	PurposeFallbacks  *map[string][]PurposeFallbackBinding `json:"purpose_fallbacks,omitempty"`
	DirectionPins     *map[string]DirectionModelPin        `json:"direction_pins,omitempty"`
	Redo              bool                                 `json:"redo,omitempty"`
}

// ModelSourceMachineInput describes one paired computer for switch-sources aggregation.
type ModelSourceMachineInput struct {
	ID     wireids.MachineID `json:"id"`
	Name   string            `json:"name"`
	Online bool              `json:"online"`
}

// ModelSourceProviderInput is one raw ModelProvider entry handed by assistant to modelbulk.
type ModelSourceProviderInput struct {
	ID           ModelProviderID       `json:"id"`
	Name         string                `json:"name"`
	Kind         ModelProviderKind     `json:"kind"`
	Source       string                `json:"source,omitempty"`
	Agent        string                `json:"agent,omitempty"`
	API          string                `json:"api,omitempty"`
	Model        string                `json:"model,omitempty"`
	Machines     []wireids.MachineID   `json:"machines,omitempty"`
	Hidden       bool                  `json:"hidden,omitempty"`
	Models       []proto.ProviderModel `json:"models,omitempty"`
	ChannelAlias string                `json:"channel_alias,omitempty"`
	QuotaSource  string                `json:"quota_source,omitempty"`
	QuotaProv    string                `json:"quota_prov,omitempty"`
}

// ModelSourceChannelEntryInput is one runnable alias generated by a StoredChannel.
type ModelSourceChannelEntryInput struct {
	ProviderID   ModelProviderID       `json:"provider_id"`
	Runtime      string                `json:"runtime,omitempty"`
	API          string                `json:"api,omitempty"`
	Protocol     proto.WireProtocol    `json:"protocol,omitempty"`
	DefaultModel string                `json:"default_model,omitempty"`
	Models       []proto.ProviderModel `json:"models,omitempty"`
}

// ModelSourceChannelInput is one StoredChannel grouped with its runnable entries.
type ModelSourceChannelInput struct {
	Name          string                         `json:"name"`
	DisplayName   string                         `json:"display_name,omitempty"`
	ExtensionSync *ModelSwitchExtensionSync      `json:"extension_sync,omitempty"`
	QuotaSource   string                         `json:"quota_source,omitempty"`
	QuotaProvider string                         `json:"quota_provider,omitempty"`
	Entries       []ModelSourceChannelEntryInput `json:"entries,omitempty"`
}

// ModelSourceHealthInput is one cleaned health record (strictly aligned with f160d8e68a).
type ModelSourceHealthInput struct {
	Machine     wireids.MachineID   `json:"machine,omitempty"`
	Launcher    string              `json:"launcher,omitempty"`
	Channel     string              `json:"channel,omitempty"`
	ChannelKind proto.ChannelKind   `json:"channel_kind,omitempty"`
	State       LauncherHealthState `json:"state,omitempty"`
	Kind        LauncherErrorKind   `json:"kind,omitempty"`
	Error       LauncherErrorText   `json:"error,omitempty"`
	CheckedAt   time.Time           `json:"checked_at,omitzero"`
	ResetsAt    time.Time           `json:"resets_at,omitzero"`
	Endpoints   []EndpointHealth    `json:"endpoints,omitempty"`
}

// ModelSwitchSourcesInput is the complete read-only snapshot used to build GET /api/v1/model-config/switch-sources.
type ModelSwitchSourcesInput struct {
	Providers                []ModelSourceProviderInput `json:"providers,omitempty"`
	Channels                 []ModelSourceChannelInput  `json:"channels,omitempty"`
	Health                   []ModelSourceHealthInput   `json:"health,omitempty"`
	Machines                 []ModelSourceMachineInput  `json:"machines,omitempty"`
	UsageAccounts            []proto.UsageAccount       `json:"usage_accounts,omitempty"`
	CurrentAssistantProvider ModelProviderID            `json:"current_assistant_provider,omitempty"`
	ActiveProfileID          ModelProfileID             `json:"active_profile_id,omitempty"`
	ActiveProfileName        string                     `json:"active_profile_name,omitempty"`
	ActiveTiers              []ModelBulkTierSnapshot    `json:"active_tiers,omitempty"`
}

// ModelCandidateHeadroom is a candidate's pace-based quota headroom across the modelbulk boundary.
type ModelCandidateHeadroom struct {
	Known      bool      `json:"known"`
	H          float64   `json:"h"`
	Percent    float64   `json:"percent"`
	Stale      bool      `json:"stale"`
	Accounts   int       `json:"accounts,omitempty"`
	RecoversAt time.Time `json:"recovers_at,omitzero"`
}

// ModelCandidateStats is one (tier, launcher, model)'s measured efficiency.
type ModelCandidateStats struct {
	N          int     `json:"n"`
	MinutesP50 float64 `json:"minutes_p50,omitempty"`
	FirstPass  float64 `json:"first_pass,omitempty"`
}

// ModelScoreInput is one candidate as the chooser sees it, in the tier's order.
type ModelScoreInput struct {
	Index    int                    `json:"index"`
	Launcher string                 `json:"launcher"`
	Agent    string                 `json:"agent,omitempty"`
	Model    string                 `json:"model,omitempty"`
	Usable   bool                   `json:"usable"`
	Headroom ModelCandidateHeadroom `json:"headroom"`
	Stats    ModelCandidateStats    `json:"stats"`
}

// ModelCandidateScore is one candidate's line in the dispatch detail.
type ModelCandidateScore struct {
	Index     int                    `json:"index"`
	Launcher  string                 `json:"launcher"`
	Model     string                 `json:"model,omitempty"`
	Score     *float64               `json:"score,omitempty"`
	Minutes   float64                `json:"minutes,omitempty"`
	FirstPass float64                `json:"first_pass,omitempty"`
	Stats     ModelCandidateStats    `json:"stats"`
	Headroom  ModelCandidateHeadroom `json:"headroom"`
	Skip      string                 `json:"skip,omitempty"`
}

// ModelCandidateChoice is the chooser's answer.
type ModelCandidateChoice struct {
	Index  int                   `json:"index"`
	Reason string                `json:"reason"`
	Scores []ModelCandidateScore `json:"scores"`
}
