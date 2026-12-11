package models

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/modelbulk"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/textfmt"
	"github.com/nwverse/persona/server/internal/wireids"
)

// ModelBulkTaskView is the minimal scheduled task summary modelbulk needs to list routine model overrides.
type ModelBulkTaskView struct {
	ID    string
	Label string
}

// ModelBulkServiceHost is the small set of assistant-root capabilities needed by the modelbulk adapter.
type ModelBulkServiceHost interface {
	ConversationTitle(ctx context.Context, machine, sid string) string
	ConversationRole(ctx context.Context, sid string) assistantwire.ModelConversationRole
	ListScheduledTasks(ctx context.Context) []ModelBulkTaskView
	ListDirectionLeadInfos(ctx context.Context) ([]modelbulk.DirectionLeadInfo, error)
	ListResidentConversations(ctx context.Context) ([]modelbulk.ResidentConversationInfo, error)
	HandoffDirectionPin(ctx context.Context, dirID wireids.ConversationID, machine wireids.MachineID, pin *assistantwire.DirectionModelPin) (assistantwire.DirectionPinHandoffState, assistantwire.ModelSwitchOperationID, error)
	TriggerImmediateHandoff(ctx context.Context, machine wireids.MachineID, session wireids.SessionID, launcher, model, effort string) (assistantwire.ModelSwitchOperationID, bool, bool, error)
	SwitchOperationState(ctx context.Context, machine wireids.MachineID, session wireids.SessionID, opID assistantwire.ModelSwitchOperationID) (assistantwire.ModelSwitchBatchItemState, string)
	MarkFollowing(ctx context.Context, picks []assistantwire.ModelConversationPickOverride) error
	Publish(ctx context.Context)
}

func (c *Component) pinStore() modelbulk.SettingsStore {
	if st := c.host.Store(); st != nil {
		return st
	}
	return nil
}

// DirectionModelPin returns the pinned model for direction dirID, if set.
func (c *Component) DirectionModelPin(ctx context.Context, dirID string) (assistantwire.DirectionModelPin, bool) {
	pin, ok, err := c.directionPins.Get(ctx, c.pinStore(), dirID)
	return pin, err == nil && ok
}

// SetDirectionModelPin saves pin for its direction.
func (c *Component) SetDirectionModelPin(ctx context.Context, pin assistantwire.DirectionModelPin) error {
	return c.directionPins.Set(ctx, c.pinStore(), pin)
}

// PurposeFallbacks returns the stored purpose fallback bindings.
func (c *Component) PurposeFallbacks(ctx context.Context) map[string][]assistantwire.PurposeFallbackBinding {
	return c.purposeFallbacks(ctx)
}

// BindingSummary turns a binding into a wire summary using the resolved provider names.
func (c *Component) BindingSummary(b assistantwire.ModelBinding, providers []ModelProvider) assistantwire.ModelBindingSummary {
	name := ""
	for _, v := range providers {
		if v.ID == b.Provider {
			name = v.Name
			break
		}
	}
	return assistantwire.ModelBindingSummary{
		Provider:     assistantwire.ModelProviderID(b.Provider),
		ProviderName: cmp.Or(name, strings.TrimPrefix(b.Provider, "launcher.")),
		Model:        b.Model,
		Effort:       b.Effort,
	}
}

type modelBulkHost struct {
	c   *Component
	svc ModelBulkServiceHost
}

var (
	_ modelbulk.Host              = modelBulkHost{}
	_ modelbulk.SwitchV4Host      = modelBulkHost{}
	_ modelbulk.SwitchSourcesHost = modelBulkHost{}
	_ modelbulk.DirectionPinsHost = modelBulkHost{}
	_ modelbulk.BatchHost         = modelBulkHost{}
	_ modelbulk.TierEffortHost    = modelBulkHost{}
	_ modelbulk.SavedBalancedHost = modelBulkHost{}
)

// NewModelBulkHost returns a modelbulk.Host backed by this models Component and root service callbacks.
func (c *Component) NewModelBulkHost(svc ModelBulkServiceHost) modelbulk.Host {
	return modelBulkHost{c: c, svc: svc}
}

func (h modelBulkHost) LockModels() func() {
	h.c.models.Mu.Lock()
	return h.c.models.Mu.Unlock
}

func (h modelBulkHost) RequestCtxLang(ctx context.Context) i18n.Lang {
	return h.c.RequestCtxLang(ctx)
}

