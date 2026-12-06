package assistant

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/assistant/modelbulk"
	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/textfmt"
	"github.com/nwverse/persona/server/internal/wireids"
)

// modelBulkHost is what Switch all models (modelbulk, #22934) takes from the assistant: the model configuration from
// the models component, and the conversations with a model of their own, named and placed by the Service.
type modelBulkHost struct{ *Service }

var _ modelbulk.Host = modelBulkHost{}

func (h modelBulkHost) LockModels() func() {
	h.models().LockModels()
	return h.models().UnlockModels
}

func (h modelBulkHost) RequestCtxLang(ctx context.Context) i18n.Lang {
	return h.models().RequestCtxLang(ctx)
}

func (h modelBulkHost) CategoryPurposeIDs() []assistantwire.ModelPurposeID {
	return purposeIDs(models.ModelCategoryIDs)
}

func (h modelBulkHost) SubPurposeIDs() []assistantwire.ModelPurposeID {
	return purposeIDs(models.BulkSubPurposeIDs)
}

func purposeIDs(ids []string) []assistantwire.ModelPurposeID {
	out := make([]assistantwire.ModelPurposeID, len(ids))
	for i, id := range ids {
		out[i] = assistantwire.ModelPurposeID(id)
	}
	return out
}

func (h modelBulkHost) ModelProviderInfo(ctx context.Context, id assistantwire.ModelProviderID) (string, bool, string, bool) {
	return h.models().BulkProviderInfo(ctx, id)
}

func (h modelBulkHost) PurposeSnapshot(ctx context.Context, id assistantwire.ModelPurposeID) (string, assistantwire.ModelPurposeID, bool, bool, assistantwire.ModelBindingSummary, assistantwire.ModelBindingSummary, error) {
	return h.models().BulkPurposeSnapshot(ctx, id)
}

func (h modelBulkHost) ValidatePurposeTarget(ctx context.Context, id assistantwire.ModelPurposeID, provider assistantwire.ModelProviderID, model, effort string) (assistantwire.ModelBulkSkipCode, string, error) {
	return h.models().BulkCheckPurpose(ctx, id, provider, model, effort)
}

func (h modelBulkHost) ActiveProfileTiers(ctx context.Context) (assistantwire.ModelProfileID, string, []assistantwire.ModelBulkTierSnapshot, bool, error) {
	return h.models().BulkActiveProfileTiers(ctx)
}

func (h modelBulkHost) ValidateTierTarget(ctx context.Context, tier assistantwire.ModelTierName, launcher, model, effort string) (assistantwire.ModelBulkSkipCode, string, error) {
	return h.models().BulkCheckTier(ctx, tier, launcher, model, effort)
}

// ListConversationPicks are the conversations with a model of their own: what each is to the assistant (the main
// conversation, a resident supervisor), what it runs on, and how and when it came to have it, as far as recorded.
func (h modelBulkHost) ListConversationPicks(ctx context.Context) ([]assistantwire.ModelConversationPickOverride, error) {
	plain, ok := h.models().ModelPicksNow(ctx)
	if !ok {
		return nil, i18n.Err("assistant-model_pick.err_unreadable")
	}
	cfg, providers := h.settings(ctx), h.models().ModelProviders(ctx)
	role := func(sid string) assistantwire.ModelConversationRole {
		switch {
		case sid == cfg.Main:
			return assistantwire.ModelConversationMain
		case slices.Contains(cfg.Leaders, sid):
			return assistantwire.ModelConversationSupervisor
		}
		return ""
	}
	title := func(machine, sid string) string {
		return cmp.Or(h.conversationTitle(ctx, machine, sid), textfmt.Short(sid))
	}
	out, seen := []assistantwire.ModelConversationPickOverride{}, map[string]bool{}
	for _, sid := range slices.Sorted(maps.Keys(plain)) {
		p := plain[sid]
		seen[sid] = true
		out = append(out, assistantwire.ModelConversationPickOverride{
			SessionID: wireids.SessionID(sid), MachineID: wireids.MachineID(p.MachineID), Title: title(p.MachineID, sid),
			Current: models.BindingSummary(assistantwire.ModelBinding{Provider: models.LauncherProvider(p.Launcher), Model: p.Model, Effort: p.Effort}, providers),
			Role:    role(sid), Source: p.Source, PickedAt: p.At,
		})
	}
	if h.storeInstalled() {
		if rows, _, err := h.logicalIndex(); err == nil {
			for _, c := range rows {
				if a, ok := c.Active(); ok && !c.Deleted && a.Ordinal > 1 && (a.Model != "" || a.Effort != "") && !seen[c.SessionID] {
					out = append(out, assistantwire.ModelConversationPickOverride{
						SessionID: wireids.SessionID(c.SessionID), MachineID: wireids.MachineID(c.MachineID), Title: title(c.MachineID, c.SessionID), Logical: true, Role: role(c.SessionID),
						Current: models.BindingSummary(assistantwire.ModelBinding{Provider: models.LauncherProvider(a.Launcher), Model: a.Model, Effort: a.Effort}, providers),
					})
				}
			}
		}
	}
	return out, nil
}

