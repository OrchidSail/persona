package models

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/proto"
)

// What Switch all models (modelbulk, #22934) reads and writes of the model configuration: the purposes' and the
// active profile's Agent presets' bindings, whether a target can run on each, one write of them all with a rollback
// point, and the conversations' and scheduled tasks' own models. The root's modelBulkHost hands these to modelbulk.

// BulkSubPurposeIDs are the uses set apart from their category that Switch all models may also write.
var BulkSubPurposeIDs = []string{PurposeAgent, PurposeLarkAgent, PurposeSupervise, kb.PurposeMeetingRoom, kb.PurposeMeetingMinutes, PurposeMain}

// BindingSummary is b as Switch all models shows it, its provider named from providers.
func BindingSummary(b assistantwire.ModelBinding, providers []ModelProvider) assistantwire.ModelBindingSummary {
	name := ""
	for _, v := range providers {
		if v.ID == b.Provider {
			name = v.Name
			break
		}
	}
	return assistantwire.ModelBindingSummary{Provider: assistantwire.ModelProviderID(b.Provider), ProviderName: cmp.Or(name, strings.TrimPrefix(b.Provider, "launcher.")), Model: b.Model, Effort: b.Effort}
}

// BulkProviderInfo is provider id's name, whether it is a launcher and its default model; ok is false for one the
// assistant doesn't know.
func (c *Component) BulkProviderInfo(ctx context.Context, id assistantwire.ModelProviderID) (name string, launcher bool, model string, ok bool) {
	for _, v := range c.ModelProviders(ctx) {
		if v.ID == string(id) {
			return v.Name, v.Kind == "launcher", v.Model, true
		}
	}
	if n, found := strings.CutPrefix(string(id), "launcher."); found {
		if l, found := c.ConfiguredLauncher(ctx, c.host.Settings(ctx).machineID, n); found {
			return cmp.Or(l.DisplayName, l.Name), true, l.Model, true
		}
	}
	return "", false, "", false
}

// BulkPurposeSnapshot is purpose id as Switch all models plans over it: its name, the category it is set apart from,
// whether it is editable, whether it has an override of its own, and its effective and own bindings.
func (c *Component) BulkPurposeSnapshot(ctx context.Context, id assistantwire.ModelPurposeID) (string, assistantwire.ModelPurposeID, bool, bool, assistantwire.ModelBindingSummary, assistantwire.ModelBindingSummary, error) {
	providers := c.ModelProviders(ctx)
	p, err := c.ModelPurpose(ctx, string(id), providers)
	if err != nil {
		return "", "", false, false, assistantwire.ModelBindingSummary{}, assistantwire.ModelBindingSummary{}, err
	}
	has := p.Override.Provider != "" || p.Override.Model != "" || p.Override.Effort != "" || !(&p.Override.Orchestrator).Empty()
	return p.Name, assistantwire.ModelPurposeID(p.Parent), len(p.Fields) > 0, has, BindingSummary(p.Effective, providers), BindingSummary(p.Override, providers), nil
}

// BulkCheckPurpose says why purpose id can't take the target, as saving it in Settings would: a skip code and its
// reason, or neither when it can. err is a failure to check.
func (c *Component) BulkCheckPurpose(ctx context.Context, id assistantwire.ModelPurposeID, provider assistantwire.ModelProviderID, model, effort string) (assistantwire.ModelBulkSkipCode, string, error) {
	l, providers := c.RequestCtxLang(ctx), c.ModelProviders(ctx)
	p, err := c.ModelPurpose(ctx, string(id), providers)
	if err != nil {
		return "", "", err
	}
	b := assistantwire.ModelBinding{Provider: string(provider), Model: model, Effort: effort, ConfigDir: p.Override.ConfigDir}
	if p.Kind == "launcher" {
		if err := CheckModelID(b.Model); err != nil {
			return assistantwire.ModelBulkSkipInvalidModel, i18n.Localize(err, l), nil
		}
	}
	base, _, err := c.ModelBaseline(ctx, p)
	if err != nil {
		return "", "", err
	}
	effective := EffectiveModel(p, base, b)
	if body, err := c.TriageInUse(ctx, p.ID, effective); err != nil {
		return "", "", err
	} else if body != nil {
		return assistantwire.ModelBulkSkipTriageInUse, cmp.Or(fmt.Sprint(body["error"]), i18n.T(l, "assistant-model_bulk.skip_triage_in_use")), nil
	}
	if b.Effort != "" && p.Kind == "api" {
		config, err := c.ApiConfig(ctx, effective)
		if err != nil {
			return assistantwire.ModelBulkSkipIncompatible, i18n.Localize(err, l), nil
		}
		if !MessagesAPI(config.API) && config.API != "responses" && config.API != "chat" {
			return assistantwire.ModelBulkSkipIncompatible, i18n.T(l, "assistant-models.err_api_effort"), nil
		}
	}
	if err := c.ValidateModel(ctx, p, effective, providers); err != nil {
		return assistantwire.ModelBulkSkipIncompatible, i18n.Localize(err, l), nil
	}
	return "", "", nil
}

