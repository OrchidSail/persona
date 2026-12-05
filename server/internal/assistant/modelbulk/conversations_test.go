package modelbulk_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

var errFakeBatchMissing = errors.New("conversation switch batch not found")

// fakeConversationHost is fakeHost with the main and resident supervisor conversations.
type fakeConversationHost struct {
	*fakeHost
	conversations []assistantwire.ModelBulkConversationChange
	activeAgents  int
	// refuse names conversations the batch refuses at apply time, with the reason it gives.
	refuse map[wireids.SessionID]string

	plans     []assistantwire.ModelBulkConversationTarget
	switched  [][]assistantwire.ModelBulkConversationRef
	target    assistantwire.ModelBulkConversationTarget
	linked    map[assistantwire.ModelRollbackID]assistantwire.ModelConversationBatchID
	restored  []assistantwire.ModelConversationBatchID
	lockOrder []string
}

func newFakeConversationHost() *fakeConversationHost {
	return &fakeConversationHost{
		fakeHost:     newFakeHost(),
		activeAgents: 3,
		conversations: []assistantwire.ModelBulkConversationChange{
			{
				ModelBulkConversationRef: assistantwire.ModelBulkConversationRef{MachineID: "m1", SessionID: "main-1"},
				Role:                     assistantwire.ModelBulkConversationMain, Title: "Persona",
				Before: assistantwire.ModelBindingSummary{Provider: "launcher.claude", ProviderName: "Claude Code", Model: "claude-sonnet-4-6"},
			},
			{
				ModelBulkConversationRef: assistantwire.ModelBulkConversationRef{MachineID: "m2", SessionID: "lead-1"},
				Role:                     assistantwire.ModelBulkConversationSupervisor, Title: "Travel",
				Before: assistantwire.ModelBindingSummary{Provider: "launcher.codex", ProviderName: "Codex", Model: "gpt-5.4"},
			},
			{
				ModelBulkConversationRef: assistantwire.ModelBulkConversationRef{MachineID: "m1", SessionID: "lead-2"},
				Role:                     assistantwire.ModelBulkConversationSupervisor, Title: "Home",
				Before: assistantwire.ModelBindingSummary{Provider: "launcher.claude", ProviderName: "Claude Code", Model: "claude-sonnet-4-6"},
			},
		},
		refuse: map[wireids.SessionID]string{},
		linked: map[assistantwire.ModelRollbackID]assistantwire.ModelConversationBatchID{},
	}
}

func (f *fakeConversationHost) LockModels() func() {
	f.lockOrder = append(f.lockOrder, "models")
	return func() {}
}

func (f *fakeConversationHost) after(target assistantwire.ModelBulkConversationTarget) assistantwire.ModelBindingSummary {
	provider := assistantwire.ModelProviderID("launcher." + target.Launcher)
	return assistantwire.ModelBindingSummary{Provider: provider, ProviderName: f.providers[provider].name, Model: target.Model, Effort: target.Effort}
}

func (f *fakeConversationHost) PlanBulkConversations(_ context.Context, target assistantwire.ModelBulkConversationTarget) ([]assistantwire.ModelBulkConversationChange, int, error) {
	f.lockOrder = append(f.lockOrder, "plan")
	f.plans = append(f.plans, target)
	out := make([]assistantwire.ModelBulkConversationChange, 0, len(f.conversations))
	for _, c := range f.conversations {
		if target.Launcher == "" {
			c.Outcome = assistantwire.ModelBulkConversationUnchanged
			out = append(out, c)
			continue
		}
		c.After = f.after(target)
		switch {
		case c.Before == c.After:
			c.Outcome = assistantwire.ModelBulkConversationUnchanged
		default:
			c.Outcome = assistantwire.ModelBulkConversationReady
			c.LauncherChange = c.Before.Provider != c.After.Provider
			c.Level = proto.SwitchLive
			if c.LauncherChange {
				c.Level = proto.SwitchHandoff
			}
		}
		out = append(out, c)
	}
	return out, f.activeAgents, nil
}

