package manager

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/aiwire"
	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

type modelBulkTestHub struct {
	hello assistantwire.Hello
}

func (h *modelBulkTestHub) Hello(context.Context) (assistant.Hello, error) { return h.hello, nil }
func (h *modelBulkTestHub) DeviceCall(context.Context, assistant.DeviceCall) (json.RawMessage, error) {
	return json.RawMessage(`{}`), nil
}
func (h *modelBulkTestHub) CredentialRevoked(context.Context, string) (bool, error) {
	return false, nil
}
func (h *modelBulkTestHub) AppCall(context.Context, assistant.AppCall) (json.RawMessage, error) {
	return json.RawMessage(`{}`), nil
}
func (h *modelBulkTestHub) NotifyRequest(context.Context, assistant.NotifyRequest) (assistant.NotifyResult, error) {
	return assistant.NotifyResult{}, nil
}
func (h *modelBulkTestHub) Broadcast(context.Context, assistant.Broadcast) {}
func (h *modelBulkTestHub) Snapshot(context.Context, assistant.Snapshot) (assistant.SnapshotResult, error) {
	return assistant.SnapshotResult{}, nil
}
func (h *modelBulkTestHub) InboxChanged(context.Context, assistantwire.InboxChanged) {}
func (h *modelBulkTestHub) Tell(string, any) error                                   { return nil }

