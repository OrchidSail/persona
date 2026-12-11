//go:build !assistant_shard || assistant_task

package assistant

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/knowledge"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/assistant/supervisionrole"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

// The personal build's prompt-slimming switches (assistant.prompt_runtime_slim, assistant.prompt_context_dedup,
// assistant.prompt_worker_slim) keep their own stored settings, as upstream, and their effective value is
// stored || autonomous. These tests pin the four outputs they shape: the main conversation's prepared instructions
// and supervision policy, a supervision wakeup, a task worker's first instruction and compaction recovery.

type slimOutputs struct{ main, digest, worker, recovery string }

func slimMainInstructions(t *testing.T, set func(*Settings)) string {
	t.Helper()
	f := claudeMDHub(Device{ID: "server", Name: "Server", Kind: "local"})
	s := newTestService(t, f)
	s.knowledge = newKnowledge(s, &knowledge.Options{Dir: "<hub>/data"})
	ctx := t.Context()
	f.setSessions("server", proto.Session{SessionID: "main-1", MachineID: "server", Assistant: true})
	setSettings(t, s, func(v *Settings) { v.Main, v.MachineID = "main-1", "server"; set(v) })
	if _, err := s.prepare(ctx, "server"); err != nil {
		t.Fatal(err)
	}
	p := f.prepared[len(f.prepared)-1]
	roleParams := map[string]any{}
	if err := s.putSupervisionInstructions(context.WithValue(ctx, supervisionStartup{}, supervisionrole.RoleMain()), "server", "", roleParams); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(map[string]any{"claude_md": p["claude_md"], "work_guide_md": p["work_guide_md"], "views_guide_md": p["views_guide_md"],
		"non_claude_instructions": p["non_claude_instructions"], "prompt_profile": p["prompt_profile"], "supervision_reference": p["supervision_reference"],
		"main_policy": s.settings(ctx).supervisionPolicyFor(supervisionrole.RoleMain()), "role_params": roleParams})
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func slimDigest(t *testing.T, set func(*Settings)) string {
	t.Helper()
	s := newTestService(t, newFakeHub().withMachine())
	setSettings(t, s, set)
	conflict := prompts.SuperviseEntry{ID: "todo_one", Title: "Update the build", Kind: sigPRConflict, Detail: "The delivery PR conflicts",
		DoneWhen: []string{"Build passes"}, Asked: "Use the updated build inputs.", Last: "Previous worker preview", LastAt: time.Unix(100, 0),
		Evidence: []string{"Current criterion evidence"}}
	idle := conflict
	idle.Kind, idle.Detail, idle.Last, idle.LastAt = sigIdle, "The worker left a checkpoint", "Latest worker answer", time.Unix(200, 0)
	return s.renderQueuedDigest(t.Context(), s.settings(t.Context()).Main, []prompts.SuperviseEntry{conflict, idle})
}

func slimWorker(t *testing.T, set func(*Settings)) string {
	t.Helper()
	s, f, _ := taskHandoffTestFixture(t, "codex")
	f.hello.Locale = "en"
	setSettings(t, s, set)
	args, err := json.Marshal(map[string]any{"tasks": []any{PlanTask{Title: "Inspect", Machine: "box", Cwd: "/code/app", Role: "worker",
		UserRequested: true, Permission: "bypassPermissions", Prompt: "Investigate the example.", DoneWhen: []string{"Explain the regression."}}}})
	if err != nil {
		t.Fatal(err)
	}
	return taskHandoffTestCall(t, s, f, "task_plan", args)
}

func slimRecovery(t *testing.T, set func(*Settings)) string {
	t.Helper()
	s, f := notesEnv(t)
	f.mu.Lock()
	f.hello.Locale = "en"
	f.mu.Unlock()
	setSettings(t, s, func(v *Settings) { v.Notes = ptr("Use my local time.\nAsk before publishing."); set(v) })
	return s.compactRecoveryContext(t.Context(), ContextParams{MachineID: "server", SessionID: "conv_lead", RecoveryID: "checkpoint"}).Recovery
}

func renderSlimOutputs(t *testing.T, set func(*Settings)) slimOutputs {
	t.Helper()
	return slimOutputs{slimMainInstructions(t, set), slimDigest(t, set), slimWorker(t, set), slimRecovery(t, set)}
}

func storeSlim(policy string, runtime, dedup, worker *bool) func(*Settings) {
	return func(v *Settings) {
		v.OrchestrationPolicy, v.PromptRuntimeSlim, v.PromptContextDedup, v.PromptWorkerSlim = policy, runtime, dedup, worker
	}
}

// Under guided (and a stored model_led, the retired tier that reads as guided) with the three switches unset or stored false, every output
// is byte for byte the pristine upstream default; a switch stored true under guided takes effect alone; autonomous turns
// all three on whatever is stored.
func TestPromptSlimTierByteParityAndOr(t *testing.T) {
	pristine := renderSlimOutputs(t, func(*Settings) {})
	off := new(false)
	for name, set := range map[string]func(*Settings){
		"guided unset": storeSlim(orchestrationGuided, nil, nil, nil),
		"guided false": storeSlim(orchestrationGuided, off, off, off),
		"empty false":  storeSlim("", off, off, off),
	} {
		if got := renderSlimOutputs(t, set); got != pristine {
			t.Errorf("%s differs from the pristine default:\nmain %v digest %v worker %v recovery %v", name,
				got.main == pristine.main, got.digest == pristine.digest, got.worker == pristine.worker, got.recovery == pristine.recovery)
		}
	}
	on := new(true)
	runtime := renderSlimOutputs(t, storeSlim(orchestrationGuided, on, nil, nil))
	if runtime.main == pristine.main || runtime.digest != pristine.digest || runtime.worker != pristine.worker || runtime.recovery != pristine.recovery {
		t.Error("prompt_runtime_slim stored true under guided did not change only the main instructions")
	}
	dedup := renderSlimOutputs(t, storeSlim(orchestrationGuided, nil, on, nil))
	if dedup.main != pristine.main || dedup.digest == pristine.digest || dedup.worker != pristine.worker || dedup.recovery == pristine.recovery {
		t.Error("prompt_context_dedup stored true under guided did not change only the wakeup and recovery")
	}
	worker := renderSlimOutputs(t, storeSlim(orchestrationGuided, nil, nil, on))
	if worker.main != pristine.main || worker.digest != pristine.digest || worker.worker == pristine.worker || worker.recovery != pristine.recovery {
		t.Error("prompt_worker_slim stored true under guided did not change only the worker's first instruction")
	}
	// A stored model_led is the retired tier: guided, byte for byte, and its switches apply as stored.
	for _, legacy := range []string{settings.LegacyOrchestrationModelLed, " MODEL_LED "} {
		if renderSlimOutputs(t, storeSlim(legacy, off, off, off)) != pristine || renderSlimOutputs(t, storeSlim(legacy, nil, nil, nil)) != pristine {
			t.Errorf("stored %q is not the pristine guided default", legacy)
		}
		if renderSlimOutputs(t, storeSlim(legacy, nil, on, nil)) != dedup {
			t.Errorf("stored %q does not apply a stored switch as guided does", legacy)
		}
	}
	for name, set := range map[string]func(*Settings){
		"autonomous unset": storeSlim(orchestrationAutonomous, nil, nil, nil),
		"autonomous false": storeSlim(orchestrationAutonomous, off, off, off),
	} {
		got := renderSlimOutputs(t, set)
		if got.main == pristine.main || got.digest != dedup.digest || got.recovery != dedup.recovery || len(got.worker)*2 > len(pristine.worker) {
			t.Errorf("%s did not turn on every slimming option (digest %v recovery %v worker %d/%d bytes)", name,
				got.digest == dedup.digest, got.recovery == dedup.recovery, len(got.worker), len(pristine.worker))
		}
	}
}

// Switching the tier changes the effective values and the prepared instructions at once and never rewrites what is
// stored; switching back restores the stored values.
func TestPromptSlimTierSwitchKeepsStoredValues(t *testing.T) {
	f := claudeMDHub(Device{ID: "server", Name: "Server", Kind: "local"})
	store := &memStore{}
	s := newServiceOn(t, f, store)
	s.knowledge = newKnowledge(s, &knowledge.Options{Dir: "<hub>/data"})
	ctx := t.Context()
	setSettings(t, s, func(v *Settings) { v.PromptRuntimeSlim, v.PromptContextDedup = new(false), new(true) }) // worker slim unset
	stored := func() map[string]any {
		t.Helper()
		var raw map[string]any
		if _, err := store.Setting(ctx, settingsKey, &raw); err != nil {
			t.Fatal(err)
		}
		return map[string]any{"runtime": raw["prompt_runtime_slim"], "dedup": raw["prompt_context_dedup"], "worker": raw["prompt_worker_slim"]}
	}
	want := map[string]any{"runtime": false, "dedup": true, "worker": nil}
	view := func(body string, runtime, dedup, worker bool) {
		t.Helper()
		method := http.MethodGet
		if body != "" {
			method = http.MethodPut
		}
		res, v := permissionSettingsRequest(t, s, method, "/api/v1/assistant", s.managerIdentity(), "full", body)
		if res.Code != http.StatusOK || v.PromptRuntimeSlim != runtime || v.PromptContextDedup != dedup || v.PromptWorkerSlim != worker {
			t.Fatalf("%s %s = %d runtime %v dedup %v worker %v", method, body, res.Code, v.PromptRuntimeSlim, v.PromptContextDedup, v.PromptWorkerSlim)
		}
		if got := stored(); got["runtime"] != want["runtime"] || got["dedup"] != want["dedup"] || got["worker"] != want["worker"] {
			t.Fatalf("stored values were rewritten: %v", got)
		}
	}
	prepared := func() string {
		t.Helper()
		if _, err := s.prepare(ctx, "server"); err != nil {
			t.Fatal(err)
		}
		md, _ := json.Marshal(f.prepared[len(f.prepared)-1]["non_claude_instructions"])
		return string(md)
	}
	view("", false, true, false)
	guided := prepared()
	view(`{"orchestration_policy":"autonomous","confirm_autonomous":true}`, true, true, true)
	if !s.settings(ctx).promptRuntimeSlimOn() || !s.promptWorkerSlimOn(ctx) || prepared() == guided {
		t.Fatal("autonomous did not turn the slimming options on in the prepared instructions")
	}
	view(`{"orchestration_policy":"model_led"}`, false, true, false)
	view(`{"orchestration_policy":"guided"}`, false, true, false)
	if prepared() != guided {
		t.Fatal("switching back to guided did not restore the stored instructions")
	}
}

// persona_settings: get reports the effective value, its source and the stored value; set compares and writes the
// stored value even under autonomous; model_led is accepted as guided and its bundle is retired; the model cannot raise the tier.
func TestPromptSlimPersonaSettings(t *testing.T) {
	store := &memStore{}
	s := newServiceOn(t, newFakeHub().withMachine(), store)
	ctx := t.Context()
	call := func(args string) proto.ToolResult {
		return s.Tool(ctx, ToolCall{Name: "persona_settings", Arguments: json.RawMessage(args), MachineID: "server", SessionID: "c1"})
	}
	approve := func(args string) string {
		t.Helper()
		done := make(chan proto.ToolResult, 1)
		go func() { done <- call(args) }()
		card, ok := awaitCard(s)
		if !ok {
			t.Fatalf("%s: no approval card", args)
		}
		if _, err := s.Action(ctx, Action{Op: "answer", InteractionID: card.ID, Answer: json.RawMessage(`{"allow":true}`)}); err != nil {
			t.Fatal(err)
		}
		select {
		case out := <-done:
			if out.IsError {
				t.Fatalf("%s: %+v", args, out)
			}
			return out.Content[0].Text
		case <-time.After(5 * time.Second):
			t.Fatalf("%s did not return", args)
		}
		return ""
	}
	off, on := new(false), new(true)
	for _, key := range []string{settings.PromptRuntimeSlimKey, settings.PromptContextDedupKey, settings.PromptWorkerSlimKey} {
		field := map[string]func(*Settings) **bool{
			settings.PromptRuntimeSlimKey:  func(v *Settings) **bool { return &v.PromptRuntimeSlim },
			settings.PromptContextDedupKey: func(v *Settings) **bool { return &v.PromptContextDedup },
			settings.PromptWorkerSlimKey:   func(v *Settings) **bool { return &v.PromptWorkerSlim },
		}[key]
		for _, tc := range []struct {
			policy string
			saved  *bool
			want   string
		}{
			{orchestrationAutonomous, nil, "true (effective: true, source: orchestration_policy=autonomous, stored: unset)"},
			{orchestrationAutonomous, off, "true (effective: true, source: orchestration_policy=autonomous, stored: false)"},
			{orchestrationAutonomous, on, "true (effective: true, source: setting+orchestration_policy=autonomous, stored: true)"},
			{orchestrationGuided, on, "true (effective: true, source: setting, stored: true)"},
			{orchestrationGuided, off, "false (effective: false, source: setting, stored: false)"},
			{orchestrationGuided, nil, "false (effective: false, source: default, stored: unset)"},
		} {
			setSettings(t, s, func(v *Settings) { v.OrchestrationPolicy = tc.policy; *field(v) = tc.saved })
			if got := call(`{"action":"get","key":"` + key + `"}`); got.IsError || got.Content[0].Text != tc.want {
				t.Fatalf("%s get under %s stored %v = %+v, want %q", key, tc.policy, tc.saved, got, tc.want)
			}
		}
		storedOf := func() *bool { v := s.settings(ctx); return *field(&v) }
		// Under autonomous with stored true, set false writes false although the effective value stays true.
		setSettings(t, s, func(v *Settings) { v.OrchestrationPolicy = orchestrationAutonomous; *field(v) = on })
		if text := approve(`{"action":"set","key":"` + key + `","value":false}`); !strings.Contains(text, "stays in effect") {
			t.Fatalf("%s set false under autonomous: %q", key, text)
		}
		if got := storedOf(); got == nil || *got {
			t.Fatalf("%s set false under autonomous stored %v", key, got)
		}
		// From stored false and from unset, set true stores true instead of answering unchanged.
		for _, start := range []*bool{off, nil} {
			setSettings(t, s, func(v *Settings) { *field(v) = start })
			approve(`{"action":"set","key":"` + key + `","value":true}`)
			if got := storedOf(); got == nil || !*got {
				t.Fatalf("%s set true under autonomous from %v stored %v", key, start, got)
			}
		}
		if got := call(`{"action":"set","key":"` + key + `","value":true}`); got.IsError || !strings.Contains(got.Content[0].Text, "stored: true") {
			t.Fatalf("%s set true again = %+v", key, got)
		}
		setSettings(t, s, func(v *Settings) { v.OrchestrationPolicy = orchestrationGuided; *field(v) = nil })
	}
	// The model_led bundle is retired and model_led is guided (a no-op here that says so); autonomous is refused.
	if got := call(`{"action":"get","key":"assistant.model_led_bundle"}`); !got.IsError || !strings.Contains(got.Content[0].Text, "retired") {
		t.Fatalf("model_led_bundle get = %+v", got)
	}
	if got := call(`{"action":"set","key":"assistant.orchestration_policy","value":"model_led"}`); got.IsError ||
		!strings.Contains(got.Content[0].Text, "model_led was retired") || orchestrationPolicyOf(s.settings(ctx)) != orchestrationGuided {
		t.Fatalf("model_led set under guided = %+v, policy %q", got, s.settings(ctx).OrchestrationPolicy)
	}
	for _, args := range []string{`{"action":"set","key":"assistant.orchestration_policy","value":"autonomous"}`,
		`{"changes":[{"action":"set","key":"assistant.orchestration_policy","value":"autonomous"}]}`} {
		if got := call(args); !got.IsError || s.autonomousOrchestration(ctx) {
			t.Fatalf("%s = %+v", args, got)
		}
	}
}
