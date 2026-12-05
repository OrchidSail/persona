package modelbulk

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

// ConversationHost is the optional surface a bulk switch uses to carry the main conversation and the resident
// supervisor conversations along. It switches them through the assistant's own conversation switch batches
// (POST /api/v1/assistant/conversation-switches and GET .../{batch}; conversations_switch.go and logical_switch.go
// there): a batch is durable before it starts, never interrupts a running turn, records every conversation's
// before-image, and is restored by batch (restore_batch_id). A host without it keeps the bulk switch to configuration
// only, as before.
type ConversationHost interface {
	// BulkConversations lists the main conversation and the open resident directions' supervisors (role, machine and
	// title only), and counts the task Agents at work now. Task Agents and one-off conversations are never listed.
	BulkConversations(ctx context.Context) ([]assistantwire.ModelBulkConversationChange, int)
	// ServeHTTP answers the assistant's own API, which the bulk switch calls in process.
	ServeHTTP(w http.ResponseWriter, r *http.Request)
}

func (c *Component) conversationHost() (ConversationHost, bool) {
	h, ok := c.host.(ConversationHost)
	return h, ok
}

const conversationSwitchesPath = "/api/v1/assistant/conversation-switches"

// switchExecution and switchItem are the parts of a conversation switch report the bulk switch reads.
type switchExecution struct {
	Launcher string `json:"launcher"`
	Model    string `json:"model"`
	Effort   string `json:"effort"`
}

type switchItem struct {
	Machine        string            `json:"machine"`
	ConversationID string            `json:"conversation_id"`
	Before         switchExecution   `json:"before"`
	Target         switchExecution   `json:"target"`
	Outcome        string            `json:"outcome"`
	Reason         string            `json:"reason"`
	Level          proto.SwitchLevel `json:"level"`
}

type switchReport struct {
	BatchID   string       `json:"batch_id"`
	RestoreOf string       `json:"restore_of"`
	Settled   bool         `json:"settled"`
	Items     []switchItem `json:"items"`
}

// switchRequest is the body of a conversation switch: the conversations to switch and their target, a read-only
// preview of it, or a restore of a batch.
type switchRequest struct {
	ConversationIDs []string `json:"conversation_ids,omitempty"`
	Launcher        string   `json:"launcher,omitempty"`
	Model           string   `json:"model,omitempty"`
	Effort          string   `json:"effort,omitempty"`
	Preview         bool     `json:"preview,omitempty"`
	RestoreBatchID  string   `json:"restore_batch_id,omitempty"`
}

// switchError is a refusal from the conversation switch API, with its HTTP status.
type switchError struct {
	status int
	msg    string
}

func (e *switchError) Error() string { return e.msg }

func switchStatus(err error) int {
	if se := (*switchError)(nil); errors.As(err, &se) && se.status >= 400 && se.status < 500 {
		return se.status
	}
	return http.StatusInternalServerError
}

// recorder keeps what an in-process call answers.
type recorder struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (r *recorder) Header() http.Header         { return r.header }
func (r *recorder) Write(b []byte) (int, error) { return r.body.Write(b) }
func (r *recorder) WriteHeader(status int) {
	if r.status == 0 {
		r.status = status
	}
}

