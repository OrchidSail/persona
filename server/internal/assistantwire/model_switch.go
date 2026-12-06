package assistantwire

import (
	"time"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

// ModelSwitchSourceID uniquely identifies one selectable source in GET /api/v1/model-config/switch-sources.
type ModelSwitchSourceID string

// ModelSwitchGroupKind groups switch sources into Native, Managed Channels, and Direct API & Extensions.
type ModelSwitchGroupKind string

const (
	ModelSwitchGroupNative  ModelSwitchGroupKind = "native"
	ModelSwitchGroupManaged ModelSwitchGroupKind = "managed"
	ModelSwitchGroupDirect  ModelSwitchGroupKind = "direct"
)

// Valid reports whether k is a known source group kind.
func (k ModelSwitchGroupKind) Valid() bool {
	return k == ModelSwitchGroupNative || k == ModelSwitchGroupManaged || k == ModelSwitchGroupDirect
}

// ModelSwitchMode selects how POST /api/v1/model-config/switch-all applies the chosen model source(s).
type ModelSwitchMode string

const (
	ModelSwitchModeSmooth    ModelSwitchMode = "smooth"
	ModelSwitchModeImmediate ModelSwitchMode = "immediate"
	ModelSwitchModeBalanced  ModelSwitchMode = "balanced"
)

// Valid reports whether m is a known switch mode.
func (m ModelSwitchMode) Valid() bool {
	return m == ModelSwitchModeSmooth || m == ModelSwitchModeImmediate || m == ModelSwitchModeBalanced
}

// ModelSwitchCapability summarizes what purposes a source can serve in user-facing terms.
type ModelSwitchCapability string

const (
	ModelSwitchCapAllPurposes   ModelSwitchCapability = "all_purposes"
	ModelSwitchCapBackgroundAPI ModelSwitchCapability = "background_only"
	ModelSwitchCapConversation  ModelSwitchCapability = "conversation"
)

// Valid reports whether c is a known capability value.
func (c ModelSwitchCapability) Valid() bool {
	return c == ModelSwitchCapAllPurposes || c == ModelSwitchCapBackgroundAPI || c == ModelSwitchCapConversation
}

// ModelSwitchBatchID identifies an asynchronous immediate-handoff batch.
type ModelSwitchBatchID string

// ModelSwitchOperationID identifies a single conversation segment switch operation.
type ModelSwitchOperationID string

// ModelSwitchBatchItemState is the progress state of one resident conversation in an immediate switch batch.
type ModelSwitchBatchItemState string

const (
	ModelSwitchBatchPending      ModelSwitchBatchItemState = "pending"
	ModelSwitchBatchRunning      ModelSwitchBatchItemState = "running"
	ModelSwitchBatchHandedOff    ModelSwitchBatchItemState = "handed_off"
	ModelSwitchBatchDeferredBusy ModelSwitchBatchItemState = "deferred_busy"
	ModelSwitchBatchFailed       ModelSwitchBatchItemState = "failed"
	ModelSwitchBatchSkipped      ModelSwitchBatchItemState = "skipped"
)

// Valid reports whether s is a known batch item state.
func (s ModelSwitchBatchItemState) Valid() bool {
	switch s {
	case ModelSwitchBatchPending, ModelSwitchBatchRunning, ModelSwitchBatchHandedOff,
		ModelSwitchBatchDeferredBusy, ModelSwitchBatchFailed, ModelSwitchBatchSkipped:
		return true
	}
	return false
}

// ModelSwitchBatchState is the aggregate status of an immediate switch batch.
type ModelSwitchBatchState string

const (
	ModelSwitchBatchStateRunning   ModelSwitchBatchState = "running"
	ModelSwitchBatchStateCompleted ModelSwitchBatchState = "completed"
	ModelSwitchBatchStatePartial   ModelSwitchBatchState = "partial"
	ModelSwitchBatchStateFailed    ModelSwitchBatchState = "failed"
)

// Valid reports whether s is a known batch state.
func (s ModelSwitchBatchState) Valid() bool {
	switch s {
	case ModelSwitchBatchStateRunning, ModelSwitchBatchStateCompleted,
		ModelSwitchBatchStatePartial, ModelSwitchBatchStateFailed:
		return true
	}
	return false
}

// DirectionPinHandoffState reports what handoff action followed a direction pin PUT/DELETE.
type DirectionPinHandoffState string

const (
	DirectionPinHandoffNone         DirectionPinHandoffState = "none"
	DirectionPinHandoffStarted      DirectionPinHandoffState = "started"
	DirectionPinHandoffDeferredBusy DirectionPinHandoffState = "deferred_busy"
)

// Valid reports whether s is a known direction pin handoff state.
func (s DirectionPinHandoffState) Valid() bool {
	return s == DirectionPinHandoffNone || s == DirectionPinHandoffStarted || s == DirectionPinHandoffDeferredBusy
}

// ModelSwitchQuotaWindow summarizes remaining quota for one rolling window (e.g. 5h, 7d).
type ModelSwitchQuotaWindow struct {
	Label            string    `json:"label"`
	WindowMinutes    int       `json:"window_minutes,omitempty"`
	UsedPercent      float64   `json:"used_percent"`
	RemainingPercent float64   `json:"remaining_percent"`
	ResetsAt         time.Time `json:"resets_at,omitzero"`
	Model            string    `json:"model,omitempty"`
}

// ModelSwitchHealth is the sanitized health summary of a source or machine entry (aligned with f160d8e68a).
type ModelSwitchHealth struct {
	State     LauncherHealthState `json:"state"`
	Kind      LauncherErrorKind   `json:"kind,omitempty"`
	Error     LauncherErrorText   `json:"error,omitempty"`
	CheckedAt time.Time           `json:"checked_at,omitzero"`
	ResetsAt  time.Time           `json:"resets_at,omitzero"`
	Stale     bool                `json:"stale,omitempty"`
}

// ModelSwitchMachineEntry reports one paired computer's presence and health for a source.
type ModelSwitchMachineEntry struct {
	MachineID   wireids.MachineID `json:"machine_id"`
	MachineName string            `json:"machine_name"`
	Online      bool              `json:"online"`
	Health      ModelSwitchHealth `json:"health"`
}

// ModelSwitchExtensionSync reports extension synchronization status for a managed channel.
type ModelSwitchExtensionSync struct {
	ExtensionID    wireids.ExtensionID               `json:"extension_id,omitempty"`
	Mode           proto.ChannelExtensionMode        `json:"mode,omitempty"`
	HealthState    proto.ChannelExtensionHealthState `json:"health_state,omitempty"`
	DegradedReason proto.ChannelDegradedReason       `json:"degraded_reason,omitempty"`
	LastSyncedAt   time.Time                         `json:"last_synced_at,omitzero"`
}

// ModelSwitchRuntimeEntry is one runnable runtime or direct-API entry under a managed channel.
type ModelSwitchRuntimeEntry struct {
	ProviderID     ModelProviderID       `json:"provider_id"`
	Runtime        string                `json:"runtime,omitempty"`
	API            string                `json:"api,omitempty"`
	Label          string                `json:"label"`
	DefaultModel   string                `json:"default_model,omitempty"`
	Models         []proto.ProviderModel `json:"models,omitempty"`
	Capability     ModelSwitchCapability `json:"capability"`
	Health         ModelSwitchHealth     `json:"health"`
	Selectable     bool                  `json:"selectable"`
	DisabledReason string                `json:"disabled_reason,omitempty"`
	SupportsPin    bool                  `json:"supports_pin"`
}

// ModelSwitchSource is one selectable item inside a ModelSwitchSourceGroup.
type ModelSwitchSource struct {
	ID             ModelSwitchSourceID       `json:"id"`
	Group          ModelSwitchGroupKind      `json:"group"`
	ProviderID     ModelProviderID           `json:"provider_id"`
	ChannelName    string                    `json:"channel_name,omitempty"`
	Label          string                    `json:"label"`
	Subtitle       string                    `json:"subtitle,omitempty"`
	Runtime        string                    `json:"runtime,omitempty"`
	API            string                    `json:"api,omitempty"`
	DefaultModel   string                    `json:"default_model,omitempty"`
	Models         []proto.ProviderModel     `json:"models,omitempty"`
	Capability     ModelSwitchCapability     `json:"capability"`
	Health         ModelSwitchHealth         `json:"health"`
	QuotaWindows   []ModelSwitchQuotaWindow  `json:"quota_windows,omitempty"`
	QuotaStale     bool                      `json:"quota_stale,omitempty"`
	HasWindowQuota bool                      `json:"has_window_quota"`
	Machines       []ModelSwitchMachineEntry `json:"machines,omitempty"`
	ExtensionSync  *ModelSwitchExtensionSync `json:"extension_sync,omitempty"`
	Entries        []ModelSwitchRuntimeEntry `json:"entries,omitempty"`
	Selectable     bool                      `json:"selectable"`
	DisabledReason string                    `json:"disabled_reason,omitempty"`
	SupportsPin    bool                      `json:"supports_pin"`
	CurrentDefault bool                      `json:"current_default,omitempty"`
}

// ModelSwitchSourceGroup is one top-level group in GET /api/v1/model-config/switch-sources.
type ModelSwitchSourceGroup struct {
	Kind    ModelSwitchGroupKind `json:"kind"`
	Label   string               `json:"label"`
	Hint    string               `json:"hint"`
	Sources []ModelSwitchSource  `json:"sources"`
}

// ModelSwitchSourcesResponse is the response for GET /api/v1/model-config/switch-sources.
type ModelSwitchSourcesResponse struct {
	Groups            []ModelSwitchSourceGroup `json:"groups"`
	ActiveProfileID   ModelProfileID           `json:"active_profile_id,omitempty"`
	ActiveProfileName string                   `json:"active_profile_name,omitempty"`
	BalancedActive    bool                     `json:"balanced_active,omitempty"`
	BalancedSources   []ModelProviderID        `json:"balanced_sources,omitempty"`
	DirectionPins     []DirectionModelPinView  `json:"direction_pins"`
}

// ModelSwitchTarget names one selected source target (used in balanced mode's 2-3 source pool).
type ModelSwitchTarget struct {
	Provider ModelProviderID `json:"provider"`
	Model    string          `json:"model,omitempty"`
	Effort   string          `json:"effort,omitempty"`
}

// ModelSwitchAutoHandoffItem describes a resident conversation (main, background supervisor, or unpinned direction lead)
// that will cross-engine auto-handoff (next message in smooth mode, or immediately in immediate mode).
type ModelSwitchAutoHandoffItem struct {
	SessionID   wireids.SessionID     `json:"session_id"`
	MachineID   wireids.MachineID     `json:"machine_id,omitempty"`
	Title       string                `json:"title"`
	Role        ModelConversationRole `json:"role,omitempty"`
	Current     ModelBindingSummary   `json:"current"`
	Target      ModelBindingSummary   `json:"target"`
	OtherEngine bool                  `json:"other_engine"`
	HadLock     bool                  `json:"had_lock,omitempty"`
	Immediate   bool                  `json:"immediate,omitempty"`
	Busy        bool                  `json:"busy,omitempty"`
}

// DirectionModelPin is the persisted independent pinned model for one resident direction lead and its coding agents.
type DirectionModelPin struct {
	DirectionID wireids.ConversationID `json:"direction_id"`
	Provider    ModelProviderID        `json:"provider"`
	Model       string                 `json:"model,omitempty"`
	Effort      string                 `json:"effort,omitempty"`
	UpdatedAt   time.Time              `json:"updated_at,omitzero"`
}

// DirectionModelPinView is one resident direction lead's current pin status for UI display.
type DirectionModelPinView struct {
	DirectionID wireids.ConversationID `json:"direction_id"`
	MachineID   wireids.MachineID      `json:"machine_id,omitempty"`
	Name        string                 `json:"name"`
	Project     string                 `json:"project,omitempty"`
	Pinned      bool                   `json:"pinned"`
	Pin         *ModelBindingSummary   `json:"pin,omitempty"`
	Current     ModelBindingSummary    `json:"current"`
	UpdatedAt   time.Time              `json:"updated_at,omitzero"`
}

// DirectionModelPinsResponse is the response for GET /api/v1/model-config/direction-pins.
type DirectionModelPinsResponse struct {
	Directions []DirectionModelPinView `json:"directions"`
}

// DirectionModelPinPutRequest is the payload for PUT /api/v1/model-config/direction-pins/{id}.
type DirectionModelPinPutRequest struct {
	Provider ModelProviderID `json:"provider"`
	Model    string          `json:"model,omitempty"`
	Effort   string          `json:"effort,omitempty"`
}

// DirectionModelPinPutResponse is the response for PUT/DELETE /api/v1/model-config/direction-pins/{id}.
type DirectionModelPinPutResponse struct {
	Direction    DirectionModelPinView    `json:"direction"`
	HandoffState DirectionPinHandoffState `json:"handoff_state,omitempty"`
	OperationID  ModelSwitchOperationID   `json:"operation_id,omitempty"`
}

// DirectionModelPinUpdate optionally updates or clears one direction's pin as part of a switch-all request.
type DirectionModelPinUpdate struct {
	DirectionID wireids.ConversationID `json:"direction_id"`
	Clear       bool                   `json:"clear,omitempty"`
	Provider    ModelProviderID        `json:"provider,omitempty"`
	Model       string                 `json:"model,omitempty"`
	Effort      string                 `json:"effort,omitempty"`
}

// PinnedDirectionSkipped reports a pinned direction lead that was automatically skipped during a bulk switch.
type PinnedDirectionSkipped struct {
	DirectionID wireids.ConversationID `json:"direction_id"`
	Name        string                 `json:"name"`
	Pin         ModelBindingSummary    `json:"pin"`
}

// ModelSwitchBatchItem records one conversation's handoff status inside an immediate switch batch.
type ModelSwitchBatchItem struct {
	SessionID   wireids.SessionID         `json:"session_id"`
	MachineID   wireids.MachineID         `json:"machine_id,omitempty"`
	Title       string                    `json:"title"`
	Role        ModelConversationRole     `json:"role,omitempty"`
	State       ModelSwitchBatchItemState `json:"state"`
	OperationID ModelSwitchOperationID    `json:"operation_id,omitempty"`
	Error       LauncherErrorText         `json:"error,omitempty"`
	Fallback    string                    `json:"fallback,omitempty"`
	UpdatedAt   time.Time                 `json:"updated_at,omitzero"`
}

// ModelSwitchBatchStatus is the response for GET /api/v1/model-config/switch-batches/{id}.
type ModelSwitchBatchStatus struct {
	BatchID     ModelSwitchBatchID     `json:"batch_id"`
	Mode        ModelSwitchMode        `json:"mode"`
	State       ModelSwitchBatchState  `json:"state"`
	Target      ModelBindingSummary    `json:"target"`
	Total       int                    `json:"total"`
	Done        int                    `json:"done"`
	Deferred    int                    `json:"deferred_busy"`
	Failed      int                    `json:"failed"`
	Items       []ModelSwitchBatchItem `json:"items"`
	CreatedAt   time.Time              `json:"created_at"`
	UpdatedAt   time.Time              `json:"updated_at"`
	CompletedAt time.Time              `json:"completed_at,omitzero"`
}
