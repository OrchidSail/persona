package modelbulk_test

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

// fakeConversationHost is fakeHost with the main and resident supervisor conversations, and the assistant's
// conversation switch API answered as conversations_switch.go answers it.
type fakeConversationHost struct {
	*fakeHost
	conversations []assistantwire.ModelBulkConversationChange
	running       map[string]fakeExecution
	activeAgents  int
	// refuse names conversations the batch refuses when it starts (after a preview that let them through), with the
	// reason it gives.
	refuse map[string]string

	previews  []fakeSwitchBody
	switched  []fakeSwitchBody
	restored  []string
	lockOrder []string
}

type fakeExecution struct {
	Launcher string `json:"launcher"`
	Model    string `json:"model,omitempty"`
	Effort   string `json:"effort,omitempty"`
}

type fakeSwitchBody struct {
	ConversationIDs []string `json:"conversation_ids"`
	Launcher        string   `json:"launcher"`
	Model           string   `json:"model"`
	Effort          string   `json:"effort"`
	Preview         bool     `json:"preview"`
	RestoreBatchID  string   `json:"restore_batch_id"`
}

type fakeSwitchItem struct {
	Machine        string            `json:"machine"`
	ConversationID string            `json:"conversation_id"`
	Before         fakeExecution     `json:"before"`
	Target         fakeExecution     `json:"target"`
	Outcome        string            `json:"outcome"`
	Reason         string            `json:"reason,omitempty"`
	Level          proto.SwitchLevel `json:"level,omitempty"`
}

func newFakeConversationHost() *fakeConversationHost {
	ref := func(m, s string) assistantwire.ModelBulkConversationRef {
		return assistantwire.ModelBulkConversationRef{MachineID: wireids.MachineID(m), SessionID: wireids.SessionID(s)}
	}
	return &fakeConversationHost{
		fakeHost:     newFakeHost(),
		activeAgents: 3,
		conversations: []assistantwire.ModelBulkConversationChange{
			{ModelBulkConversationRef: ref("m1", "main-1"), Role: assistantwire.ModelBulkConversationMain, Title: "Persona"},
			{ModelBulkConversationRef: ref("m2", "lead-1"), Role: assistantwire.ModelBulkConversationSupervisor, Title: "Travel"},
			{ModelBulkConversationRef: ref("m1", "lead-2"), Role: assistantwire.ModelBulkConversationSupervisor, Title: "Home"},
		},
		running: map[string]fakeExecution{
			"main-1": {Launcher: "claude", Model: "claude-sonnet-4-6"},
			"lead-1": {Launcher: "codex", Model: "gpt-5.4"},
			"lead-2": {Launcher: "claude", Model: "claude-sonnet-4-6"},
		},
		refuse: map[string]string{},
	}
}

func (f *fakeConversationHost) LockModels() func() {
	f.lockOrder = append(f.lockOrder, "models")
	return func() {}
}

func (f *fakeConversationHost) BulkConversations(context.Context) ([]assistantwire.ModelBulkConversationChange, int) {
	f.lockOrder = append(f.lockOrder, "plan")
	return slices.Clone(f.conversations), f.activeAgents
}

func (f *fakeConversationHost) machineOf(id string) string {
	for _, c := range f.conversations {
		if string(c.SessionID) == id {
			return string(c.MachineID)
		}
	}
	return "m1"
}

func (f *fakeConversationHost) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get(assistantwire.RoleHeader) != "" {
		http.Error(w, `{"error":"an in-process call carries no role"}`, http.StatusBadRequest)
		return
	}
	report := map[string]any{"settled": true}
	var items []fakeSwitchItem
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/api/v1/assistant/conversation-switches/batch-1":
		report["batch_id"] = "batch-1"
		items = append(items, fakeSwitchItem{Machine: "m1", ConversationID: "main-1", Outcome: "switched", Level: proto.SwitchHandoff,
			Before: f.running["main-1"], Target: fakeExecution{Launcher: "codex", Model: "gpt-5.4"}})
	case r.Method == http.MethodPost && r.URL.Path == "/api/v1/assistant/conversation-switches":
		var in fakeSwitchBody
		dec := json.NewDecoder(r.Body)
		dec.DisallowUnknownFields()
		if err := dec.Decode(&in); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"bad body"}`))
			return
		}
		if in.RestoreBatchID != "" {
			if in.RestoreBatchID != "batch-1" {
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"error":"conversation switch batch not found"}`))
				return
			}
			f.restored = append(f.restored, in.RestoreBatchID)
			report["batch_id"], report["restore_of"] = "batch-2", in.RestoreBatchID
			items = append(items,
				fakeSwitchItem{Machine: "m1", ConversationID: "main-1", Outcome: "switched", Target: f.running["main-1"]},
				fakeSwitchItem{Machine: "m2", ConversationID: "lead-1", Outcome: "refused", Reason: "the conversation changed independently; its newer settings were left untouched"},
			)
			break
		}
		if in.Launcher == "nope" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"launcher nope is not configured"}`))
			return
		}
		if in.Preview {
			f.previews = append(f.previews, in)
		} else {
			f.switched = append(f.switched, in)
			report["batch_id"] = "batch-1"
		}
		for _, id := range in.ConversationIDs {
			item := fakeSwitchItem{Machine: f.machineOf(id), ConversationID: id, Before: f.running[id], Target: fakeExecution{Launcher: in.Launcher, Model: in.Model, Effort: in.Effort}, Outcome: "ready"}
			if !in.Preview {
				item.Outcome, item.Level = "switched", proto.SwitchLive
			}
			if reason, ok := f.refuse[id]; ok && !in.Preview {
				item.Outcome, item.Reason = "refused", reason
			}
			items = append(items, item)
		}
	default:
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":"conversation switch batch not found"}`))
		return
	}
	report["items"] = items
	raw, _ := json.Marshal(report)
	_, _ = w.Write(raw)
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
	if len(h.switched) != 0 || res.ConversationBatchID != "" || len(h.previews) != 1 || len(h.previews[0].ConversationIDs) != 3 {
		t.Fatalf("a preview switched conversations: %v (previews %v)", h.switched, h.previews)
	}
	// Conversations are planned before the models lock: their own lock is never taken under it.
	if len(h.lockOrder) < 2 || h.lockOrder[0] != "plan" {
		t.Fatalf("lock order = %v, want the conversation plan first", h.lockOrder)
	}
}