// callSwitches calls the conversation switch API in process: a POST of body, or with body nil a GET of batch.
func callSwitches(ctx context.Context, h ConversationHost, batch string, body *switchRequest) (switchReport, error) {
	method, path, payload := http.MethodGet, conversationSwitchesPath+"/"+url.PathEscape(batch), []byte(nil)
	if body != nil {
		method, path = http.MethodPost, conversationSwitchesPath
		payload, _ = json.Marshal(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, path, bytes.NewReader(payload))
	if err != nil {
		return switchReport{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	rec := &recorder{header: http.Header{}}
	h.ServeHTTP(rec, req)
	if rec.status == 0 {
		rec.status = http.StatusOK
	}
	if rec.status != http.StatusOK {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(rec.body.Bytes(), &e)
		return switchReport{}, &switchError{status: rec.status, msg: cmp.Or(strings.TrimSpace(e.Error), http.StatusText(rec.status))}
	}
	var out switchReport
	if err := json.Unmarshal(rec.body.Bytes(), &out); err != nil {
		return switchReport{}, err
	}
	return out, nil
}

func conversationKey(machine, session string) string { return machine + "\x00" + session }

// conversationTargetFor is the conversation target of provider, false when provider is not a launcher.
func conversationTargetFor(provider assistantwire.ModelProviderID, isLauncher bool, model, effort string) (assistantwire.ModelBulkConversationTarget, bool) {
	name, has := strings.CutPrefix(string(provider), "launcher.")
	if !isLauncher || !has || name == "" {
		return assistantwire.ModelBulkConversationTarget{}, false
	}
	return assistantwire.ModelBulkConversationTarget{Launcher: name, Model: model, Effort: effort}, true
}

// summary is e as the bulk switch shows a binding.
func (c *Component) summary(ctx context.Context, e switchExecution) assistantwire.ModelBindingSummary {
	if e.Launcher == "" {
		return assistantwire.ModelBindingSummary{}
	}
	id := assistantwire.ModelProviderID("launcher." + e.Launcher)
	name, _, _, _ := c.host.ModelProviderInfo(ctx, id)
	if name == "" {
		name = e.Launcher
	}
	return assistantwire.ModelBindingSummary{Provider: id, ProviderName: name, Model: e.Model, Effort: e.Effort}
}

// change is item as the bulk switch shows it, with the role and title of the conversation listed under its key.
func (c *Component) change(ctx context.Context, item switchItem, listed map[string]assistantwire.ModelBulkConversationChange) assistantwire.ModelBulkConversationChange {
	out := listed[conversationKey(item.Machine, item.ConversationID)]
	if out.SessionID == "" {
		out.ModelBulkConversationRef = assistantwire.ModelBulkConversationRef{MachineID: wireids.MachineID(item.Machine), SessionID: wireids.SessionID(item.ConversationID)}
		out.Title = item.ConversationID
	}
	out.Before, out.After = c.summary(ctx, item.Before), c.summary(ctx, item.Target)
	out.Outcome, out.Reason, out.Level = assistantwire.ModelBulkConversationOutcome(item.Outcome), item.Reason, item.Level
	out.LauncherChange = item.Outcome != string(assistantwire.ModelBulkConversationRefused) && item.Before.Launcher != "" && item.Before.Launcher != item.Target.Launcher
	return out
}

func keyed(list []assistantwire.ModelBulkConversationChange) map[string]assistantwire.ModelBulkConversationChange {
	out := make(map[string]assistantwire.ModelBulkConversationChange, len(list))
	for _, item := range list {
		out[conversationKey(string(item.MachineID), string(item.SessionID))] = item
	}
	return out
}

// report is a conversation switch batch as the bulk switch shows it.
func (c *Component) report(ctx context.Context, h ConversationHost, r switchReport) assistantwire.ModelBulkConversationsReport {
	listed, _ := h.BulkConversations(ctx)
	byKey := keyed(listed)
	out := assistantwire.ModelBulkConversationsReport{
		BatchID:       assistantwire.ModelConversationBatchID(r.BatchID),
		RestoreOf:     assistantwire.ModelConversationBatchID(r.RestoreOf),
		Settled:       r.Settled,
		Conversations: make([]assistantwire.ModelBulkConversationChange, 0, len(r.Items)),
	}
	for _, item := range r.Items {
		out.Conversations = append(out.Conversations, c.change(ctx, item, byKey))
	}
	return out
}

// planConversations fills res's conversation section for req against target (ok false: the target is not a
// launcher, and every conversation is listed as skipped). The plan is the conversation switch batch's own read-only
// preview. It returns the conversations an apply would switch.
func (c *Component) planConversations(ctx context.Context, h ConversationHost, req assistantwire.ModelSwitchAllRequest, target assistantwire.ModelBulkConversationTarget, ok bool, res *assistantwire.ModelSwitchAllResponse) []assistantwire.ModelBulkConversationRef {
	listed, active := h.BulkConversations(ctx)
	res.ConversationsSupported, res.ActiveAgents = true, active
	res.Conversations = make([]assistantwire.ModelBulkConversationChange, 0, len(listed))
	if len(listed) == 0 {
		return nil
	}
	items := listed
	if ok {
		ids := make([]string, 0, len(listed))
		for _, item := range listed {
			ids = append(ids, string(item.SessionID))
		}
		preview, err := callSwitches(ctx, h, "", &switchRequest{ConversationIDs: ids, Launcher: target.Launcher, Model: target.Model, Effort: target.Effort, Preview: true})
		if err != nil {
			// The target itself cannot run a conversation (an unknown model, say): every conversation says why.
			items = make([]assistantwire.ModelBulkConversationChange, 0, len(listed))
			for _, item := range listed {
				item.Outcome, item.Reason = assistantwire.ModelBulkConversationRefused, err.Error()
				items = append(items, item)
			}
		} else {
			items = c.report(ctx, h, preview).Conversations
		}
	}
	excluded := map[string]bool{}
	for _, ref := range req.ExcludeConversations {
		excluded[conversationKey(string(ref.MachineID), string(ref.SessionID))] = true
	}
	lang := c.host.RequestCtxLang(ctx)
	var run []assistantwire.ModelBulkConversationRef
	for _, item := range items {
		switch {
		case !ok:
			item.Outcome, item.Level, item.LauncherChange, item.After = assistantwire.ModelBulkConversationSkipped, "", false, assistantwire.ModelBindingSummary{}
			item.Reason = i18n.T(lang, "assistant-model_bulk.skip_conversation_launcher_required")
		case item.Outcome == assistantwire.ModelBulkConversationRefused:
		case item.Before == item.After:
			item.Outcome, item.LauncherChange = assistantwire.ModelBulkConversationUnchanged, false
		case excluded[conversationKey(string(item.MachineID), string(item.SessionID))]:
			item.Outcome = assistantwire.ModelBulkConversationExcluded
		default:
			if item.LauncherChange {
				item.Level = proto.SwitchHandoff
			}
			run = append(run, item.ModelBulkConversationRef)
		}
		res.Conversations = append(res.Conversations, item)
	}
	return run
}

// applyConversations runs the planned switch in one conversation switch batch and folds each conversation's outcome
// back into res.
func (c *Component) applyConversations(ctx context.Context, h ConversationHost, target assistantwire.ModelBulkConversationTarget, run []assistantwire.ModelBulkConversationRef, res *assistantwire.ModelSwitchAllResponse) error {
	if len(run) == 0 {
		return nil
	}
	ids := make([]string, 0, len(run))
	for _, ref := range run {
		ids = append(ids, string(ref.SessionID))
	}
	started, err := callSwitches(ctx, h, "", &switchRequest{ConversationIDs: ids, Launcher: target.Launcher, Model: target.Model, Effort: target.Effort})
	if err != nil {
		return err
	}
	report := c.report(ctx, h, started)
	res.ConversationBatchID, res.ConversationsSettled = report.BatchID, report.Settled
	got := keyed(report.Conversations)
	for i, item := range res.Conversations {
		if now, ok := got[conversationKey(string(item.MachineID), string(item.SessionID))]; ok {
			res.Conversations[i] = now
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
		batch := strings.TrimSpace(r.PathValue("batch"))
		if batch == "" || !validBulkText(batch) {
			apierr.Write(w, http.StatusBadRequest, i18n.Err("assistant-model_bulk.err_batch_required"))
			return
		}
		got, err := callSwitches(r.Context(), h, batch, nil)
		if err != nil {
			apierr.Write(w, switchStatus(err), err)
			return
		}
		apierr.WriteJSON(w, c.report(r.Context(), h, got))
	}))
	c.route("POST /api/v1/model-config/switch-all/restore-conversations", full(func(w http.ResponseWriter, r *http.Request) {
		var in assistantwire.ModelRestoreConversationsRequest
		if err := DecodeSingleJSONObject(w, r, &in, maxBulkRequestBytes, false, CheckForbiddenObjectKeys); err != nil {
			c.bodyError(w, err, err)
			return
		}
		batch := strings.TrimSpace(string(in.BatchID))
		if batch == "" || !validBulkText(batch) {
			apierr.Write(w, http.StatusBadRequest, i18n.Err("assistant-model_bulk.err_batch_required"))
			return
		}
		got, err := callSwitches(r.Context(), h, "", &switchRequest{RestoreBatchID: batch})
		if err != nil {
			apierr.Write(w, switchStatus(err), err)
			return
		}
		apierr.WriteJSON(w, c.report(r.Context(), h, got))
	}))
}