func (h modelBulkHost) CategoryPurposeIDs() []assistantwire.ModelPurposeID {
	out := make([]assistantwire.ModelPurposeID, len(ModelCategoryIDs))
	for i, id := range ModelCategoryIDs {
		out[i] = assistantwire.ModelPurposeID(id)
	}
	return out
}

func (h modelBulkHost) SubPurposeIDs() []assistantwire.ModelPurposeID {
	return []assistantwire.ModelPurposeID{
		PurposeAgent, PurposeLarkAgent, PurposeSupervise,
		kb.PurposeMeetingRoom, kb.PurposeMeetingMinutes, PurposeMain,
	}
}

func (h modelBulkHost) ModelProviderInfo(ctx context.Context, id assistantwire.ModelProviderID) (string, bool, string, bool) {
	for _, v := range h.c.ModelProviders(ctx) {
		if v.ID == string(id) {
			return v.Name, v.Kind == "launcher", v.Model, true
		}
	}
	if name, ok := strings.CutPrefix(string(id), "launcher."); ok {
		if l, ok := h.c.ConfiguredLauncher(ctx, h.c.host.Settings(ctx).machineID, name); ok {
			return cmp.Or(l.DisplayName, l.Name), true, l.Model, true
		}
	}
	return "", false, "", false
}

func (h modelBulkHost) PurposeSnapshot(ctx context.Context, id assistantwire.ModelPurposeID) (string, assistantwire.ModelPurposeID, bool, bool, assistantwire.ModelBindingSummary, assistantwire.ModelBindingSummary, error) {
	providers := h.c.ModelProviders(ctx)
	p, err := h.c.ModelPurpose(ctx, string(id), providers)
	if err != nil {
		return "", "", false, false, assistantwire.ModelBindingSummary{}, assistantwire.ModelBindingSummary{}, err
	}
	has := p.Override.Provider != "" || p.Override.Model != "" || p.Override.Effort != "" || !(&p.Override.Orchestrator).Empty()
	return p.Name, assistantwire.ModelPurposeID(p.Parent), len(p.Fields) > 0, has, h.c.BindingSummary(p.Effective, providers), h.c.BindingSummary(p.Override, providers), nil
}

func (h modelBulkHost) checkPurposeBinding(ctx context.Context, p ModelPurpose, b assistantwire.ModelBinding, effortSet, validate bool, providers []ModelProvider) (map[string]any, int, error) {
	// ResolveModelEdit checks the final screening binding, as a single edit does (docs/assistant/model-config.md).
	effective, err := h.c.ResolveModelEdit(ctx, p, b)
	if refusal := (*triageWriteError)(nil); errors.As(err, &refusal) {
		if len(refusal.plugins) == 0 {
			return nil, 503, refusal.cause
		}
		return map[string]any{"code": "triage_model_in_use", "plugins": refusal.plugins,
			"error": i18n.Localize(refusal.cause, h.c.RequestCtxLang(ctx))}, 422, nil
	} else if err != nil {
		return nil, 500, err
	}
	if effortSet && p.Kind == "api" {
		config, err := h.c.ApiConfig(ctx, effective)
		if err != nil {
			return nil, 400, err
		}
		if !MessagesAPI(config.API) && config.API != "responses" && config.API != "chat" {
			return nil, 400, i18n.Err("assistant-models.err_api_effort")
		}
	}
	if validate && b != (assistantwire.ModelBinding{}) {
		if err := h.c.ValidateModel(ctx, p, effective, providers); err != nil {
			return nil, 400, err
		}
	}
	return nil, 0, nil
}

func (h modelBulkHost) ValidatePurposeTarget(ctx context.Context, id assistantwire.ModelPurposeID, provider assistantwire.ModelProviderID, model, effort string) (assistantwire.ModelBulkSkipCode, string, error) {
	l, providers := h.c.RequestCtxLang(ctx), h.c.ModelProviders(ctx)
	p, err := h.c.ModelPurpose(ctx, string(id), providers)
	if err != nil {
		return "", "", err
	}
	b := assistantwire.ModelBinding{Provider: string(provider), Model: model, Effort: effort, ConfigDir: p.Override.ConfigDir}
	if p.Kind == "launcher" {
		if err := CheckModelID(b.Model); err != nil {
			return assistantwire.ModelBulkSkipInvalidModel, i18n.Localize(err, l), nil
		}
	}
	body, status, err := h.checkPurposeBinding(ctx, p, b, b.Effort != "", true, providers)
	if body != nil {
		return assistantwire.ModelBulkSkipTriageInUse, cmp.Or(fmt.Sprint(body["error"]), i18n.T(l, "assistant-model_bulk.skip_triage_in_use")), nil
	}
	if err != nil {
		if status >= 500 {
			return "", "", err
		}
		return assistantwire.ModelBulkSkipIncompatible, i18n.Localize(err, l), nil
	}
	return "", "", nil
}