func (f *fakeConversationHost) SwitchBulkConversations(_ context.Context, target assistantwire.ModelBulkConversationTarget, refs []assistantwire.ModelBulkConversationRef) (assistantwire.ModelBulkConversationsReport, error) {
	f.switched = append(f.switched, slices.Clone(refs))
	f.target = target
	report := assistantwire.ModelBulkConversationsReport{BatchID: "batch-1", Settled: true}
	for _, ref := range refs {
		item := assistantwire.ModelBulkConversationChange{ModelBulkConversationRef: ref, After: f.after(target), Outcome: assistantwire.ModelBulkConversationSwitched, Phase: "accepted"}
		if reason, ok := f.refuse[ref.SessionID]; ok {
			item.Outcome, item.Phase, item.Reason = assistantwire.ModelBulkConversationRefused, "rejected", reason
		}
		report.Conversations = append(report.Conversations, item)
	}
	return report, nil
}

func (f *fakeConversationHost) BulkConversationBatch(_ context.Context, batch assistantwire.ModelConversationBatchID) (assistantwire.ModelBulkConversationsReport, error) {
	if batch != "batch-1" {
		return assistantwire.ModelBulkConversationsReport{}, errFakeBatchMissing
	}
	return assistantwire.ModelBulkConversationsReport{BatchID: batch, Settled: true, Conversations: []assistantwire.ModelBulkConversationChange{}}, nil
}

func (f *fakeConversationHost) RestoreBulkConversations(_ context.Context, batch assistantwire.ModelConversationBatchID) (assistantwire.ModelBulkConversationsReport, error) {
	if batch != "batch-1" {
		return assistantwire.ModelBulkConversationsReport{}, errFakeBatchMissing
	}
	f.restored = append(f.restored, batch)
	return assistantwire.ModelBulkConversationsReport{BatchID: "batch-2", RestoreOf: batch, Settled: true, Conversations: []assistantwire.ModelBulkConversationChange{
		{ModelBulkConversationRef: assistantwire.ModelBulkConversationRef{MachineID: "m1", SessionID: "main-1"}, Outcome: assistantwire.ModelBulkConversationSwitched},
		{ModelBulkConversationRef: assistantwire.ModelBulkConversationRef{MachineID: "m2", SessionID: "lead-1"}, Outcome: assistantwire.ModelBulkConversationRefused, Reason: "the conversation changed independently; its newer settings were left untouched"},
	}}, nil
}

func (f *fakeConversationHost) LinkRollbackConversations(_ context.Context, rollback assistantwire.ModelRollbackID, batch assistantwire.ModelConversationBatchID) error {
	f.linked[rollback] = batch
	return nil
}

func (f *fakeConversationHost) ConversationBatchStatus(err error) int {
	if errors.Is(err, errFakeBatchMissing) {
		return http.StatusNotFound
	}
	return http.StatusInternalServerError
}

func switchAll(t *testing.T, mux *http.ServeMux, body string) assistantwire.ModelSwitchAllResponse {
	t.Helper()
	rec := doJSON(t, mux, http.MethodPost, "/api/v1/model-config/switch-all", "full", "Phone", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("switch-all status=%d body=%s", rec.Code, rec.Body.String())
	}
	var res assistantwire.ModelSwitchAllResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	return res
}

func conversationOutcomes(res assistantwire.ModelSwitchAllResponse) map[wireids.SessionID]assistantwire.ModelBulkConversationChange {
	out := map[wireids.SessionID]assistantwire.ModelBulkConversationChange{}
	for _, c := range res.Conversations {
		out[c.SessionID] = c
	}
	return out
}

