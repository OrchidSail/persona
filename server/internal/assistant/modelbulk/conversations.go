package modelbulk

import (
	"context"
	"net/http"
	"strings"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

// ConversationHost is the optional surface a bulk switch uses to carry the main conversation and the resident
// supervisor conversations along. It plans and runs them through the assistant's conversation switch batches
// (conversations_switch.go and logical_switch.go): a batch is durable before it starts, never interrupts a running
// turn, records every conversation's before-image, and restores by batch. A host without it keeps the bulk switch
// to configuration only, as before.
type ConversationHost interface {
	// PlanBulkConversations lists the main and resident supervisor conversations against target, read-only: a
	// zero target lists them as they are. Task Agents and one-off conversations are never listed. activeAgents
	// counts the task Agents at work now, which no switch touches.
	PlanBulkConversations(ctx context.Context, target assistantwire.ModelBulkConversationTarget) (items []assistantwire.ModelBulkConversationChange, activeAgents int, err error)
	// SwitchBulkConversations switches the named conversations to target in one conversation switch batch.
	SwitchBulkConversations(ctx context.Context, target assistantwire.ModelBulkConversationTarget, refs []assistantwire.ModelBulkConversationRef) (assistantwire.ModelBulkConversationsReport, error)
	// BulkConversationBatch reports batch as it stands.
	BulkConversationBatch(ctx context.Context, batch assistantwire.ModelConversationBatchID) (assistantwire.ModelBulkConversationsReport, error)
	// RestoreBulkConversations switches batch's conversations back to their settings before it (restore_batch_id);
	// one that changed since keeps its newer settings and is reported refused.
	RestoreBulkConversations(ctx context.Context, batch assistantwire.ModelConversationBatchID) (assistantwire.ModelBulkConversationsReport, error)
	// LinkRollbackConversations notes batch on the model rollback point the same bulk switch made.
	LinkRollbackConversations(ctx context.Context, rollback assistantwire.ModelRollbackID, batch assistantwire.ModelConversationBatchID) error
	// ConversationBatchStatus maps a batch error to its HTTP status.
	ConversationBatchStatus(err error) int
}

func (c *Component) conversationHost() (ConversationHost, bool) {
	h, ok := c.host.(ConversationHost)
	return h, ok
}

func conversationKey(machine, session string) string { return machine + "\x00" + session }

// planConversations fills res's conversation section for req against target (ok false: the target is not a
// launcher, and every conversation is listed as skipped). It returns the conversations an apply would switch.
func (c *Component) planConversations(ctx context.Context, h ConversationHost, req assistantwire.ModelSwitchAllRequest, target assistantwire.ModelBulkConversationTarget, ok bool, res *assistantwire.ModelSwitchAllResponse) ([]assistantwire.ModelBulkConversationRef, error) {
	lang := c.host.RequestCtxLang(ctx)
	plan := target
	if !ok {
		plan = assistantwire.ModelBulkConversationTarget{}
	}
	items, active, err := h.PlanBulkConversations(ctx, plan)
	if err != nil {
		return nil, err
	}
	excluded := map[string]bool{}
	for _, ref := range req.ExcludeConversations {
		excluded[conversationKey(string(ref.MachineID), string(ref.SessionID))] = true
	}
	res.ConversationsSupported = true
	res.ActiveAgents = active
	res.Conversations = make([]assistantwire.ModelBulkConversationChange, 0, len(items))
	var run []assistantwire.ModelBulkConversationRef
	for _, item := range items {
		switch {
		case !ok:
			item.Outcome, item.Level, item.LauncherChange = assistantwire.ModelBulkConversationSkipped, "", false
			item.After = assistantwire.ModelBindingSummary{}
			item.Reason = i18n.T(lang, "assistant-model_bulk.skip_conversation_launcher_required")
		case item.Outcome == assistantwire.ModelBulkConversationRefused || item.Outcome == assistantwire.ModelBulkConversationUnchanged:
		case excluded[conversationKey(string(item.MachineID), string(item.SessionID))]:
			item.Outcome = assistantwire.ModelBulkConversationExcluded
		default:
			run = append(run, item.ModelBulkConversationRef)
		}
		res.Conversations = append(res.Conversations, item)
	}
	return run, nil
}

// conversationTargetFor is the conversation target of provider, false when provider is not a launcher.
func conversationTargetFor(provider assistantwire.ModelProviderID, isLauncher bool, model, effort string) (assistantwire.ModelBulkConversationTarget, bool) {
	name, has := strings.CutPrefix(string(provider), "launcher.")
	if !isLauncher || !has || name == "" {
		return assistantwire.ModelBulkConversationTarget{}, false
	}
	return assistantwire.ModelBulkConversationTarget{Launcher: name, Model: model, Effort: effort}, true
}

// applyConversations runs the planned switch and folds each conversation's outcome back into res.
func (c *Component) applyConversations(ctx context.Context, h ConversationHost, target assistantwire.ModelBulkConversationTarget, run []assistantwire.ModelBulkConversationRef, res *assistantwire.ModelSwitchAllResponse) error {
	if len(run) == 0 {
		return nil
	}
	report, err := h.SwitchBulkConversations(ctx, target, run)
	if err != nil {
		return err
	}
	res.ConversationBatchID = report.BatchID
	res.ConversationsSettled = report.Settled
	got := map[string]assistantwire.ModelBulkConversationChange{}
	for _, item := range report.Conversations {
		got[conversationKey(string(item.MachineID), string(item.SessionID))] = item
	}
	for i, item := range res.Conversations {
		if now, ok := got[conversationKey(string(item.MachineID), string(item.SessionID))]; ok {
			now.Role, now.Title = item.Role, item.Title
			res.Conversations[i] = now
		}
	}
	if res.RollbackID != "" && report.BatchID != "" {
		if err := h.LinkRollbackConversations(ctx, res.RollbackID, report.BatchID); err != nil {
			return err
		}
	}
	return nil
}

func (c *Component) conversationRoutes(full func(http.HandlerFunc) http.HandlerFunc) {
	h, ok := c.conversationHost()
	if !ok {
		return
	}
	c.route("GET /api/v1/model-config/switch-all/conversations/{batch}", full(func(w http.ResponseWriter, r *http.Request) {
		report, err := h.BulkConversationBatch(r.Context(), assistantwire.ModelConversationBatchID(strings.TrimSpace(r.PathValue("batch"))))
		if err != nil {
			apierr.Write(w, h.ConversationBatchStatus(err), err)
			return
		}
		apierr.WriteJSON(w, report)
	}))
	c.route("POST /api/v1/model-config/switch-all/restore-conversations", full(func(w http.ResponseWriter, r *http.Request) {
		var in assistantwire.ModelRestoreConversationsRequest
		if err := DecodeSingleJSONObject(w, r, &in, maxBulkRequestBytes, false, CheckForbiddenObjectKeys); err != nil {
			c.bodyError(w, err, err)
			return
		}
		batch := assistantwire.ModelConversationBatchID(strings.TrimSpace(string(in.BatchID)))
		if batch == "" || !validBulkText(string(batch)) {
			apierr.Write(w, http.StatusBadRequest, i18n.Err("assistant-model_bulk.err_batch_required"))
			return
		}
		report, err := h.RestoreBulkConversations(r.Context(), batch)
		if err != nil {
			apierr.Write(w, h.ConversationBatchStatus(err), err)
			return
		}
		apierr.WriteJSON(w, report)
	}))
}