func (h modelBulkHost) ActiveProfileTiers(ctx context.Context) (assistantwire.ModelProfileID, string, []assistantwire.ModelBulkTierSnapshot, bool, error) {
	state, err := h.c.ReadModelProfileState(ctx)
	if err != nil || state.Active == "" {
		return "", "", nil, false, err
	}
	ps, err := h.c.ModelProfilesLocked(ctx)
	if err != nil {
		return "", "", nil, false, err
	}
	i := slices.IndexFunc(ps.Profiles, func(p ModelProfile) bool { return p.ID == state.Active })
	if i < 0 {
		return "", "", nil, false, nil
	}
	p := ps.Profiles[i]
	return assistantwire.ModelProfileID(p.ID), p.Name, h.tierSnapshots(ctx, p), true, nil
}

func (h modelBulkHost) ValidateTierTarget(ctx context.Context, tier assistantwire.ModelTierName, launcher, model, effort string) (assistantwire.ModelBulkSkipCode, string, error) {
	l := h.c.RequestCtxLang(ctx)
	stored, err := h.c.ReadStoredLaunchers(ctx)
	if err != nil {
		return "", "", err
	}
	agentFor := func(machine, name string) string {
		return h.c.LauncherAgent(ctx, cmp.Or(machine, h.c.host.Settings(ctx).machineID), name)
	}
	if err := checkTierCandidate(string(tier), TierCandidate{Launcher: launcher, Model: model, Effort: effort}, stored, agentFor); err != nil {
		return assistantwire.ModelBulkSkipIncompatible, i18n.Localize(err, l), nil
	}
	if err := CheckTierModel(string(tier), ModelTier{Launcher: launcher, Model: model, Effort: effort}, nil); err != nil {
		return assistantwire.ModelBulkSkipInvalidModel, i18n.Localize(err, l), nil
	}
	return "", "", nil
}

func (h modelBulkHost) ListConversationPicks(ctx context.Context) ([]assistantwire.ModelConversationPickOverride, error) {
	h.c.modelPicks.mu.Lock()
	if !h.c.modelPicksLocked(ctx) {
		h.c.modelPicks.mu.Unlock()
		return nil, i18n.Err("assistant-model_pick.err_unreadable")
	}
	plain := maps.Clone(h.c.modelPicks.m)
	h.c.modelPicks.mu.Unlock()
	providers, out, seen := h.c.ModelProviders(ctx), []assistantwire.ModelConversationPickOverride{}, map[string]bool{}
	for _, sid := range slices.Sorted(maps.Keys(plain)) {
		p := plain[sid]
		seen[sid] = true
		out = append(out, assistantwire.ModelConversationPickOverride{
			SessionID: wireids.SessionID(sid), MachineID: wireids.MachineID(p.MachineID),
			Title:   cmp.Or(h.svc.ConversationTitle(ctx, p.MachineID, sid), textfmt.Short(sid)),
			Current: h.c.BindingSummary(assistantwire.ModelBinding{Provider: LauncherProvider(p.Launcher), Model: p.Model, Effort: p.Effort}, providers),
			Role:    h.svc.ConversationRole(ctx, sid), Source: p.Source, PickedAt: p.At,
		})
	}
	if h.c.host.StoreInstalled() {
		if rows, _, err := h.c.host.LogicalIndex(); err == nil {
			for _, conv := range rows {
				if a, ok := conv.Active(); ok && !conv.Deleted && a.Ordinal > 1 && (a.Model != "" || a.Effort != "") && !seen[conv.SessionID] {
					out = append(out, assistantwire.ModelConversationPickOverride{
						SessionID: wireids.SessionID(conv.SessionID), MachineID: wireids.MachineID(conv.MachineID),
						Title:   cmp.Or(h.svc.ConversationTitle(ctx, conv.MachineID, conv.SessionID), textfmt.Short(conv.SessionID)),
						Logical: true, Role: h.svc.ConversationRole(ctx, conv.SessionID),
						Current: h.c.BindingSummary(assistantwire.ModelBinding{Provider: LauncherProvider(a.Launcher), Model: a.Model, Effort: a.Effort}, providers),
					})
				}
			}
		}
	}
	return out, nil
}

