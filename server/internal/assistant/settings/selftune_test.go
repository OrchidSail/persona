package settings

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/approval"
	"github.com/nwverse/persona/server/internal/assistant/settingcard"
)

// tuneDoc mirrors the saved assistant settings' shape for the allowlisted fields: pointers keep unset apart from an
// explicitly saved default, as in assistant.Settings. hidden is unexported state a JSON round trip would lose.
type tuneDoc struct {
	TaskLessons             *bool           `json:"task_lessons,omitempty"`
	SupervisionBatchMinutes *int            `json:"supervision_batch_minutes,omitempty"`
	AutoReviewFocusPrompt   string          `json:"auto_review_focus_prompt,omitempty"`
	LeaderAcceptancePrompt  string          `json:"leader_acceptance_prompt,omitempty"`
	MainBackgroundFolded    *bool           `json:"main_background_folded,omitempty"`
	FoldRoutineRelayReplies *bool           `json:"fold_routine_relay_replies,omitempty"`
	AgentCardSupervision    string          `json:"agent_card_supervision,omitempty"`
	OrchestrationPolicy     string          `json:"orchestration_policy,omitempty"`
	SelfTune                json.RawMessage `json:"self_tune,omitempty"`
	hidden                  string
}

func tuneJournal(v *tuneDoc) *json.RawMessage { return &v.SelfTune }

func tuneCtx() context.Context {
	return WithSelfTune(settingcard.With(context.Background(), "owner asked to tighten review", "tighten review"),
		"server", "main-1", ModelLedTargetPolicy)
}

func mutate(t *testing.T, ctx context.Context, v *tuneDoc, fn func(*tuneDoc)) {
	t.Helper()
	if err := RecordSelfTune(ctx, func(v *tuneDoc) error { fn(v); return nil }, tuneJournal)(v); err != nil {
		t.Fatal(err)
	}
}

func journalOf(t *testing.T, v tuneDoc) selfTuneJournal {
	t.Helper()
	j, err := decodeSelfTuneJournal(v.SelfTune)
	if err != nil {
		t.Fatal(err)
	}
	return j
}

func TestSelfTuneAllowedNeedsModelLedTrustedMainAndAllowlist(t *testing.T) {
	forbidden := []string{"tasks.trust", "assistant.standing_authorizations", "assistant.agent_card_supervision",
		"assistant.agent_cards_to_owner", "assistant.orchestration_policy", "assistant.notes", "assistant.launcher",
		"model_profiles.tiers", "model_config.kb", "assistant.recording_audio_days", "assistant.max_rework_rounds",
		"assistant.auto_approve_reversible_settings", "modules", "direction..prompt", "direction.lead1.model"}
	want := []string{"assistant.auto_review_focus_prompt", "assistant.fold_routine_relay_replies",
		"assistant.leader_acceptance_prompt", "assistant.main_background_folded", "assistant.supervision_batch_minutes",
		"assistant.task_lessons"}
	if got := SelfTuneKeys(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("allowlist = %v, want exactly %v", got, want)
	}
	for _, key := range append(want, "direction.lead1.prompt") {
		if !SelfTuneAllowed(ModelLedTargetPolicy, true, key) {
			t.Errorf("%s should skip its card under model_led from the trusted main conversation", key)
		}
		if SelfTuneAllowed("guided", true, key) || SelfTuneAllowed("", true, key) {
			t.Errorf("%s must keep its card under guided", key)
		}
		if SelfTuneAllowed(ModelLedTargetPolicy, false, key) {
			t.Errorf("%s must keep its card outside the trusted main conversation", key)
		}
	}
	for _, key := range forbidden {
		if SelfTuneAllowed(ModelLedTargetPolicy, true, key) {
			t.Errorf("%s must never skip its card", key)
		}
		if SelfTuneAllowed(ModelLedTargetPolicy, true, "assistant.task_lessons", key) {
			t.Errorf("a batch mixing %s must keep its card", key)
		}
	}
	if !SelfTuneAllowed(ModelLedTargetPolicy, true, want...) {
		t.Error("an all-allowlisted batch should skip its card")
	}
	if SelfTuneAllowed(ModelLedTargetPolicy, true) {
		t.Error("no keys (a batch with an add or remove) must keep its card")
	}
	if !SelfTuneAllowed("guided", true, SelfTuneKey) || SelfTuneAllowed(ModelLedTargetPolicy, false, SelfTuneKey) {
		t.Error("a rollback needs exactly the trusted main conversation")
	}
	if SelfTuneAllowed(ModelLedTargetPolicy, true, SelfTuneKey, "assistant.task_lessons") {
		t.Error("a rollback mixed with another key must keep its card")
	}
}