// ConversationEngine is the kind of agent the conversation runs, as the node tells it; "" when the conversation isn't
// listed or its kind is unknown.
func (h modelBulkHost) ConversationEngine(ctx context.Context, machine, session string) string {
	c, ok := h.session(ctx, machine, session)
	if !ok {
		return ""
	}
	return models.AssistantKind(c.Agent)
}

// ProviderEngine is the kind of agent a launcher provider runs on the assistant's computer; "" for another provider or
// when it can't be told.
func (h modelBulkHost) ProviderEngine(ctx context.Context, provider assistantwire.ModelProviderID) string {
	name, ok := strings.CutPrefix(string(provider), "launcher.")
	if !ok {
		return ""
	}
	return models.AssistantKind(h.models().LauncherAgent(ctx, h.settings(ctx).MachineID, name))
}

func (h modelBulkHost) ListRoutineOverrides(ctx context.Context) ([]assistantwire.ModelRoutineOverride, error) {
	return h.models().RoutineModelOverrides(ctx)
}

func (h modelBulkHost) ApplyBulkChanges(ctx context.Context, actorKind, actorName string, purposes []assistantwire.ModelBulkPurposeWrite, profileID assistantwire.ModelProfileID, tiers []assistantwire.ModelBulkTierWrite) (assistantwire.ModelRollbackID, error) {
	return h.models().BulkApply(ctx, models.ProfileActor{Kind: actorKind, Name: actorName}, purposes, profileID, tiers)
}

// ClearConversationPicks takes the conversations' own models away: each follows the defaults from its next turn,
// through the usual handoff when that means another launcher.
func (h modelBulkHost) ClearConversationPicks(ctx context.Context, picks []assistantwire.ModelConversationPickOverride) error {
	if h.store() == nil {
		return i18n.Err("assistant-models.err_no_database")
	}
	var plain []string
	for _, p := range picks {
		if p.Logical {
			if err := h.models().SetModelPick(ctx, string(p.SessionID), nil); err != nil {
				return err
			}
			continue
		}
		plain = append(plain, string(p.SessionID))
	}
	return h.models().DropModelPicks(ctx, plain)
}

func (h modelBulkHost) ClearRoutineOverrides(ctx context.Context, routines []assistantwire.ModelRoutineOverride) error {
	return h.models().ClearRoutineModels(ctx, routines)
}

func (h modelBulkHost) NotifyModelConfigChanged(ctx context.Context, publishSnapshot bool) {
	state, _ := h.models().ReadModelProfileState(ctx)
	h.ProfileChanged(ctx)
	h.models().ProfileEvent(ctx, state.Active)
	if publishSnapshot {
		h.publish(ctx)
	}
}