func (h modelBulkHost) ConversationEngine(ctx context.Context, machine, session string) string {
	sess, ok := h.c.host.Session(ctx, machine, session)
	if !ok {
		return ""
	}
	return AssistantKind(sess.Agent)
}

func (h modelBulkHost) ProviderEngine(ctx context.Context, provider assistantwire.ModelProviderID) string {
	name, ok := strings.CutPrefix(string(provider), "launcher.")
	if !ok {
		return ""
	}
	return AssistantKind(h.c.LauncherAgent(ctx, h.c.host.Settings(ctx).machineID, name))
}

func (h modelBulkHost) ListRoutineOverrides(ctx context.Context) ([]assistantwire.ModelRoutineOverride, error) {
	providers, out := h.c.ModelProviders(ctx), []assistantwire.ModelRoutineOverride{}
	for _, tv := range h.svc.ListScheduledTasks(ctx) {
		r, err := h.c.ModelRecord(ctx, "task."+tv.ID)
		if err != nil {
			return nil, err
		}
		if r.Binding.Provider != "" || r.Binding.Model != "" || r.Binding.Effort != "" || !(&r.Binding.Orchestrator).Empty() {
			out = append(out, assistantwire.ModelRoutineOverride{
				TaskID:  assistantwire.ScheduledTaskID(tv.ID),
				Title:   cmp.Or(tv.Label, tv.ID),
				Current: h.c.BindingSummary(r.Binding, providers),
			})
		}
	}
	return out, nil
}

func (h modelBulkHost) ApplyBulkChanges(ctx context.Context, actorKind, actorName string, purposes []assistantwire.ModelBulkPurposeWrite, profileID assistantwire.ModelProfileID, tiers []assistantwire.ModelBulkTierWrite) (assistantwire.ModelRollbackID, error) {
	res, err := h.ApplyBulkChangesV4(ctx, actorKind, actorName, modelbulk.BulkApplyOptions{Purposes: purposes, ProfileID: profileID, Tiers: tiers})
	return res.RollbackID, err
}