// BulkActiveProfileTiers are the active profile's Agent presets; has is false with no profile in use.
func (c *Component) BulkActiveProfileTiers(ctx context.Context) (assistantwire.ModelProfileID, string, []assistantwire.ModelBulkTierSnapshot, bool, error) {
	state, err := c.ReadModelProfileState(ctx)
	if err != nil || state.Active == "" {
		return "", "", nil, false, err
	}
	ps, err := c.ModelProfilesLocked(ctx)
	if err != nil {
		return "", "", nil, false, err
	}
	i := slices.IndexFunc(ps.Profiles, func(p ModelProfile) bool { return p.ID == state.Active })
	if i < 0 {
		return "", "", nil, false, nil
	}
	p, providers := ps.Profiles[i], c.ModelProviders(ctx)
	out := make([]assistantwire.ModelBulkTierSnapshot, 0, len(p.Tiers))
	for _, name := range slices.Sorted(maps.Keys(p.Tiers)) {
		t := p.Tiers[name]
		out = append(out, assistantwire.ModelBulkTierSnapshot{Tier: assistantwire.ModelTierName(name), Launcher: t.Launcher, MultiCandidate: len(t.Candidates) > 1,
			Current: BindingSummary(assistantwire.ModelBinding{Provider: LauncherProvider(t.Launcher), Model: t.Model, Effort: t.Effort}, providers)})
	}
	return assistantwire.ModelProfileID(p.ID), p.Name, out, true, nil
}

// BulkCheckTier says why preset tier can't take the target, as saving the profile would.
func (c *Component) BulkCheckTier(ctx context.Context, tier assistantwire.ModelTierName, launcher, model, effort string) (assistantwire.ModelBulkSkipCode, string, error) {
	l := c.RequestCtxLang(ctx)
	stored, err := c.ReadStoredLaunchers(ctx)
	if err != nil {
		return "", "", err
	}
	if err := checkTierCandidate(string(tier), TierCandidate{Launcher: launcher, Model: model, Effort: effort}, stored); err != nil {
		return assistantwire.ModelBulkSkipIncompatible, i18n.Localize(err, l), nil
	}
	if err := CheckTierModel(string(tier), ModelTier{Launcher: launcher, Model: model, Effort: effort}, nil); err != nil {
		return assistantwire.ModelBulkSkipInvalidModel, i18n.Localize(err, l), nil
	}
	return "", "", nil
}

// BulkApply writes the purposes and the profile's presets in one settings write, with a rollback point holding what
// they were, and returns the rollback point's id. The caller holds the models' lock.
func (c *Component) BulkApply(ctx context.Context, by ProfileActor, purposes []assistantwire.ModelBulkPurposeWrite, profileID assistantwire.ModelProfileID, tiers []assistantwire.ModelBulkTierWrite) (assistantwire.ModelRollbackID, error) {
	state, err := c.ReadModelProfileState(ctx)
	if err != nil {
		return "", err
	}
	now, providers := time.Now().UTC(), c.ModelProviders(ctx)
	img, writes, changed := ModelProfileImage{Profile: state.Active, At: now, Purposes: map[string]assistantwire.ModelBinding{}}, map[string]any{}, []string{}
	for _, pw := range purposes {
		id := string(pw.PurposeID)
		p, err := c.ModelPurpose(ctx, id, providers)
		if err != nil {
			return "", err
		}
		next := assistantwire.ModelBinding{ConfigDir: p.Override.ConfigDir, PermissionMode: p.Override.PermissionMode}
		if !pw.ClearOverride {
			next.Provider, next.Model, next.Effort = string(pw.Provider), pw.Model, pw.Effort
			if next.PermissionMode != "" {
				if base, _, berr := c.ModelBaseline(ctx, p); berr == nil && c.ValidateModel(ctx, p, EffectiveModel(p, base, next), providers) != nil {
					next.PermissionMode = ""
				}
			}
		}
		img.Purposes[id] = p.Override
		writes[ModelRecordKey(id)] = ModelRecord{Revision: p.Revision + 1, Binding: next}
		changed = append(changed, id)
	}
	if len(tiers) > 0 && profileID != "" {
		ps, err := c.ModelProfilesLocked(ctx)
		if err != nil {
			return "", err
		}
		if pi := slices.IndexFunc(ps.Profiles, func(p ModelProfile) bool { return p.ID == string(profileID) }); pi >= 0 {
			prevTiers := map[string]ModelTier{}
			stored, _ := c.ReadStoredLaunchers(ctx)
			if ps.Profiles[pi].Tiers == nil {
				ps.Profiles[pi].Tiers = map[string]ModelTier{}
			}
			for _, tw := range tiers {
				tn := string(tw.Tier)
				cur, ok := ps.Profiles[pi].Tiers[tn]
				if !ok {
					continue
				}
				prevTiers[tn] = CloneModelProfile(ModelProfile{Tiers: map[string]ModelTier{tn: cur}}).Tiers[tn]
				cand := TierCandidate{Launcher: tw.Launcher, Model: tw.Model, Effort: tw.Effort, Speed: cur.Speed, PermissionMode: cur.PermissionMode}
				if cand.PermissionMode != "" && checkTierCandidate(tn, cand, stored) != nil {
					cand.PermissionMode = ""
				}
				cur.Candidates, cur.Runtime, cur.Channel, cur.Orchestrator = nil, "", "", proto.OrchestratorConfig{}
				cur.SetFirst(cand)
				cur.Normalize()
				ps.Profiles[pi].Tiers[tn] = cur
				changed = append(changed, "tiers."+tn)
			}
			if len(prevTiers) > 0 {
				img.ProfileTiers = map[string]map[string]ModelTier{string(profileID): prevTiers}
				ps.Revision++
				ps.Profiles[pi].UpdatedAt = now
				writes[ModelProfilesKey] = ps
			}
		}
	}
	state.pushRollback(img)
	state.record(ModelProfileEvent{At: now, Action: "switch", From: state.Active, To: state.Active, By: by, Changed: changed})
	writes[ModelProfileStateKey] = state
	if err := c.putModelProfileSettings(ctx, writes); err != nil {
		return "", err
	}
	if state.Previous != nil {
		return assistantwire.ModelRollbackID(state.Previous.ID), nil
	}
	return "", nil
}

