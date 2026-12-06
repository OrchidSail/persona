package models

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/assistant/modelbulk"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/textfmt"
	"github.com/nwverse/persona/server/internal/wireids"
)

// BulkModule is Switch all models (modelbulk, #22934) on this component. The assistant hands in what only it knows:
// whether a conversation is a resident supervisor, a conversation's title, and how to publish a fresh snapshot.
func (c *Component) BulkModule(isLeader func(context.Context, string) bool, title func(ctx context.Context, machine, session string) string, publish func(context.Context)) modelbulk.Module {
	return modelbulk.NewModule(modelbulk.New(modelBulkHost{c, isLeader, title, publish}))
}

// modelBulkHost is what modelbulk takes from the assistant: the model configuration, and the conversations with a
// model of their own, named and placed as the assistant names and places them.
type modelBulkHost struct {
	c        *Component
	isLeader func(context.Context, string) bool
	title    func(ctx context.Context, machine, session string) string
	publish  func(context.Context)
}

var _ modelbulk.Host = modelBulkHost{}

func (h modelBulkHost) LockModels() func() {
	h.c.LockModels()
	return h.c.UnlockModels
}

func (h modelBulkHost) RequestCtxLang(ctx context.Context) i18n.Lang {
	return h.c.RequestCtxLang(ctx)
}

func (h modelBulkHost) CategoryPurposeIDs() []assistantwire.ModelPurposeID {
	return purposeIDs(ModelCategoryIDs)
}

func (h modelBulkHost) SubPurposeIDs() []assistantwire.ModelPurposeID {
	return purposeIDs(BulkSubPurposeIDs)
}

func purposeIDs(ids []string) []assistantwire.ModelPurposeID {
	out := make([]assistantwire.ModelPurposeID, len(ids))
	for i, id := range ids {
		out[i] = assistantwire.ModelPurposeID(id)
	}
	return out
}

func (h modelBulkHost) ModelProviderInfo(ctx context.Context, id assistantwire.ModelProviderID) (string, bool, string, bool) {
	return h.c.BulkProviderInfo(ctx, id)
}

func (h modelBulkHost) PurposeSnapshot(ctx context.Context, id assistantwire.ModelPurposeID) (string, assistantwire.ModelPurposeID, bool, bool, assistantwire.ModelBindingSummary, assistantwire.ModelBindingSummary, error) {
	return h.c.BulkPurposeSnapshot(ctx, id)
}

func (h modelBulkHost) ValidatePurposeTarget(ctx context.Context, id assistantwire.ModelPurposeID, provider assistantwire.ModelProviderID, model, effort string) (assistantwire.ModelBulkSkipCode, string, error) {
	return h.c.BulkCheckPurpose(ctx, id, provider, model, effort)
}

func (h modelBulkHost) ActiveProfileTiers(ctx context.Context) (assistantwire.ModelProfileID, string, []assistantwire.ModelBulkTierSnapshot, bool, error) {
	return h.c.BulkActiveProfileTiers(ctx)
}

func (h modelBulkHost) ValidateTierTarget(ctx context.Context, tier assistantwire.ModelTierName, launcher, model, effort string) (assistantwire.ModelBulkSkipCode, string, error) {
	return h.c.BulkCheckTier(ctx, tier, launcher, model, effort)
}

// ListConversationPicks are the conversations with a model of their own: what each is to the assistant (the main
// conversation, a resident supervisor), what it runs on, and how and when it came to have it, as far as recorded.
func (h modelBulkHost) ListConversationPicks(ctx context.Context) ([]assistantwire.ModelConversationPickOverride, error) {
	plain, ok := h.c.ModelPicksNow(ctx)
	if !ok {
		return nil, i18n.Err("assistant-model_pick.err_unreadable")
	}
	main, providers := h.c.host.Settings(ctx).main, h.c.ModelProviders(ctx)
	role := func(sid string) assistantwire.ModelConversationRole {
		switch {
		case sid == main:
			return assistantwire.ModelConversationMain
		case h.isLeader(ctx, sid):
			return assistantwire.ModelConversationSupervisor
		}
		return ""
	}
	title := func(machine, sid string) string {
		return cmp.Or(h.title(ctx, machine, sid), textfmt.Short(sid))
	}
	out, seen := plainPickOverrides(plain, providers, role, title), map[string]bool{}
	for sid := range plain {
		seen[sid] = true
	}
	if h.c.host.StoreInstalled() {
		if rows, _, err := h.c.host.LogicalIndex(); err == nil {
			for _, lc := range rows {
				if a, ok := lc.Active(); ok && !lc.Deleted && a.Ordinal > 1 && (a.Model != "" || a.Effort != "") && !seen[lc.SessionID] {
					out = append(out, assistantwire.ModelConversationPickOverride{
						SessionID: wireids.SessionID(lc.SessionID), MachineID: wireids.MachineID(lc.MachineID), Title: title(lc.MachineID, lc.SessionID), Logical: true, Role: role(lc.SessionID),
						Current: BindingSummary(assistantwire.ModelBinding{Provider: LauncherProvider(a.Launcher), Model: a.Model, Effort: a.Effort}, providers),
					})
				}
			}
		}
	}
	return out, nil
}