func (h modelBulkHost) ApplyBulkChangesV4(ctx context.Context, actorKind, actorName string, opts modelbulk.BulkApplyOptions) (modelbulk.BulkApplyResult, error) {
	state, err := h.c.ReadModelProfileState(ctx)
	if err != nil {
		return modelbulk.BulkApplyResult{}, err
	}
	now, by, providers := time.Now().UTC(), ProfileActor{Kind: actorKind, Name: actorName}, h.c.ModelProviders(ctx)
	img, writes, changed := ModelProfileImage{Profile: state.Active, At: now, Purposes: map[string]assistantwire.ModelBinding{}}, map[string]any{}, []string{}
	for _, pw := range opts.Purposes {
		id := string(pw.PurposeID)
		p, err := h.c.ModelPurpose(ctx, id, providers)
		if err != nil {
			return modelbulk.BulkApplyResult{}, err
		}
		next := assistantwire.ModelBinding{ConfigDir: p.Override.ConfigDir, PermissionMode: p.Override.PermissionMode}
		if !pw.ClearOverride {
			next.Provider, next.Model, next.Effort = string(pw.Provider), pw.Model, pw.Effort
			if next.PermissionMode != "" {
				if base, _, berr := h.c.ModelBaseline(ctx, p); berr == nil && h.c.ValidateModel(ctx, p, EffectiveModel(p, base, next), providers) != nil {
					next.PermissionMode = ""
				}
			}
		}
		img.Purposes[id] = p.Override
		writes[ModelRecordKey(id)] = ModelRecord{Revision: p.Revision + 1, Binding: next}
		changed = append(changed, id)
	}
	var out modelbulk.BulkApplyResult
	targetProfileID := opts.ProfileID
	if opts.CreateProfile || ((len(opts.Tiers) > 0 || opts.ActivateProfile || opts.SaveBalancedProfile) && targetProfileID != "") {
		ps, err := h.c.ModelProfilesLocked(ctx)
		if err != nil {
			return modelbulk.BulkApplyResult{}, err
		}
		stored, _ := h.c.ReadStoredLaunchers(ctx)
		agentFor := func(machine, name string) string {
			return h.c.LauncherAgent(ctx, cmp.Or(machine, h.c.host.Settings(ctx).machineID), name)
		}
		changedProfiles := false
		if opts.CreateProfile {
			var existingIDs []string
			for _, p := range ps.Profiles {
				existingIDs = append(existingIDs, p.ID)
			}
			newID := modelbulk.UniqueProfileID(existingIDs, "balanced")
			purps, launchers, tiers, err := h.c.CaptureModels(ctx)
			if err != nil {
				return modelbulk.BulkApplyResult{}, err
			}
			if tiers == nil {
				tiers = map[string]ModelTier{}
			}
			for _, tn := range []string{"core", "dev"} {
				if _, ok := tiers[tn]; !ok {
					tiers[tn] = ModelTier{Launcher: "claude", Aliases: modelbulk.SeededTierAliases(tn)}
				}
			}
			ps.Profiles = append(ps.Profiles, ModelProfile{
				ID: string(newID), Name: cmp.Or(opts.CreateProfileName, "Balanced"), Description: opts.CreateProfileDesc,
				Purposes: purps, Launchers: launchers, Tiers: tiers, UpdatedAt: now,
			})
			targetProfileID, out.CreatedProfileID, out.ActiveProfileID = newID, newID, newID
			img.CreatedProfileID = newID
			state.Active, state.At, state.By = string(newID), now, by
			changed = append(changed, "profile."+string(newID))
			changedProfiles = true
		}
		if opts.SaveBalancedProfile && opts.SavedBalancedProfileID != "" && targetProfileID != opts.SavedBalancedProfileID {
			saved, created, err := h.saveBalancedProfile(ctx, &ps, targetProfileID, opts, now)
			if err != nil {
				return modelbulk.BulkApplyResult{}, err
			}
			if saved {
				if created {
					// An undo removes a plan this switch made; one it updated stays (it holds the pool the undo restores).
					img.CreatedProfileIDs = append(img.CreatedProfileIDs, opts.SavedBalancedProfileID)
				}
				out.SavedBalancedProfileNew = created
				changed = append(changed, "profile."+string(opts.SavedBalancedProfileID))
				changedProfiles = true
			}
		}
		if pi := slices.IndexFunc(ps.Profiles, func(p ModelProfile) bool { return p.ID == string(targetProfileID) }); pi >= 0 {
			if opts.ActivateProfile && state.Active != string(targetProfileID) {
				state.Active, state.At, state.By = string(targetProfileID), now, by
			}
			prevTiers := map[string]ModelTier{}
			if ps.Profiles[pi].Tiers == nil {
				ps.Profiles[pi].Tiers = map[string]ModelTier{}
			}
			for _, tw := range opts.Tiers {
				tn := string(tw.Tier)
				cur, ok := ps.Profiles[pi].Tiers[tn]
				if !ok && !opts.CreateProfile {
					continue
				}
				if ok && !opts.CreateProfile {
					prevTiers[tn] = CloneModelProfile(ModelProfile{Tiers: map[string]ModelTier{tn: cur}}).Tiers[tn]
				}
				cur.Candidates, cur.Runtime, cur.Channel, cur.Orchestrator = nil, "", "", proto.OrchestratorConfig{}
				if len(tw.Candidates) > 1 {
					cands := make([]TierCandidate, 0, len(tw.Candidates))
					for _, cw := range tw.Candidates {
						cand := TierCandidate{Launcher: cw.Launcher, Model: cw.Model, Effort: cw.Effort, Speed: cur.Speed, PermissionMode: cur.PermissionMode}
						if cand.PermissionMode != "" && checkTierCandidate(tn, cand, stored, agentFor) != nil {
							cand.PermissionMode = ""
						}
						cands = append(cands, cand)
					}
					cur.Candidates = cands
					cur.SetFirst(cands[0])
					cur.CandidatePolicy = "" // pace
					cur.Balanced = tw.Balanced
				} else {
					cand := TierCandidate{Launcher: tw.Launcher, Model: tw.Model, Effort: tw.Effort, Speed: cur.Speed, PermissionMode: cur.PermissionMode}
					if cand.PermissionMode != "" && checkTierCandidate(tn, cand, stored, agentFor) != nil {
						cand.PermissionMode = ""
					}
					cur.SetFirst(cand)
					cur.CandidatePolicy, cur.Balanced = "", false
				}
				cur.Normalize()
				ps.Profiles[pi].Tiers[tn] = cur
				changed = append(changed, "tiers."+tn)
				changedProfiles = true
			}
			if len(prevTiers) > 0 {
				img.ProfileTiers = map[string]map[string]ModelTier{string(targetProfileID): prevTiers}
			}
			if changedProfiles {
				ps.Revision++
				ps.Profiles[pi].UpdatedAt = now
				writes[ModelProfilesKey] = ps
			}
		}
	}
	if opts.UpdatePurposeFallbacks {
		prevFB := modelbulk.ClonePurposeFallbacksMap(h.c.purposeFallbacks(ctx))
		img.PurposeFallbacks = &prevFB
		nextFB := modelbulk.ClonePurposeFallbacksMap(prevFB)
		maps.Copy(nextFB, opts.PurposeFallbacks)
		writes[PurposeFallbacksKey] = nextFB
		changed = append(changed, "purpose_fallbacks")
	}
	if opts.UpdateDirectionPins {
		prevPins, err := h.ReadDirectionPins(ctx)
		if err != nil {
			return modelbulk.BulkApplyResult{}, err
		}
		prevCopy := maps.Clone(prevPins)
		img.DirectionPins = &prevCopy
		writes[modelbulk.DirectionPinsKey] = maps.Clone(opts.DirectionPins)
		changed = append(changed, "direction_pins")
	}
	state.pushRollback(img)
	state.record(ModelProfileEvent{At: now, Action: "switch", From: img.Profile, To: state.Active, By: by, Changed: changed})
	writes[ModelProfileStateKey] = state
	if err := h.c.putModelProfileSettings(ctx, writes); err != nil {
		return modelbulk.BulkApplyResult{}, err
	}
	if opts.UpdateDirectionPins {
		h.c.directionPins.SyncMemory(opts.DirectionPins)
	}
	if state.Previous != nil {
		out.RollbackID = state.Previous.ID
	}
	out.ActiveProfileID = assistantwire.ModelProfileID(state.Active)
	return out, nil
}