func TestModelBulkEndToEndSwitchRollbackAndResetOverrides(t *testing.T) {
	st := &platformtest.MemStore{}
	ctx := context.Background()
	if err := st.PutSetting(ctx, "assistant.settings", map[string]any{
		"machine_id": "m1",
		"launcher":   "claude",
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.PutSetting(ctx, "launchers.managed", []map[string]any{
		{
			"name":     "direct-openai",
			"kind":     "api",
			"api":      "responses",
			"base_url": "https://api.openai.com/v1",
			"model":    "gpt-5-mini",
		},
		{
			"name":  "work-claude",
			"kind":  "launcher",
			"agent": "claude",
			"model": "claude-opus-4-6",
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.PutSetting(ctx, "model_config.overrides.v1.inbox.agent", map[string]any{
		"revision": 1,
		"binding":  map[string]any{"provider": "launcher.claude", "model": "claude-sonnet-4-6"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.PutSetting(ctx, "assistant.model_picks", map[string]any{
		"conv-1": map[string]any{
			"machine_id": "m1",
			"launcher":   "claude",
			"model":      "claude-opus-4-6",
			"effort":     "high",
			"at":         time.Now().UTC(),
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.PutSetting(ctx, "model_profiles", map[string]any{
		"revision": 1,
		"profiles": []map[string]any{
			{
				"id":   "work",
				"name": "Work",
				"purposes": map[string]any{
					"assistant": map[string]any{"provider": "launcher.claude"},
				},
				"tiers": map[string]any{
					"core": map[string]any{"launcher": "claude", "model": "claude-sonnet-4-6"},
					"dev":  map[string]any{"launcher": "claude", "model": "claude-sonnet-4-6"},
				},
			},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.PutSetting(ctx, "model_profiles.state", map[string]any{
		"active": "work",
	}); err != nil {
		t.Fatal(err)
	}

	hub := &modelBulkTestHub{
		hello: assistantwire.Hello{
			Assistant: assistantwire.Placement{Machines: []string{"m1"}},
			Models: assistantwire.HubModels{
				AI: aiwire.Config{BaseURL: "https://api.openai.com/v1", Model: "gpt-4.1-mini"},
				Launchers: map[string][]assistantwire.ConfiguredLauncher{
					"m1": {
						{Launcher: proto.Launcher{Name: "claude", DisplayName: "Claude Code", Source: "builtin"}, AgentType: "claude"},
						{Launcher: proto.Launcher{Name: "work-claude", DisplayName: "Work Claude", Source: "persona", Model: "claude-opus-4-6"}, AgentType: "claude"},
					},
				},
			},
		},
	}

	svc := assistant.New(assistant.Options{
		Hub:   hub,
		Store: func() assistant.Store { return st },
		Logf:  func(string, ...any) {},
	})

	reqJSON := func(method, path, role, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, bytes.NewReader([]byte(body)))
		if role != "" {
			r.Header.Set(assistantwire.RoleHeader, role)
		}
		w := httptest.NewRecorder()
		svc.ServeHTTP(w, r)
		return w
	}

	// 1. Non-full role is refused with 403 on all 3 routes.
	if w := reqJSON(http.MethodGet, "/api/v1/model-config/overrides", "answer", ""); w.Code != http.StatusForbidden {
		t.Fatalf("overrides non-full: %d %s", w.Code, w.Body.String())
	}
	if w := reqJSON(http.MethodPost, "/api/v1/model-config/switch-all", "answer", `{"provider":"launcher.work-claude","dry_run":true}`); w.Code != http.StatusForbidden {
		t.Fatalf("switch-all non-full: %d %s", w.Code, w.Body.String())
	}
	if w := reqJSON(http.MethodPost, "/api/v1/model-config/reset-overrides", "answer", `{"dry_run":true}`); w.Code != http.StatusForbidden {
		t.Fatalf("reset-overrides non-full: %d %s", w.Code, w.Body.String())
	}

	// 2. GET /api/v1/model-config/overrides lists the locked conversation pick.
	w := reqJSON(http.MethodGet, "/api/v1/model-config/overrides", "full", "")
	if w.Code != http.StatusOK {
		t.Fatalf("GET overrides: %d %s", w.Code, w.Body.String())
	}
	var ov assistantwire.ModelOverridesSummary
	if err := json.Unmarshal(w.Body.Bytes(), &ov); err != nil {
		t.Fatal(err)
	}
	if len(ov.ConversationPicks) != 1 || ov.ConversationPicks[0].SessionID != "conv-1" {
		t.Fatalf("overrides=%+v", ov)
	}

	// 3. Dry-run preview with direct API skips launcher purposes + active profile tiers, changes API categories.
	w = reqJSON(http.MethodPost, "/api/v1/model-config/switch-all", "full", `{
		"provider":"launcher.direct-openai",
		"model":"gpt-5-mini",
		"include_sub_purposes":true,
		"include_tiers":true,
		"dry_run":true
	}`)
	if w.Code != http.StatusOK {
		t.Fatalf("preview direct-openai: %d %s", w.Code, w.Body.String())
	}
	var apiPreview assistantwire.ModelSwitchAllResponse
	_ = json.Unmarshal(w.Body.Bytes(), &apiPreview)
	if len(apiPreview.Purposes) < 4 || len(apiPreview.Skipped) == 0 {
		t.Fatalf("expected API purposes to change and launchers/tiers skipped: %+v", apiPreview)
	}

	// 4. Apply switch-all with work-claude (including sub-purposes & active profile tiers, NOT clearing picks yet).
	w = reqJSON(http.MethodPost, "/api/v1/model-config/switch-all", "full", `{
		"provider":"launcher.work-claude",
		"model":"claude-opus-4-6",
		"effort":"high",
		"include_sub_purposes":true,
		"include_tiers":true,
		"clear_conversation_picks":false,
		"dry_run":false
	}`)
	if w.Code != http.StatusOK {
		t.Fatalf("apply work-claude: %d %s", w.Code, w.Body.String())
	}
	var applied assistantwire.ModelSwitchAllResponse
	_ = json.Unmarshal(w.Body.Bytes(), &applied)
	if !applied.Applied || !applied.RollbackAvailable || applied.RollbackID == "" {
		t.Fatalf("expected applied + rollback_available: %+v", applied)
	}
	if len(applied.Tiers) != 2 {
		t.Fatalf("expected 2 active profile tiers updated, got %+v", applied.Tiers)
	}

	// Verify active profile tiers were updated to work-claude / claude-opus-4-6 / high.
	w = reqJSON(http.MethodGet, "/api/v1/model-profiles", "full", "")
	if w.Code != http.StatusOK {
		t.Fatalf("GET model-profiles: %d %s", w.Code, w.Body.String())
	}
	var profAfter struct {
		Rollback *struct {
			Changes []string `json:"changes"`
		} `json:"rollback"`
		Profiles []struct {
			ID    string `json:"id"`
			Tiers map[string]struct {
				Launcher string `json:"launcher"`
				Model    string `json:"model"`
				Effort   string `json:"effort"`
			} `json:"tiers"`
		} `json:"profiles"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &profAfter)
	if profAfter.Rollback == nil || len(profAfter.Rollback.Changes) == 0 {
		t.Fatalf("expected rollback point after switch-all: %s", w.Body.String())
	}
	if profAfter.Profiles[0].Tiers["core"].Launcher != "work-claude" || profAfter.Profiles[0].Tiers["core"].Model != "claude-opus-4-6" {
		t.Fatalf("core tier not updated: %+v", profAfter.Profiles[0].Tiers["core"])
	}

	// 5. Existing POST /api/v1/model-profiles/rollback restores purposes, sub-purposes, AND tiers atomically!
	w = reqJSON(http.MethodPost, "/api/v1/model-profiles/rollback", "full", `{}`)
	if w.Code != http.StatusOK {
		t.Fatalf("rollback: %d %s", w.Code, w.Body.String())
	}
	var profRestored struct {
		Profiles []struct {
			Tiers map[string]struct {
				Launcher string `json:"launcher"`
				Model    string `json:"model"`
			} `json:"tiers"`
		} `json:"profiles"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &profRestored)
	if profRestored.Profiles[0].Tiers["core"].Launcher != "claude" || profRestored.Profiles[0].Tiers["core"].Model != "claude-sonnet-4-6" {
		t.Fatalf("core tier not restored after rollback: %+v", profRestored.Profiles[0].Tiers["core"])
	}

	// 6. Standalone reset-overrides clears the locked conversation pick.
	w = reqJSON(http.MethodPost, "/api/v1/model-config/reset-overrides", "full", `{"clear_conversation_picks":true,"clear_routine_overrides":true,"dry_run":false}`)
	if w.Code != http.StatusOK {
		t.Fatalf("reset-overrides: %d %s", w.Code, w.Body.String())
	}
	var resetRes assistantwire.ModelResetOverridesResponse
	_ = json.Unmarshal(w.Body.Bytes(), &resetRes)
	if !resetRes.Applied || len(resetRes.ConversationPicks) != 1 {
		t.Fatalf("resetRes=%+v", resetRes)
	}
	w = reqJSON(http.MethodGet, "/api/v1/model-config/overrides", "full", "")
	_ = json.Unmarshal(w.Body.Bytes(), &ov)
	if len(ov.ConversationPicks) != 0 {
		t.Fatalf("expected 0 picks after reset, got %+v", ov.ConversationPicks)
	}
}

// The main conversation goes through the assistant's own conversation switch API: the preview names it with the
// switch's own verdict, an apply never starts a batch for a conversation that verdict refused, and the batch routes
// answer the real API's statuses.
func TestModelBulkCarriesTheMainConversationThroughConversationSwitches(t *testing.T) {
	st := &platformtest.MemStore{}
	ctx := context.Background()
	if err := st.PutSetting(ctx, "assistant", map[string]any{"machine_id": "m1", "launcher": "claude", "main": "main-conv"}); err != nil {
		t.Fatal(err)
	}
	if err := st.PutSetting(ctx, "launchers.managed", []map[string]any{{"name": "work-claude", "kind": "launcher", "agent": "claude", "model": "claude-opus-4-6"}}); err != nil {
		t.Fatal(err)
	}
	hub := &modelBulkTestHub{hello: assistantwire.Hello{
		Assistant: assistantwire.Placement{Machines: []string{"m1"}},
		Models: assistantwire.HubModels{
			AI: aiwire.Config{BaseURL: "https://api.openai.com/v1", Model: "gpt-4.1-mini"},
			Launchers: map[string][]assistantwire.ConfiguredLauncher{"m1": {
				{Launcher: proto.Launcher{Name: "claude", DisplayName: "Claude Code", Source: "builtin"}, AgentType: "claude"},
				{Launcher: proto.Launcher{Name: "work-claude", DisplayName: "Work Claude", Source: "persona", Model: "claude-opus-4-6"}, AgentType: "claude"},
			}},
		},
	}}
	svc := assistant.New(assistant.Options{Hub: hub, Store: func() assistant.Store { return st }, Logf: func(string, ...any) {}})
	call := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, bytes.NewReader([]byte(body)))
		r.Header.Set(assistantwire.RoleHeader, "full")
		w := httptest.NewRecorder()
		svc.ServeHTTP(w, r)
		return w
	}
	switchAll := func(body string) assistantwire.ModelSwitchAllResponse {
		t.Helper()
		w := call(http.MethodPost, "/api/v1/model-config/switch-all", body)
		if w.Code != http.StatusOK {
			t.Fatalf("switch-all %s: %d %s", body, w.Code, w.Body.String())
		}
		var res assistantwire.ModelSwitchAllResponse
		if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
			t.Fatal(err)
		}
		return res
	}

	preview := switchAll(`{"provider":"launcher.work-claude","model":"claude-opus-4-6","dry_run":true}`)
	if !preview.ConversationsSupported || len(preview.Conversations) != 1 {
		t.Fatalf("preview conversations = %+v", preview.Conversations)
	}
	main := preview.Conversations[0]
	if main.SessionID != "main-conv" || main.MachineID != "m1" || main.Role != assistantwire.ModelBulkConversationMain ||
		main.Outcome != assistantwire.ModelBulkConversationRefused || main.Reason == "" {
		t.Fatalf("main conversation = %+v, want it refused by the switch with its reason (no such session here)", main)
	}

	applied := switchAll(`{"provider":"launcher.work-claude","model":"claude-opus-4-6","include_conversations":true}`)
	if !applied.Applied || applied.ConversationBatchID != "" || applied.Conversations[0].Outcome != assistantwire.ModelBulkConversationRefused {
		t.Fatalf("apply = applied %v, batch %q, %+v", applied.Applied, applied.ConversationBatchID, applied.Conversations)
	}

	if w := call(http.MethodGet, "/api/v1/model-config/switch-all/conversations/no-such-batch", ""); w.Code != http.StatusNotFound {
		t.Fatalf("status of an unknown batch: %d %s", w.Code, w.Body.String())
	}
	// The switch API's own refusal comes through as it is (here the store has no logical conversations, so a 409).
	if w := call(http.MethodPost, "/api/v1/model-config/switch-all/restore-conversations", `{"batch_id":"no-such-batch"}`); w.Code < 400 || w.Code >= 500 {
		t.Fatalf("restore of an unknown batch: %d %s", w.Code, w.Body.String())
	}
}
