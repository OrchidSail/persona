//go:build !assistant_shard || assistant_todo

package assistant

import (
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/settings"
)

// The one-time move of a stored model_led to guided on a manager's start (the full matrix of stored values is
// settings.TestRetireModelLedPolicyMatrix): only orchestration_policy changes, every other field and setting keeps its
// bytes, a restart changes nothing, the view carries the notice only after a move, and the owner's live shape
// (autonomous, slimming switches stored in a mix) reads the same before and after.
func TestRetireModelLedPolicyOnStartup(t *testing.T) {
	const others = `"main":"main-1","machine_id":"server","autopull_idle_directions":true,"auto_supervision_mode":"all",` +
		`"prompt_runtime_slim":false,"prompt_context_dedup":true,"a_field_from_a_newer_build":{"kept":[1,2,3]}`
	stored := func(st Store, key string) map[string]json.RawMessage {
		var raw map[string]json.RawMessage
		if _, err := st.Setting(t.Context(), key, &raw); err != nil {
			t.Fatal(err)
		}
		return raw
	}
	for _, tc := range []struct{ policy, want, notice string }{
		{`" Model_Led "`, settings.OrchestrationGuided, settings.NoticeModelLedRetired},
		{`"guided"`, settings.OrchestrationGuided, ""},
		{`"autonomous"`, settings.OrchestrationAutonomous, ""},
	} {
		st := &memStore{}
		_ = st.PutSetting(t.Context(), settingsKey, json.RawMessage(`{`+others+`,"orchestration_policy":`+tc.policy+`}`))
		_ = st.PutSetting(t.Context(), "assistant.task_wake", json.RawMessage(`{"wake_on":"whatsapp"}`))
		s := newServiceOn(t, newFakeHub().withMachine(), st)
		slim := func() string {
			return s.promptSlimStatus(t.Context(), func(v *Settings) **bool { return &v.PromptRuntimeSlim }) + "|" +
				s.promptSlimStatus(t.Context(), func(v *Settings) **bool { return &v.PromptContextDedup }) + "|" +
				s.promptSlimStatus(t.Context(), func(v *Settings) **bool { return &v.PromptWorkerSlim })
		}
		before, slimBefore := stored(st, settingsKey), slim() // a cached read before the move must not hide it
		s.retireModelLedPolicy(t.Context())
		after := stored(st, settingsKey)
		for k, v := range before {
			if want := string(v); k == "orchestration_policy" && tc.notice != "" && string(after[k]) != `"guided"` ||
				(k != "orchestration_policy" || tc.notice == "") && string(after[k]) != want {
				t.Fatalf("%s: %s = %s, before %s", tc.policy, k, after[k], v)
			}
		}
		if len(after) != len(before) || string(stored(st, "assistant.task_wake")["wake_on"]) != `"whatsapp"` {
			t.Fatalf("%s: other fields or settings changed: %v", tc.policy, after)
		}
		if v := s.view(t.Context(), false); v.OrchestrationPolicy != tc.want || v.OrchestrationPolicyNotice != tc.notice {
			t.Fatalf("%s: view %q notice %q", tc.policy, v.OrchestrationPolicy, v.OrchestrationPolicyNotice)
		}
		if tc.want == settings.OrchestrationAutonomous && (slim() != slimBefore || slim() != "true (effective: true, source: "+
			"orchestration_policy=autonomous, stored: false)|true (effective: true, source: setting+orchestration_policy=autonomous, "+
			"stored: true)|true (effective: true, source: orchestration_policy=autonomous, stored: unset)") {
			t.Fatalf("autonomous switches changed: %q -> %q", slimBefore, slim())
		}
		again := newServiceOn(t, newFakeHub().withMachine(), st) // a restart: nothing to move, no notice
		again.retireModelLedPolicy(t.Context())
		if got := stored(st, settingsKey); string(got["orchestration_policy"]) != string(after["orchestration_policy"]) ||
			again.view(t.Context(), false).OrchestrationPolicyNotice != "" {
			t.Fatalf("%s: a second run changed something", tc.policy)
		}
	}
}