// ModelPicksNow is the conversations' own models as kept now, by session id; ok is false when the book can't be read.
func (c *Component) ModelPicksNow(ctx context.Context) (map[string]ModelPick, bool) {
	b := &c.modelPicks
	b.mu.Lock()
	defer b.mu.Unlock()
	if !c.modelPicksLocked(ctx) {
		return nil, false
	}
	return maps.Clone(b.m), true
}

// DropModelPicks takes the conversations sids' own models out of the book in one write: each follows the defaults
// from its next turn.
func (c *Component) DropModelPicks(ctx context.Context, sids []string) error {
	if len(sids) == 0 {
		return nil
	}
	st := c.host.Store()
	if st == nil {
		return i18n.Err("assistant-models.err_no_database")
	}
	b := &c.modelPicks
	b.Write.Lock()
	defer b.Write.Unlock()
	b.mu.Lock()
	if !c.modelPicksLocked(ctx) {
		b.mu.Unlock()
		return i18n.Err("assistant-model_pick.err_unreadable")
	}
	next := maps.Clone(b.m)
	b.mu.Unlock()
	for _, sid := range sids {
		delete(next, sid)
	}
	if err := st.PutSetting(ctx, ModelPicksKey, next); err != nil {
		return err
	}
	b.mu.Lock()
	b.m = next
	b.mu.Unlock()
	return nil
}

// RoutineModelOverrides are the scheduled tasks with a model of their own.
func (c *Component) RoutineModelOverrides(ctx context.Context) ([]assistantwire.ModelRoutineOverride, error) {
	providers, out := c.ModelProviders(ctx), []assistantwire.ModelRoutineOverride{}
	for _, tv := range c.host.TaskViews(ctx) {
		r, err := c.ModelRecord(ctx, "task."+tv.ID)
		if err != nil {
			return nil, err
		}
		if r.Binding.Provider != "" || r.Binding.Model != "" || r.Binding.Effort != "" || !(&r.Binding.Orchestrator).Empty() {
			out = append(out, assistantwire.ModelRoutineOverride{TaskID: assistantwire.ScheduledTaskID(tv.ID), Title: cmp.Or(tv.Label, tv.ID), Current: BindingSummary(r.Binding, providers)})
		}
	}
	return out, nil
}

// ClearRoutineModels takes the scheduled tasks' own models away, keeping each one's permission mode.
func (c *Component) ClearRoutineModels(ctx context.Context, routines []assistantwire.ModelRoutineOverride) error {
	for _, rt := range routines {
		id := "task." + string(rt.TaskID)
		r, err := c.ModelRecord(ctx, id)
		if err != nil {
			return err
		}
		if err := c.SaveModelRecord(ctx, id, r.Revision, assistantwire.ModelBinding{PermissionMode: r.Binding.PermissionMode}); err != nil {
			return err
		}
	}
	return nil
}