func (h modelBulkHost) SwitchSourcesSnapshot(ctx context.Context) (modelbulk.SwitchSourcesInput, error) {
	providers, stored := h.c.ModelProviders(ctx), h.c.StoredLaunchers(ctx)
	storedByName := make(map[string]StoredLauncher, len(stored))
	for _, sl := range stored {
		storedByName[sl.Name] = sl
	}
	catalog, _ := h.c.channelCatalog(ctx)
	caps := h.c.RuntimeCaps(ctx)
	cfg := h.c.host.Settings(ctx)
	var usage []proto.UsageAccount
	if dl := h.c.host.DeviceLayer(); dl != nil {
		usage = dl.UsageAccounts(ctx)
	}
	out := modelbulk.SwitchSourcesInput{UsageAccounts: usage}
	if b, err := h.c.ResolveModel(ctx, "assistant"); err == nil {
		out.CurrentAssistantProvider = assistantwire.ModelProviderID(b.Provider)
	}
	h.c.models.Mu.Lock()
	if pid, pname, tiers, hasActive, err := h.ActiveProfileTiers(ctx); err == nil && hasActive {
		out.ActiveProfileID, out.ActiveProfileName, out.ActiveTiers = pid, pname, tiers
	}
	h.c.models.Mu.Unlock()
	for _, d := range h.c.host.DeviceList(ctx) {
		out.Machines = append(out.Machines, modelbulk.SourceMachineInput{ID: wireids.MachineID(d.ID), Name: cmp.Or(d.Name, d.ID), Online: d.Online || d.Reachable})
	}
	for _, hr := range h.c.healthRecordsFor(ctx, "", "", "") {
		var resets time.Time
		if hr.ResetsAt != nil {
			resets = *hr.ResetsAt
		}
		out.Health = append(out.Health, modelbulk.SourceHealthInput{
			Machine: wireids.MachineID(hr.Machine), Launcher: hr.Launcher, Channel: hr.Channel, ChannelKind: hr.ChannelKind,
			State: assistantwire.LauncherHealthState(hr.State), Kind: assistantwire.LauncherErrorKind(hr.Kind),
			Error: assistantwire.LauncherErrorText(hr.Error), CheckedAt: hr.CheckedAt, ResetsAt: resets, Endpoints: hr.Endpoints,
		})
	}
	for _, ch := range catalog {
		ci := modelbulk.SourceChannelInput{Name: ch.Name, DisplayName: ch.DisplayName}
		if ext := ch.Extension.wire(); ext != nil {
			ci.ExtensionSync = &assistantwire.ModelSwitchExtensionSync{
				ExtensionID: ext.ExtensionID, Mode: ext.Mode, HealthState: ext.HealthState, DegradedReason: ext.DegradedReason, LastSyncedAt: ext.LastSyncedAt,
			}
		}
		if ch.Quota != nil {
			ci.QuotaSource, ci.QuotaProvider = ch.Quota.Source, ch.Quota.Provider
		}
		for _, run := range ch.Runs(caps) {
			ci.Entries = append(ci.Entries, modelbulk.SourceChannelEntryInput{
				ProviderID: assistantwire.ModelProviderID("launcher." + run.Name), Runtime: run.Runtime, API: run.API,
				Protocol: run.Protocol, DefaultModel: run.Model,
			})
		}
		out.Channels = append(out.Channels, ci)
	}
	for _, p := range providers {
		ln, _ := strings.CutPrefix(p.ID, "launcher.")
		sl := storedByName[ln]
		var mids []wireids.MachineID
		for _, m := range p.Machines {
			mids = append(mids, wireids.MachineID(m))
		}
		qSrc, qProv := "", ""
		if ln != "" {
			if pool, ok := h.c.GatewayPoolFor(ctx, cfg.machineID, ln); ok {
				qSrc, qProv = pool.Source, pool.Provider
			}
		}
		out.Providers = append(out.Providers, modelbulk.SourceProviderInput{
			ID: assistantwire.ModelProviderID(p.ID), Name: p.Name, Kind: assistantwire.ModelProviderKind(p.Kind), Source: p.Source, Agent: p.Agent,
			API: p.API, Model: p.Model, Machines: mids, Hidden: p.Hidden, Models: p.Models,
			ChannelAlias: sl.ChannelAlias, QuotaSource: qSrc, QuotaProv: qProv,
		})
	}
	return out, nil
}