func TestBatchSetKeysRefusesAddAndRemove(t *testing.T) {
	req, ok, err := ParseBatchRequest(json.RawMessage(`{"changes":[{"action":"set","key":"assistant.task_lessons","value":true},{"action":"set","key":"assistant.supervision_batch_minutes","value":5}]}`))
	if err != nil || !ok {
		t.Fatalf("parse: %v %v", ok, err)
	}
	if got := req.SetKeys(); strings.Join(got, ",") != "assistant.task_lessons,assistant.supervision_batch_minutes" {
		t.Fatalf("SetKeys = %v", got)
	}
	req, _, err = ParseBatchRequest(json.RawMessage(`{"changes":[{"action":"set","key":"assistant.task_lessons","value":true},{"action":"add","key":"tasks.trust","value":{"machine":"m","directory":"/x"}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := req.SetKeys(); got != nil {
		t.Fatalf("a batch with an add must report no keys, got %v", got)
	}
}

func TestRecordSelfTuneJournalsEachAllowlistedFieldInTheSameWrite(t *testing.T) {
	on, five := true, 5
	v := tuneDoc{hidden: "kept"}
	ctx := tuneCtx()
	mutate(t, ctx, &v, func(v *tuneDoc) {
		v.TaskLessons, v.SupervisionBatchMinutes = &on, &five
		v.AutoReviewFocusPrompt, v.LeaderAcceptancePrompt = "check tests", "split verification"
		v.MainBackgroundFolded, v.FoldRoutineRelayReplies = new(bool), &on
		v.AgentCardSupervision = "owner" // not allowlisted: never journaled as a self-tune
	})
	j := journalOf(t, v)
	if len(j.Records) != 6 || j.Seq != 6 {
		t.Fatalf("journal = %+v, want 6 entries", j)
	}
	seen := map[string]selfTuneRecord{}
	for _, r := range j.Records {
		seen[r.Key] = r
		if r.Kind != selfTuneKind || r.Caller != "main server/main-1" || r.Policy != ModelLedTargetPolicy ||
			r.Reason != "owner asked to tighten review" || r.UserQuote != "tighten review" || r.At.IsZero() ||
			string(r.Before) != "null" || !strings.HasPrefix(r.ID, "st-") {
			t.Errorf("entry %+v", r)
		}
	}
	for key, after := range map[string]string{"assistant.task_lessons": "true", "assistant.supervision_batch_minutes": "5",
		"assistant.auto_review_focus_prompt": `"check tests"`, "assistant.leader_acceptance_prompt": `"split verification"`,
		"assistant.main_background_folded": "false", "assistant.fold_routine_relay_replies": "true"} {
		if got := string(seen[key].After); got != after {
			t.Errorf("%s after = %s, want %s", key, got, after)
		}
	}
	if v.hidden != "kept" {
		t.Fatal("recording lost unexported state")
	}
	if ids := SelfTuneResult(ctx, "saved"); !strings.Contains(ids, "st-1, st-2") || !strings.Contains(ids, SelfTuneKey) {
		t.Fatalf("result does not name the audit ids and the rollback: %s", ids)
	}

	// The same value again, an unrelated field, and a write outside a run journal nothing.
	mutate(t, ctx, &v, func(v *tuneDoc) { v.TaskLessons = &on; v.OrchestrationPolicy = "model_led" })
	mutate(t, context.Background(), &v, func(v *tuneDoc) { v.TaskLessons = new(bool) })
	if got := journalOf(t, v); len(got.Records) != 6 {
		t.Fatalf("unexpected entries: %+v", got.Records[6:])
	}
	if SelfTuneResult(context.Background(), "plain") != "plain" {
		t.Fatal("a result outside a run must be unchanged")
	}
}

func TestRecordSelfTuneFlushesQueuedPromptAndLeavesFailedMutationAlone(t *testing.T) {
	ctx := tuneCtx()
	if NoteSelfTunePrompt(context.Background(), "direction.lead1.prompt", "a", "b") {
		t.Fatal("outside a run nothing is queued")
	}
	if !NoteSelfTunePrompt(ctx, "direction.lead1.prompt", "rule A\nrule B", "rule A\nrule C") {
		t.Fatal("inside a run the prompt change is queued")
	}
	var v tuneDoc
	boom := errors.New("boom")
	if err := RecordSelfTune(ctx, func(*tuneDoc) error { return boom }, tuneJournal)(&v); !errors.Is(err, boom) || v.SelfTune != nil {
		t.Fatalf("failed mutation: err=%v journal=%s", err, v.SelfTune)
	}
	mutate(t, ctx, &v, func(*tuneDoc) {})
	j := journalOf(t, v)
	if len(j.Records) != 1 || j.Records[0].Key != "direction.lead1.prompt" || jsonText(j.Records[0].After) != "rule A\nrule C" {
		t.Fatalf("queued prompt entry = %+v", j.Records)
	}
	mutate(t, ctx, &v, func(*tuneDoc) {})
	if len(journalOf(t, v).Records) != 1 {
		t.Fatal("a flushed prompt entry must not be written twice")
	}
	out, err := FormatSelfTuneJournal(v.SelfTune)
	if err != nil || !strings.Contains(out, "- rule B") || !strings.Contains(out, "+ rule C") || strings.Contains(out, "rule A") {
		t.Fatalf("journal view must show a line diff of the prompt: %v\n%s", err, out)
	}
}

func TestSelfTuneRollbackRestoresExactlyOnceAndRefusesStaleOrUnknown(t *testing.T) {
	ctx := tuneCtx()
	on, ten := true, 10
	v := tuneDoc{hidden: "kept", LeaderAcceptancePrompt: "old guidance"}
	mutate(t, ctx, &v, func(v *tuneDoc) { v.TaskLessons = &on })                       // st-1: unset -> true
	mutate(t, ctx, &v, func(v *tuneDoc) { v.LeaderAcceptancePrompt = "new guidance" }) // st-2
	mutate(t, ctx, &v, func(v *tuneDoc) { v.SupervisionBatchMinutes = &ten })          // st-3

	p, err := PlanSelfTuneRollback(v.SelfTune, json.RawMessage(`"latest"`))
	if err != nil || p.rec.ID != "st-3" || p.AlreadyRolledBack() != "" {
		t.Fatalf("latest = %+v, %v", p.rec, err)
	}
	now := time.Date(2026, 12, 7, 1, 2, 3, 0, time.UTC)
	if err := ApplySelfTuneRollback(ctx, &v, tuneJournal, p, now); err != nil {
		t.Fatal(err)
	}
	if v.SupervisionBatchMinutes != nil || v.hidden != "kept" || v.LeaderAcceptancePrompt != "new guidance" {
		t.Fatalf("rollback restored the wrong state: %+v", v)
	}
	// Explicit ids, the object form, and the prompt field.
	p, err = PlanSelfTuneRollback(v.SelfTune, json.RawMessage(`{"rollback":"st-2"}`))
	if err != nil {
		t.Fatal(err)
	}
	if b, a := p.Preview(); b != "new guidance" || a != "old guidance" {
		t.Fatalf("preview = %q -> %q", b, a)
	}
	if err := ApplySelfTuneRollback(ctx, &v, tuneJournal, p, now); err != nil || v.LeaderAcceptancePrompt != "old guidance" {
		t.Fatalf("prompt rollback: %v %+v", err, v)
	}
	j := journalOf(t, v)
	if len(j.Records) != 5 || j.Records[2].RolledBackBy != "st-4" || j.Records[3].RollsBack != "st-3" || j.Records[3].Kind != rollbackKind ||
		j.Records[4].RollsBack != "st-2" || j.Records[1].RolledBackBy != "st-5" || j.Records[3].Caller != "main server/main-1" {
		t.Fatalf("journal after rollbacks = %+v", j.Records)
	}

	// Twice: the second plan sees it was rolled back and changes nothing.
	again, err := PlanSelfTuneRollback(v.SelfTune, json.RawMessage(`"st-3"`))
	if err != nil || again.AlreadyRolledBack() != "st-4" || !strings.Contains(again.Summary(), "already rolled back by st-4") {
		t.Fatalf("second rollback = %+v %v", again, err)
	}
	// A stale plan applied after someone else rolled it back is refused too.
	if err := ApplySelfTuneRollback(ctx, &v, tuneJournal, SelfTuneRollback{rec: j.Records[2]}, now); !errors.Is(err, approval.ErrStale) {
		t.Fatalf("racing second rollback = %v", err)
	}
	// A value changed after the entry: refuse, roll back the newer change first.
	v.TaskLessons = new(bool)
	p, _ = PlanSelfTuneRollback(v.SelfTune, json.RawMessage(`"st-1"`))
	if err := ApplySelfTuneRollback(ctx, &v, tuneJournal, p, now); !errors.Is(err, approval.ErrStale) || *v.TaskLessons {
		t.Fatalf("stale rollback = %v, value %v", err, *v.TaskLessons)
	}
	for value, want := range map[string]string{`"st-99"`: "no self-tune journal entry", `"st-4"`: "itself a rollback",
		`""`: "value must be", `{"rollback":"st-1","x":1}`: "value must be", `7`: "value must be"} {
		if _, err := PlanSelfTuneRollback(v.SelfTune, json.RawMessage(value)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("plan %s = %v, want %q", value, err, want)
		}
	}
	if _, err := PlanSelfTuneRollback(nil, json.RawMessage(`"latest"`)); err == nil {
		t.Error("latest on an empty journal must fail")
	}
}

func TestSelfTuneRollbackKeepsExplicitDefaultApartFromUnset(t *testing.T) {
	ctx := tuneCtx()
	off, on := false, true
	v := tuneDoc{MainBackgroundFolded: &off} // an explicit false, not unset
	mutate(t, ctx, &v, func(v *tuneDoc) { v.MainBackgroundFolded = &on })
	p, err := PlanSelfTuneRollback(v.SelfTune, json.RawMessage(`"latest"`))
	if err != nil {
		t.Fatal(err)
	}
	if err := ApplySelfTuneRollback(ctx, &v, tuneJournal, p, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if v.MainBackgroundFolded == nil || *v.MainBackgroundFolded {
		t.Fatalf("rollback must restore the explicit false, got %v", v.MainBackgroundFolded)
	}
}

func TestSelfTunePromptRollbackChecksCurrentText(t *testing.T) {
	ctx := tuneCtx()
	var v tuneDoc
	NoteSelfTunePrompt(ctx, "direction.lead1.prompt", "before", "after")
	mutate(t, ctx, &v, func(*tuneDoc) {})
	p, err := PlanSelfTuneRollback(v.SelfTune, json.RawMessage(`"latest"`))
	if err != nil {
		t.Fatal(err)
	}
	if id, ok := p.DirectionID(); !ok || id != "lead1" || p.PromptBefore() != "before" {
		t.Fatalf("prompt plan = %q %v %q", id, ok, p.PromptBefore())
	}
	if p.CheckPrompt("after") != nil || !errors.Is(p.CheckPrompt("edited by hand"), approval.ErrStale) {
		t.Fatal("prompt staleness check")
	}
	if err := ApplySelfTuneRollback(context.Background(), &v, tuneJournal, p, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	j := journalOf(t, v)
	if j.Records[0].RolledBackBy != "st-2" || j.Records[1].Caller != "approved card" {
		t.Fatalf("prompt rollback journal = %+v", j.Records)
	}
	if !strings.Contains(p.Done(), "Rolled back st-1") || p.Digest() == "" || p.CardText("en") == "" {
		t.Fatal("rollback texts")
	}
}

func TestSelfTuneJournalKeepsTheNewestEntries(t *testing.T) {
	ctx := tuneCtx()
	var v tuneDoc
	for i := 1; i <= selfTuneKeep+5; i++ {
		n := i
		mutate(t, ctx, &v, func(v *tuneDoc) { v.SupervisionBatchMinutes = &n })
	}
	j := journalOf(t, v)
	if len(j.Records) != selfTuneKeep || j.Records[0].ID != "st-6" || j.Records[len(j.Records)-1].ID != fmt.Sprintf("st-%d", selfTuneKeep+5) {
		t.Fatalf("kept %d entries from %s", len(j.Records), j.Records[0].ID)
	}
	out, err := FormatSelfTuneJournal(v.SelfTune)
	if err != nil || strings.Count(out, "\n- st-") != selfTuneShown || !strings.Contains(out, "st-55 ") || !strings.Contains(out, "54 → 55") {
		t.Fatalf("journal view:\n%s", out)
	}
	if _, err := PlanSelfTuneRollback(v.SelfTune, json.RawMessage(`"st-1"`)); err == nil {
		t.Fatal("an entry that fell off cannot be rolled back")
	}
	empty, err := FormatSelfTuneJournal(nil)
	if err != nil || !strings.Contains(empty, "empty") || !strings.Contains(empty, "direction.<id>.prompt") {
		t.Fatalf("empty view = %q %v", empty, err)
	}
}

func TestLineDiff(t *testing.T) {
	for _, tc := range []struct{ before, after, want string }{
		{"a\nb\nc", "a\nc", "- b\n"},
		{"a\nc", "a\nb\nc", "+ b\n"},
		{"", "x", "+ x\n"},
		{"x\n", "", "- x\n"},
		{"same", "same", ""},
	} {
		if got := LineDiff(tc.before, tc.after); got != tc.want {
			t.Errorf("LineDiff(%q, %q) = %q, want %q", tc.before, tc.after, got, tc.want)
		}
	}
	long := strings.Repeat("line\n", lineDiffMost+1)
	if got := LineDiff(long, long+"tail"); !strings.HasPrefix(got, "- ") || !strings.Contains(got, "tail") {
		t.Errorf("long diff falls back to the excerpt: %q", got)
	}
}

func TestSetTaggedFieldRefusesUnknownField(t *testing.T) {
	var v tuneDoc
	if err := setTaggedField(&v, "no_such_field", json.RawMessage(`1`)); err == nil {
		t.Fatal("unknown field must fail")
	}
	n := 3
	if err := setTaggedField(&v, "supervision_batch_minutes", json.RawMessage(`3`)); err != nil || v.SupervisionBatchMinutes == nil || *v.SupervisionBatchMinutes != n {
		t.Fatalf("set = %v %v", err, v.SupervisionBatchMinutes)
	}
}