func TestSwitchAllWithoutConversationHostKeepsTheOlderResponse(t *testing.T) {
	mux := newTestMux(t, newFakeHost())
	rec := doJSON(t, mux, http.MethodPost, "/api/v1/model-config/switch-all", "full", "", `{"provider":"launcher.codex","dry_run":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"conversations_supported", "conversations", "conversation_batch_id"} {
		if _, ok := raw[key]; ok {
			t.Errorf("a hub without conversation switching sent %q: %s", key, rec.Body.String())
		}
	}
	// The conversation routes are only there when the host can switch conversations.
	if rec := doJSON(t, mux, http.MethodPost, "/api/v1/model-config/switch-all/restore-conversations", "full", "", `{"batch_id":"batch-1"}`); rec.Code != http.StatusNotFound {
		t.Fatalf("restore without a conversation host: got %d", rec.Code)
	}
}

func TestSwitchAllPreviewListsMainAndSupervisorConversations(t *testing.T) {
	h := newFakeConversationHost()
	mux := newTestMux(t, h)
	res := switchAll(t, mux, `{"provider":"launcher.codex","model":"gpt-5.4","dry_run":true,
		"exclude_conversations":[{"machine_id":"m1","session_id":"lead-2"}]}`)

	if !res.ConversationsSupported || res.ActiveAgents != 3 || len(res.Conversations) != 3 {
		t.Fatalf("conversation section = supported %v, agents %d, %d items", res.ConversationsSupported, res.ActiveAgents, len(res.Conversations))
	}
	got := conversationOutcomes(res)
	main := got["main-1"]
	if main.Role != assistantwire.ModelBulkConversationMain || main.Outcome != assistantwire.ModelBulkConversationReady ||
		!main.LauncherChange || main.Level != proto.SwitchHandoff || main.Before.Provider != "launcher.claude" || main.After.Provider != "launcher.codex" {
		t.Fatalf("main conversation = %+v, want a launcher change by handoff, included by default", main)
	}
	if lead := got["lead-1"]; lead.Role != assistantwire.ModelBulkConversationSupervisor || lead.Outcome != assistantwire.ModelBulkConversationUnchanged {
		t.Fatalf("supervisor already on the target = %+v, want unchanged", lead)
	}
	if excluded := got["lead-2"]; excluded.Outcome != assistantwire.ModelBulkConversationExcluded {
		t.Fatalf("unticked supervisor = %+v, want excluded", excluded)
	}
	if len(h.switched) != 0 || res.ConversationBatchID != "" {
		t.Fatalf("a preview switched conversations: %v", h.switched)
	}
	// Conversations are planned before the models lock: their own lock is never taken under it.
	if len(h.lockOrder) < 2 || h.lockOrder[0] != "plan" {
		t.Fatalf("lock order = %v, want the conversation plan first", h.lockOrder)
	}
}

func TestSwitchAllAppliesConversationsAndReportsEachOutcome(t *testing.T) {
	h := newFakeConversationHost()
	h.refuse["lead-2"] = "another logical switch is still running"
	h.conversations[1].Before = assistantwire.ModelBindingSummary{Provider: "launcher.claude", ProviderName: "Claude Code", Model: "claude-opus-4-6"}
	mux := newTestMux(t, h)
	res := switchAll(t, mux, `{"provider":"launcher.codex","model":"gpt-5.4","effort":"high","include_conversations":true,
		"exclude_conversations":[{"machine_id":"m2","session_id":"lead-1"}]}`)

	if len(h.switched) != 1 || len(h.switched[0]) != 2 || h.switched[0][0].SessionID != "main-1" || h.switched[0][1].SessionID != "lead-2" {
		t.Fatalf("switched = %v, want main-1 and lead-2 (lead-1 excluded)", h.switched)
	}
	if h.target != (assistantwire.ModelBulkConversationTarget{Launcher: "codex", Model: "gpt-5.4", Effort: "high"}) {
		t.Fatalf("conversation target = %+v", h.target)
	}
	got := conversationOutcomes(res)
	if c := got["main-1"]; c.Outcome != assistantwire.ModelBulkConversationSwitched || c.Role != assistantwire.ModelBulkConversationMain || c.Title != "Persona" {
		t.Fatalf("main = %+v, want switched with its role and title kept", c)
	}
	if c := got["lead-2"]; c.Outcome != assistantwire.ModelBulkConversationRefused || c.Reason != "another logical switch is still running" {
		t.Fatalf("refused supervisor = %+v, want its reason", c)
	}
	if c := got["lead-1"]; c.Outcome != assistantwire.ModelBulkConversationExcluded {
		t.Fatalf("excluded supervisor = %+v", c)
	}
	if !res.Applied || res.ConversationBatchID != "batch-1" || !res.ConversationsSettled {
		t.Fatalf("applied=%v batch=%q settled=%v", res.Applied, res.ConversationBatchID, res.ConversationsSettled)
	}
	if h.linked["rb-1"] != "batch-1" {
		t.Fatalf("rollback links = %v, want rb-1 -> batch-1", h.linked)
	}
}

func TestSwitchAllLeavesConversationsAloneUnlessIncluded(t *testing.T) {
	h := newFakeConversationHost()
	mux := newTestMux(t, h)
	res := switchAll(t, mux, `{"provider":"launcher.codex","model":"gpt-5.4"}`)
	if len(h.switched) != 0 || res.ConversationBatchID != "" {
		t.Fatalf("an apply without include_conversations switched %v", h.switched)
	}
	if !res.ConversationsSupported || len(res.Conversations) != 3 {
		t.Fatalf("the response should still list the conversations: %+v", res.Conversations)
	}
}

func TestSwitchAllDirectAPISkipsConversations(t *testing.T) {
	h := newFakeConversationHost()
	mux := newTestMux(t, h)
	res := switchAll(t, mux, `{"provider":"launcher.api","include_conversations":true}`)
	if len(h.switched) != 0 {
		t.Fatalf("a direct API target switched conversations: %v", h.switched)
	}
	if len(h.plans) != 1 || h.plans[0] != (assistantwire.ModelBulkConversationTarget{}) {
		t.Fatalf("plans = %v, want one zero-target listing", h.plans)
	}
	for _, c := range res.Conversations {
		if c.Outcome != assistantwire.ModelBulkConversationSkipped || c.Reason == "" || c.After != (assistantwire.ModelBindingSummary{}) {
			t.Fatalf("conversation on a direct API target = %+v, want skipped with a reason", c)
		}
	}
}

func TestConversationBatchRoutes(t *testing.T) {
	h := newFakeConversationHost()
	mux := newTestMux(t, h)

	rec := doJSON(t, mux, http.MethodPost, "/api/v1/model-config/switch-all/restore-conversations", "full", "", `{"batch_id":"batch-1"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("restore status=%d body=%s", rec.Code, rec.Body.String())
	}
	var report assistantwire.ModelBulkConversationsReport
	if err := json.Unmarshal(rec.Body.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if report.RestoreOf != "batch-1" || len(report.Conversations) != 2 || report.Conversations[1].Reason == "" {
		t.Fatalf("restore report = %+v, want each conversation's outcome", report)
	}
	if !slices.Equal(h.restored, []assistantwire.ModelConversationBatchID{"batch-1"}) {
		t.Fatalf("restored = %v", h.restored)
	}
	for _, tc := range []struct {
		method, path, body string
		want               int
	}{
		{http.MethodPost, "/api/v1/model-config/switch-all/restore-conversations", `{"batch_id":"  "}`, http.StatusBadRequest},
		{http.MethodPost, "/api/v1/model-config/switch-all/restore-conversations", `{"batch_id":"nope"}`, http.StatusNotFound},
		{http.MethodPost, "/api/v1/model-config/switch-all/restore-conversations", `{"batch_id":"batch-1","extra":1}`, http.StatusBadRequest},
		{http.MethodGet, "/api/v1/model-config/switch-all/conversations/batch-1", "", http.StatusOK},
		{http.MethodGet, "/api/v1/model-config/switch-all/conversations/nope", "", http.StatusNotFound},
	} {
		if rec := doJSON(t, mux, tc.method, tc.path, "full", "", tc.body); rec.Code != tc.want {
			t.Errorf("%s %s %s: got %d, want %d (%s)", tc.method, tc.path, tc.body, rec.Code, tc.want, rec.Body.String())
		}
	}
	for _, role := range []string{"answer", "link", "readonly"} {
		if rec := doJSON(t, mux, http.MethodPost, "/api/v1/model-config/switch-all/restore-conversations", role, "", `{"batch_id":"batch-1"}`); rec.Code != http.StatusForbidden {
			t.Errorf("restore as %s: got %d, want 403", role, rec.Code)
		}
		if rec := doJSON(t, mux, http.MethodGet, "/api/v1/model-config/switch-all/conversations/batch-1", role, "", ""); rec.Code != http.StatusForbidden {
			t.Errorf("batch status as %s: got %d, want 403", role, rec.Code)
		}
	}
}