func (h modelBulkHost) ListDirectionLeadInfos(ctx context.Context) ([]modelbulk.DirectionLeadInfo, error) {
	return h.svc.ListDirectionLeadInfos(ctx)
}

func (h modelBulkHost) ReadDirectionPins(ctx context.Context) (map[string]assistantwire.DirectionModelPin, error) {
	return h.c.directionPins.All(ctx, h.c.pinStore())
}

func (h modelBulkHost) SaveDirectionPin(ctx context.Context, pin assistantwire.DirectionModelPin) error {
	return h.c.directionPins.Set(ctx, h.c.pinStore(), pin)
}

func (h modelBulkHost) DeleteDirectionPin(ctx context.Context, dirID wireids.ConversationID) error {
	_, err := h.c.directionPins.Delete(ctx, h.c.pinStore(), string(dirID))
	return err
}

func (h modelBulkHost) ValidateDirectionPinTarget(ctx context.Context, provider assistantwire.ModelProviderID, model, effort string) error {
	if h.SourceNotLoggedIn(ctx, provider) {
		return i18n.Err("assistant-model_bulk.err_source_not_logged_in")
	}
	providers := h.c.ModelProviders(ctx)
	pi := slices.IndexFunc(providers, func(p ModelProvider) bool { return p.ID == string(provider) })
	if pi < 0 {
		return i18n.Err("assistant-model_bulk.err_provider_missing")
	}
	p := providers[pi]
	if p.Kind == "plugin" {
		return i18n.Err("assistant-model_bulk.err_pin_unsupported")
	}
	if p.Kind == "api" && !MessagesAPI(p.API) {
		return i18n.Err("assistant-model_bulk.err_pin_background_only")
	}
	ln, ok := strings.CutPrefix(string(provider), "launcher.")
	if !ok || ln == "" || proto.IsExternalLauncher(ln) || p.Source == "external" {
		return i18n.Err("assistant-model_bulk.err_pin_unsupported")
	}
	for _, pid := range []assistantwire.ModelPurposeID{"assistant", "agent.new"} {
		code, reason, err := h.ValidatePurposeTarget(ctx, pid, provider, model, effort)
		if err != nil {
			return err
		}
		if code != "" {
			return errors.New(reason)
		}
	}
	return nil
}

func (h modelBulkHost) HandoffDirectionPin(ctx context.Context, dirID wireids.ConversationID, machine wireids.MachineID, pin *assistantwire.DirectionModelPin) (assistantwire.DirectionPinHandoffState, assistantwire.ModelSwitchOperationID, error) {
	return h.svc.HandoffDirectionPin(ctx, dirID, machine, pin)
}