// plainPickOverrides are the conversations' own picks, by session id: what each is to the assistant, what it runs
// on, and who set it when.
func plainPickOverrides(plain map[string]ModelPick, providers []ModelProvider, role func(string) assistantwire.ModelConversationRole, title func(machine, sid string) string) []assistantwire.ModelConversationPickOverride {
	out := []assistantwire.ModelConversationPickOverride{}
	for _, sid := range slices.Sorted(maps.Keys(plain)) {
		p := plain[sid]
		out = append(out, assistantwire.ModelConversationPickOverride{
			SessionID: wireids.SessionID(sid), MachineID: wireids.MachineID(p.MachineID), Title: title(p.MachineID, sid),
			Current: BindingSummary(assistantwire.ModelBinding{Provider: LauncherProvider(p.Launcher), Model: p.Model, Effort: p.Effort}, providers),
			Role:    role(sid), Source: p.Source, PickedAt: p.At,
		})
	}
	return out
}

// ConversationEngine is the kind of agent the conversation runs, as the node tells it; "" when the conversation isn't
// listed or its kind is unknown.
func (h modelBulkHost) ConversationEngine(ctx context.Context, machine, session string) string {
	c, ok := h.c.host.NodeSession(machine, session)
	if !ok {
		return ""
	}
	return AssistantKind(c.Agent)
}

// ProviderEngine is the kind of agent a launcher provider runs on the assistant's computer; "" for another provider or
// when it can't be told.
func (h modelBulkHost) ProviderEngine(ctx context.Context, provider assistantwire.ModelProviderID) string {
	name, ok := strings.CutPrefix(string(provider), "launcher.")
	if !ok {
		return ""
	}
	return AssistantKind(h.c.LauncherAgent(ctx, h.c.host.Settings(ctx).machineID, name))
}

func (h modelBulkHost) ListRoutineOverrides(ctx context.Context) ([]assistantwire.ModelRoutineOverride, error) {
	return h.c.RoutineModelOverrides(ctx)
}

func (h modelBulkHost) ApplyBulkChanges(ctx context.Context, actorKind, actorName string, purposes []assistantwire.ModelBulkPurposeWrite, profileID assistantwire.ModelProfileID, tiers []assistantwire.ModelBulkTierWrite) (assistantwire.ModelRollbackID, error) {
	return h.c.BulkApply(ctx, ProfileActor{Kind: actorKind, Name: actorName}, purposes, profileID, tiers)
}

// ClearConversationPicks takes the conversations' own models away: each follows the defaults from its next turn,
// through the usual handoff when that means another launcher.
func (h modelBulkHost) ClearConversationPicks(ctx context.Context, picks []assistantwire.ModelConversationPickOverride) error {
	if h.c.host.Store() == nil {
		return i18n.Err("assistant-models.err_no_database")
	}
	var plain []string
	for _, p := range picks {
		if p.Logical {
			if err := h.c.SetModelPick(ctx, string(p.SessionID), nil); err != nil {
				return err
			}
			continue
		}
		plain = append(plain, string(p.SessionID))
	}
	return h.c.DropModelPicks(ctx, plain)
}

func (h modelBulkHost) ClearRoutineOverrides(ctx context.Context, routines []assistantwire.ModelRoutineOverride) error {
	return h.c.ClearRoutineModels(ctx, routines)
}

func (h modelBulkHost) NotifyModelConfigChanged(ctx context.Context, publishSnapshot bool) {
	state, _ := h.c.ReadModelProfileState(ctx)
	h.c.host.ProfileChanged(ctx)
	h.c.ProfileEvent(ctx, state.Active)
	if publishSnapshot {
		h.publish(ctx)
	}
}