func TestSwitchAllAppliesConversationsAndReportsEachOutcome(t *testing.T) {
	h := newFakeConversationHost()
	h.refuse["lead-2"] = "another logical switch is still running"
	h.running["lead-1"] = fakeExecution{Launcher: "claude", Model: "claude-opus-4-6"}
	mux := newTestMux(t, h)
	res := switchAll(t, mux, `{"provider":"launcher.codex","model":"gpt-5.4","effort":"high","include_conversations":true,
		"exclude_conversations":[{"machine_id":"m2","session_id":"lead-1"}]}`)

	want := fakeSwitchBody{ConversationIDs: []string{"main-1", "lead-2"}, Launcher: "codex", Model: "gpt-5.4", Effort: "high"}
	if len(h.switched) != 1 || !slices.Equal(h.switched[0].ConversationIDs, want.ConversationIDs) || h.switched[0].Launcher != want.Launcher ||
		h.switched[0].Model != want.Model || h.switched[0].Effort != want.Effort {
		t.Fatalf("switched = %+v, want main-1 and lead-2 (lead-1 excluded) to codex gpt-5.4 high", h.switched)
	}
	got := conversationOutcomes(res)
	if c := got["main-1"]; c.Outcome != assistantwire.ModelBulkConversationSwitched || c.Role != assistantwire.ModelBulkConversationMain || c.Title != "Persona" ||
		c.Before.ProviderName != "Claude Code" || c.After.ProviderName != "Codex" || c.After.Effort != "high" {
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
	if len(h.previews) != 0 {
		t.Fatalf("a direct API target previewed a conversation switch: %v", h.previews)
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
	if report.Conversations[0].Role != assistantwire.ModelBulkConversationMain || report.Conversations[0].Title != "Persona" {
		t.Fatalf("restore report = %+v, want the main conversation named", report.Conversations[0])
	}
	if !slices.Equal(h.restored, []string{"batch-1"}) {
		t.Fatalf("restored = %v", h.restored)
	}
	for _, tc := range []struct {
		method, path, body string
		want               int
	}{
		{http.MethodPost, "/api/v1/model-config/switch-all/restore-conversations", `{"batch_id":"  "}`, http.StatusBadRequest},
		{http.MethodPost, "/api/v1/model-config/switch-all/restore-conversations", `{"batch_id":"nope"}`, http.StatusNotFound},
		{http.MethodPost, "/api/v1/model-config/switch-all/restore-conversations", `{"batch_id":"batch-1","api_key":"x"}`, http.StatusBadRequest},
		{http.MethodGet, "/api/v1/model-config/switch-all/conversations/batch-1", "", http.StatusOK},
		{http.MethodGet, "/api/v1/model-config/switch-all/conversations/nope", "", http.StatusNotFound},
		{http.MethodGet, "/api/v1/model-config/switch-all/conversations/a%2Fb", "", http.StatusNotFound},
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

// A target the conversation switch refuses outright (no such launcher) still lists each conversation, refused with
// why, and the configuration switch goes ahead.
func TestSwitchAllRefusedConversationTargetListsWhy(t *testing.T) {
	h := newFakeConversationHost()
	h.providers["launcher.nope"] = h.providers["launcher.codex"]
	mux := newTestMux(t, h)
	res := switchAll(t, mux, `{"provider":"launcher.nope","model":"x","include_conversations":true}`)
	if len(h.switched) != 0 || res.ConversationBatchID != "" {
		t.Fatalf("a refused plan switched %v", h.switched)
	}
	for _, c := range res.Conversations {
		if c.Outcome != assistantwire.ModelBulkConversationRefused || c.Reason != "launcher nope is not configured" {
			t.Fatalf("conversation = %+v, want refused with the switch's reason", c)
		}
	}
}
