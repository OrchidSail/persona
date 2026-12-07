package settings_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/proto"
)

const (
	tuneMain    = "main-1"
	tuneLead    = "lead1"
	tunePrompt  = "direction.lead1.prompt"
	tuneMachine = "server"
)

type selfTuneEnv struct {
	s     *assistant.Service
	hub   *batchTestHub
	store *platformtest.MemStore
}

// newSelfTuneEnv is a hub whose main conversation is tuneMain on tuneMachine, with one direction lead1 and policy.
func newSelfTuneEnv(t *testing.T, policy string) selfTuneEnv {
	t.Helper()
	ctx := t.Context()
	store := &platformtest.MemStore{}
	at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	if err := store.PutSetting(ctx, "assistant", map[string]any{
		"machine_id": tuneMachine, "main": tuneMain, "leaders": []string{tuneLead}, "orchestration_policy": policy,
		"leader_acceptance_prompt": "Leads verify their own work.",
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutSetting(ctx, "assistant.directions", map[string]any{
		tuneLead: map[string]any{"by": "user", "at": at, "name": "Lead One", "notes": "Rule A\nRule B\nRule C", "notes_at": at},
	}); err != nil {
		t.Fatal(err)
	}
	hub := newBatchTestHub("en", false, assistant.Device{ID: tuneMachine, Name: "Server", Home: "/var/server", Online: true, Reachable: true})
	return selfTuneEnv{s: newBatchService(t, hub, store), hub: hub, store: store}
}

func (e selfTuneEnv) call(machine, session string, payload any) (proto.ToolResult, *proto.Interaction) {
	raw, _ := json.Marshal(payload)
	done := make(chan proto.ToolResult, 1)
	go func() {
		done <- e.s.Tool(context.Background(), assistant.ToolCall{Name: "persona_settings", MachineID: machine, SessionID: session, Arguments: raw})
	}()
	select {
	case res := <-done:
		return res, nil
	case card := <-e.hub.cards:
		ans, _ := json.Marshal(proto.Resolution{Allow: new(bool)})
		_, _ = e.s.Action(context.Background(), assistant.Action{Op: "answer", InteractionID: card.ID, Answer: ans})
		return <-done, &card
	case <-time.After(20 * time.Second):
		panic("persona_settings neither answered nor raised a card")
	}
}

// tune calls from the trusted main conversation and requires that no card was raised.
func (e selfTuneEnv) tune(t *testing.T, payload any) string {
	t.Helper()
	res, card := e.call(tuneMachine, tuneMain, payload)
	if card != nil {
		t.Fatalf("%v raised a card: %s", payload, card.Summary)
	}
	if res.IsError {
		t.Fatalf("%v failed: %s", payload, res.Content[0].Text)
	}
	return res.Content[0].Text
}

// carded requires that the call raised a card (declined here, so nothing changes).
func (e selfTuneEnv) carded(t *testing.T, machine, session string, payload any) proto.Interaction {
	t.Helper()
	res, card := e.call(machine, session, payload)
	if card == nil {
		t.Fatalf("%v from %s/%s changed without a card: %+v", payload, machine, session, res)
	}
	return *card
}

func (e selfTuneEnv) get(t *testing.T, key string) string {
	t.Helper()
	res, _ := e.call(tuneMachine, tuneMain, map[string]any{"action": "get", "key": key})
	if res.IsError {
		t.Fatalf("get %s: %s", key, res.Content[0].Text)
	}
	return res.Content[0].Text
}

func (e selfTuneEnv) stored(t *testing.T) map[string]json.RawMessage {
	t.Helper()
	var m map[string]json.RawMessage
	if _, err := e.store.Setting(t.Context(), "assistant", &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func set(key string, value any) map[string]any {
	return map[string]any{"action": "set", "key": key, "value": value, "reason": "tighten the loop"}
}

func TestSelfTuneEachAllowlistedSettingSkipsCardIsJournaledAndRollsBack(t *testing.T) {
	e := newSelfTuneEnv(t, "model_led")
	for i, tc := range []struct {
		key           string
		value         any
		before, after string
	}{
		{"assistant.task_lessons", true, "false", "true"},
		{"assistant.supervision_batch_minutes", 7, "", "7"},
		{"assistant.auto_review_focus_prompt", "Check migrations.", "", "Check migrations."},
		{"assistant.leader_acceptance_prompt", "Leads verify with CI.", "Leads verify their own work.", "Leads verify with CI."},
		{"assistant.main_background_folded", false, "true", "false"},
		{"assistant.fold_routine_relay_replies", true, "false", "true"},
	} {
		t.Run(tc.key, func(t *testing.T) {
			before := e.get(t, tc.key)
			if tc.before != "" && !strings.Contains(before, tc.before) {
				t.Fatalf("before = %q, want %q", before, tc.before)
			}
			id := fmt.Sprintf("st-%d", 2*i+1)
			out := e.tune(t, set(tc.key, tc.value))
			if !strings.Contains(out, "audit "+id) || !strings.Contains(out, settings.SelfTuneKey) {
				t.Fatalf("result does not name audit %s: %s", id, out)
			}
			if got := e.get(t, tc.key); !strings.Contains(got, tc.after) {
				t.Fatalf("after = %q, want %q", got, tc.after)
			}
			journal := e.get(t, settings.SelfTuneKey)
			for _, want := range []string{id, tc.key, "main server/main-1", "active", "reason: tighten the loop"} {
				if !strings.Contains(journal, want) {
					t.Fatalf("journal lacks %q:\n%s", want, journal)
				}
			}
			out = e.tune(t, set(settings.SelfTuneKey, id))
			if !strings.Contains(out, "Rolled back "+id) {
				t.Fatalf("rollback = %s", out)
			}
			if got := e.get(t, tc.key); got != before {
				t.Fatalf("after rollback = %q, want exactly %q", got, before)
			}
			if out = e.tune(t, set(settings.SelfTuneKey, id)); !strings.Contains(out, "already rolled back") {
				t.Fatalf("second rollback = %s", out)
			}
		})
	}
	// The journal is in the saved settings, so it survives a restart, and every rollback is recorded.
	var j struct {
		Records []json.RawMessage `json:"records"`
	}
	if err := json.Unmarshal(e.stored(t)["self_tune"], &j); err != nil || len(j.Records) != 12 {
		t.Fatalf("stored journal: %v %s", err, e.stored(t)["self_tune"])
	}
	if e.hub.pendingCardCount() != 0 {
		t.Fatal("a card was raised")
	}
}

func TestSelfTuneDirectionPromptJournalsDiffAndRollsBack(t *testing.T) {
	e := newSelfTuneEnv(t, "model_led")
	out := e.tune(t, set(tunePrompt, map[string]string{"old": "Rule B", "new": "Rule B (tightened)"}))
	if !strings.Contains(out, "audit st-1") {
		t.Fatalf("prompt self-tune = %s", out)
	}
	if got := e.get(t, tunePrompt); got != "Rule A\nRule B (tightened)\nRule C" {
		t.Fatalf("prompt = %q", got)
	}
	journal := e.get(t, settings.SelfTuneKey)
	if !strings.Contains(journal, "- Rule B\n") || !strings.Contains(journal, "+ Rule B (tightened)") || strings.Contains(journal, "Rule A") {
		t.Fatalf("journal must hold a line diff of the prompt:\n%s", journal)
	}
	e.tune(t, set(tunePrompt, "Rule A only"))
	// The older entry cannot be rolled back over the newer one.
	if res, card := e.call(tuneMachine, tuneMain, set(settings.SelfTuneKey, "st-1")); card != nil || !res.IsError || !strings.Contains(res.Content[0].Text, "roll back the newer change first") {
		t.Fatalf("stale prompt rollback = %+v card=%v", res, card)
	}
	e.tune(t, set(settings.SelfTuneKey, "latest"))
	e.tune(t, set(settings.SelfTuneKey, "latest"))
	if got := e.get(t, tunePrompt); got != "Rule A\nRule B\nRule C" {
		t.Fatalf("prompt after both rollbacks = %q", got)
	}
	// Only the prompt changed: no permission or structure field of the hub's settings moved.
	m := e.stored(t)
	for _, key := range []string{"standing_authorizations", "agent_card_supervision", "agent_cards_to_owner"} {
		if _, ok := m[key]; ok {
			t.Errorf("%s appeared in the saved settings", key)
		}
	}
	if string(m["orchestration_policy"]) != `"model_led"` || string(m["leaders"]) != `["lead1"]` {
		t.Fatalf("policy or directions changed: %s %s", m["orchestration_policy"], m["leaders"])
	}
	if res, card := e.call(tuneMachine, tuneMain, set("direction.nope.prompt", "x")); card != nil || !res.IsError || !strings.Contains(res.Content[0].Text, "no such direction") {
		t.Fatalf("missing direction = %+v", res)
	}
}

func TestSelfTuneBatchOnlyWhenEveryItemIsAllowlisted(t *testing.T) {
	e := newSelfTuneEnv(t, "model_led")
	out := e.tune(t, map[string]any{"changes": []map[string]any{
		{"action": "set", "key": "assistant.task_lessons", "value": true},
		{"action": "set", "key": "assistant.supervision_batch_minutes", "value": 20},
		{"action": "set", "key": tunePrompt, "value": "Rule A\nRule Z"},
	}, "reason": "model-led tuning"})
	if !strings.Contains(out, "st-1, st-2, st-3") {
		t.Fatalf("batch audit = %s", out)
	}
	if e.get(t, "assistant.supervision_batch_minutes") != "20" || e.get(t, tunePrompt) != "Rule A\nRule Z" {
		t.Fatal("allowlisted batch not applied")
	}
	for name, changes := range map[string][]map[string]any{
		"mixed with max_rework_rounds": {
			{"action": "set", "key": "assistant.task_lessons", "value": false},
			{"action": "set", "key": "assistant.max_rework_rounds", "value": 4}},
		"mixed with orchestration_policy": {
			{"action": "set", "key": "assistant.supervision_batch_minutes", "value": 5},
			{"action": "set", "key": "assistant.orchestration_policy", "value": "guided"}},
		"mixed with tasks.trust": {
			{"action": "set", "key": "assistant.task_lessons", "value": false},
			{"action": "add", "key": "tasks.trust", "value": map[string]any{"machine": "Server", "directory": "~/p"}}},
		"mixed with agent_card_supervision": {
			{"action": "set", "key": "assistant.task_lessons", "value": false},
			{"action": "set", "key": "assistant.agent_card_supervision", "value": "all"}},
	} {
		t.Run(name, func(t *testing.T) {
			e.carded(t, tuneMachine, tuneMain, map[string]any{"changes": changes})
			if e.get(t, "assistant.task_lessons") != "true" || e.get(t, "assistant.supervision_batch_minutes") != "20" {
				t.Fatal("a declined mixed batch changed an allowlisted value")
			}
		})
	}
	if journal := e.get(t, settings.SelfTuneKey); strings.Contains(journal, "st-4") {
		t.Fatalf("a carded batch was journaled as a self-tune:\n%s", journal)
	}
}

func TestSelfTuneKeepsCardsOutsideItsBoundary(t *testing.T) {
	t.Run("guided policy", func(t *testing.T) {
		e := newSelfTuneEnv(t, "guided")
		e.carded(t, tuneMachine, tuneMain, set("assistant.task_lessons", true))
		e.carded(t, tuneMachine, tuneMain, set(tunePrompt, "Rule X"))
		e.carded(t, tuneMachine, tuneMain, map[string]any{"changes": []map[string]any{
			{"action": "set", "key": "assistant.task_lessons", "value": true}}})
		if e.get(t, "assistant.task_lessons") != "false" {
			t.Fatal("guided changed a setting without a card")
		}
	})
	e := newSelfTuneEnv(t, "model_led")
	for _, caller := range []struct{ name, machine, session string }{
		{"another conversation", tuneMachine, "c1"},
		{"main session id from another machine", "laptop", tuneMain},
	} {
		t.Run(caller.name, func(t *testing.T) {
			e.carded(t, caller.machine, caller.session, set("assistant.task_lessons", true))
			e.carded(t, caller.machine, caller.session, map[string]any{"changes": []map[string]any{
				{"action": "set", "key": "assistant.supervision_batch_minutes", "value": 9}}})
		})
	}
	t.Run("direction prompt from another conversation", func(t *testing.T) {
		res, card := e.call(tuneMachine, "c1", set(tunePrompt, "Rule X"))
		if card != nil || !res.IsError || !strings.Contains(res.Content[0].Text, "only the main conversation") {
			t.Fatalf("non-main prompt edit = %+v", res)
		}
	})
	for _, tc := range []struct {
		key   string
		value any
	}{
		{"assistant.agent_card_supervision", "all"},
		{"assistant.agent_cards_to_owner", true},
		{"assistant.orchestration_policy", "guided"},
		{"assistant.max_rework_rounds", 5},
		{"assistant.notes", "about me"},
	} {
		t.Run("main still asks for "+tc.key, func(t *testing.T) {
			e.carded(t, tuneMachine, tuneMain, set(tc.key, tc.value))
		})
	}
	if journal := e.get(t, settings.SelfTuneKey); !strings.Contains(journal, "empty") {
		t.Fatalf("nothing should be journaled:\n%s", journal)
	}
	if e.get(t, "assistant.task_lessons") != "false" {
		t.Fatal("a declined card changed task_lessons")
	}
}

func TestSelfTuneRollbackOutsideMainIsACard(t *testing.T) {
	e := newSelfTuneEnv(t, "model_led")
	e.tune(t, set("assistant.task_lessons", true))
	card := e.carded(t, tuneMachine, "c1", set(settings.SelfTuneKey, "st-1"))
	if !strings.Contains(card.Summary, "st-1") || !strings.Contains(card.Summary, "assistant.task_lessons") {
		t.Fatalf("rollback card = %s", card.Summary)
	}
	if e.get(t, "assistant.task_lessons") != "true" {
		t.Fatal("a declined rollback card changed the value")
	}
	if res, card := e.call(tuneMachine, tuneMain, set(settings.SelfTuneKey, "st-9")); card != nil || !res.IsError {
		t.Fatalf("unknown entry = %+v", res)
	}
}