func (h modelBulkHost) ListResidentConversations(ctx context.Context) ([]modelbulk.ResidentConversationInfo, error) {
	return h.svc.ListResidentConversations(ctx)
}

func (h modelBulkHost) TriggerImmediateHandoff(ctx context.Context, machine wireids.MachineID, session wireids.SessionID, launcher, model, effort string) (assistantwire.ModelSwitchOperationID, bool, bool, error) {
	return h.svc.TriggerImmediateHandoff(ctx, machine, session, launcher, model, effort)
}

func (h modelBulkHost) SwitchOperationState(ctx context.Context, machine wireids.MachineID, session wireids.SessionID, opID assistantwire.ModelSwitchOperationID) (assistantwire.ModelSwitchBatchItemState, string) {
	return h.svc.SwitchOperationState(ctx, machine, session, opID)
}

func (h modelBulkHost) IsDirectAPIFallbackCallable(ctx context.Context, provider assistantwire.ModelProviderID, model, effort string) bool {
	b := assistantwire.ModelBinding{Provider: string(provider), Model: model, Effort: effort}
	if checkExternalPurpose(b) != nil {
		return false
	}
	cfg, err := h.c.ApiConfig(ctx, b)
	return err == nil && cfg.Configured() && cfg.RunLauncher == ""
}

func (h modelBulkHost) SourceNotLoggedIn(ctx context.Context, provider assistantwire.ModelProviderID) bool {
	ln, ok := strings.CutPrefix(string(provider), "launcher.")
	if !ok || ln == "" {
		return false
	}
	nativeCh := proto.NativeChannel(ln)
	matched, nli := 0, 0
	for _, hr := range h.c.healthRecordsFor(ctx, "", "", "") {
		if hr.Channel == nativeCh || (hr.ChannelKind == proto.ChannelNative && hr.Launcher == ln) {
			matched++
			if hr.State == HealthNotLoggedIn {
				nli++
			}
		}
	}
	return matched > 0 && nli == matched
}

func (h modelBulkHost) ClearConversationPicks(ctx context.Context, picks []assistantwire.ModelConversationPickOverride) error {
	st := h.c.host.Store()
	if st == nil {
		return i18n.Err("assistant-models.err_no_database")
	}
	var plain []string
	for i, p := range picks {
		if p.Logical {
			if err := h.c.SetModelPick(ctx, string(p.SessionID), nil); err != nil {
				return errors.Join(err, h.svc.MarkFollowing(ctx, picks[:i]))
			}
		} else {
			plain = append(plain, string(p.SessionID))
		}
	}
	if len(plain) > 0 {
		h.c.modelPicks.Write.Lock()
		h.c.modelPicks.mu.Lock()
		if !h.c.modelPicksLocked(ctx) {
			h.c.modelPicks.mu.Unlock()
			h.c.modelPicks.Write.Unlock()
			return i18n.Err("assistant-model_pick.err_unreadable")
		}
		next := maps.Clone(h.c.modelPicks.m)
		h.c.modelPicks.mu.Unlock()
		for _, sid := range plain {
			delete(next, sid)
		}
		if err := st.PutSetting(ctx, ModelPicksKey, next); err != nil {
			h.c.modelPicks.Write.Unlock()
			return err
		}
		h.c.modelPicks.mu.Lock()
		h.c.modelPicks.m = next
		h.c.modelPicks.mu.Unlock()
		h.c.modelPicks.Write.Unlock()
	}
	return h.svc.MarkFollowing(ctx, picks)
}

func (h modelBulkHost) ClearRoutineOverrides(ctx context.Context, routines []assistantwire.ModelRoutineOverride) error {
	for _, rt := range routines {
		id := "task." + string(rt.TaskID)
		r, err := h.c.ModelRecord(ctx, id)
		if err != nil {
			return err
		}
		if err := h.c.SaveModelRecord(ctx, id, r.Revision, assistantwire.ModelBinding{PermissionMode: r.Binding.PermissionMode}); err != nil {
			return err
		}
	}
	return nil
}

func (h modelBulkHost) NotifyModelConfigChanged(ctx context.Context, publishSnapshot bool) {
	state, _ := h.c.ReadModelProfileState(ctx)
	h.c.host.ProfileChanged(ctx)
	h.c.ProfileEvent(ctx, state.Active)
	if publishSnapshot {
		h.svc.Publish(ctx)
	}
}
