//go:build !assistant_shard || assistant_task

package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

func agyPoolFullErr() error {
	return &rpc.Error{Code: proto.CodeAgyPoolFull, Message: "pool full",
		Data: json.RawMessage(`{"delivered":"none","retryable":true,"limit":2,"resident":2}`)}
}

func TestRuntimeBusyStartClassifies(t *testing.T) {
	coded := func(code, data string) error {
		e := &rpc.Error{Code: code, Message: "x"}
		if data != "" {
			e.Data = json.RawMessage(data)
		}
		return fmt.Errorf("session.start: %w", e)
	}
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"pool full", coded(proto.CodeAgyPoolFull, `{"delivered":"none","retryable":true}`), true},
		{"pool full without data", coded(proto.CodeAgyPoolFull, ""), true},
		{"upgrading", coded(proto.CodeAgyUpgrading, `{"delivered":"none","retryable":true}`), true},
		{"cold start", coded(proto.CodeAgyColdStartTimeout, `{"delivered":"none","retryable":true}`), true},
		{"other runtime, retryable and not delivered", coded("runtime_busy", `{"delivered":"none","retryable":true}`), true},
		{"other runtime, retryable but delivery unknown", coded("runtime_busy", `{"delivered":"unknown","retryable":true}`), false},
		{"other runtime, not retryable", coded("runtime_busy", `{"delivered":"none","retryable":false}`), false},
		{"other runtime, no flags", coded("runtime_busy", ""), false},
		{"pool full that says it was delivered", coded(proto.CodeAgyPoolFull, `{"delivered":"yes","retryable":true}`), false},
		{"pool full that says not retryable", coded(proto.CodeAgyPoolFull, `{"delivered":"none","retryable":false}`), false},
		{"cancelled", coded("cancelled", `{"delivered":"none","retryable":true}`), false},
		{"incompatible", coded(proto.CodeAgyIncompatible, `{"delivered":"none"}`), false},
		{"uncoded", errors.New("agy_pool_full"), false},
		{"nil", nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := runtimeBusyStart(tc.err); got != tc.want {
				t.Fatalf("runtimeBusyStart(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

// A start the Antigravity pool refuses as full parks the task: it stays open, gets no receipt and its supervisor is
// not woken; the card reads as waiting with the busy reason.
func TestRuntimeBusyRefusalQueuesInsteadOfFailing(t *testing.T) {
	s, f, d := admissionHub(t)
	busyHealthy(d)
	f.mu.Lock()
	f.failStart = agyPoolFullErr()
	f.mu.Unlock()
	p, todo := queuedStart(t, s, "busy")

	q := p.Tasks[0].Queue
	if q == nil || q.Key != runtimeBusyQueueKey || q.Attempt != 1 || q.QueuedAt.IsZero() || !q.NextAt.After(q.QueuedAt) {
		t.Fatalf("the busy refusal must be queued: %+v", q)
	}
	if p.Tasks[0].Error != "" || p.Tasks[0].ErrorCode != "" {
		t.Fatalf("a queued task must carry no start error: %q %q", p.Tasks[0].Error, p.Tasks[0].ErrorCode)
	}
	if todo.DoneAt != nil || todo.StartError != "" {
		t.Fatalf("a queued task must stay open, got done=%v error=%q", todo.DoneAt, todo.StartError)
	}
	if strings.Contains(feedKinds(s, "conv1"), feedReceipt) {
		t.Fatalf("a queued task must get no receipt: %s", feedKinds(s, "conv1"))
	}
	if failedSignalled(s, todo.ID) {
		t.Fatalf("a queued task must not wake its supervisor as failed: %v", pendingKinds(s, todo.ID))
	}
	if !s.stuckStartQueued(context.Background(), todoNow(s, todo.ID)) {
		t.Fatal("the stuck watch must see the task as waiting for its start, not stuck")
	}
	card := queuedCard(t, s, p.ID)
	if card.State != "waiting" {
		t.Fatalf("card = %q (%s), want waiting", card.State, card.Reason)
	}
	why := i18n.T(s.lang(context.Background()), "assistant-tasks.runtime_busy_pool_full", i18n.Args{"machine": "busy"})
	if !strings.Contains(card.Reason, why) || !strings.Contains(q.Reason, "1h0m0s") {
		t.Fatalf("card reason = %q / queue reason = %q, want the pool-full words and the one-hour limit", card.Reason, q.Reason)
	}
}

// Once the pool has room, the next due sweep starts the task again and the queue record goes away.
func TestRuntimeBusyQueueStartsWhenRoomFrees(t *testing.T) {
	s, f, d := admissionHub(t)
	busyHealthy(d)
	f.mu.Lock()
	f.failStart = agyPoolFullErr()
	f.mu.Unlock()
	p, todo := queuedStart(t, s, "busy")
	if p.Tasks[0].Queue == nil {
		t.Fatal("precondition: the task is queued")
	}

	s.sweepAdmissionQueue(context.Background()) // not due yet: nothing starts
	if got := taskStartMachines(f); len(got) != 1 {
		t.Fatalf("a sweep before NextAt must not start again: %v", got)
	}

	f.mu.Lock()
	f.failStart = nil
	f.mu.Unlock()
	if err := s.patchPlanTask(context.Background(), p.ID, 0, func(pt *PlanTask) { pt.Queue.NextAt = time.Now().Add(-time.Second) }); err != nil {
		t.Fatal(err)
	}
	s.sweepAdmissionQueue(context.Background())
	queueSettle(t, s)
	if got := taskStartMachines(f); len(got) != 2 {
		t.Fatalf("the due retry must reach the node once more: %v", got)
	}
	if q := loadedQueue(t, s, p.ID); q != nil {
		t.Fatalf("the queue record must clear once the retry links: %+v", q)
	}
	got := todoNow(s, todo.ID)
	if got.DoneAt != nil || got.StartError != "" || len(activeTodoAgents(got)) != 1 {
		t.Fatalf("the retried task must be running: %+v", got)
	}
	if strings.Contains(feedKinds(s, "conv1"), feedReceipt) {
		t.Fatalf("a successful retry must leave no receipt: %s", feedKinds(s, "conv1"))
	}
}

// A busy pool is not held to the admission queue's ten attempts and thirty minutes: the task keeps waiting, its
// stretch counted from the first refusal, until the busy-runtime budget runs out.
func TestRuntimeBusyQueueOutlastsAdmissionBounds(t *testing.T) {
	s, f, d := admissionHub(t)
	busyHealthy(d)
	f.mu.Lock()
	f.failStart = agyPoolFullErr()
	f.mu.Unlock()
	p, todo := queuedStart(t, s, "busy")
	queuedAt := time.Now().UTC().Add(-admissionQueueMaxWait - 10*time.Minute).Truncate(time.Microsecond)
	if err := s.patchPlanTask(context.Background(), p.ID, 0, func(pt *PlanTask) {
		pt.Queue.Attempt = admissionQueueMaxAttempts + 3
		pt.Queue.QueuedAt = queuedAt
		pt.Queue.NextAt = time.Now().Add(-time.Second)
	}); err != nil {
		t.Fatal(err)
	}
	s.sweepAdmissionQueue(context.Background())
	queueSettle(t, s)
	if got := taskStartMachines(f); len(got) != 2 {
		t.Fatalf("the due retry must reach the node again: %v", got)
	}
	q := loadedQueue(t, s, p.ID)
	if q == nil || q.Key != runtimeBusyQueueKey || q.Claimed || q.Attempt != admissionQueueMaxAttempts+4 || !q.QueuedAt.Equal(queuedAt) {
		t.Fatalf("a refused retry must queue again on the same stretch: %+v", q)
	}
	if got := todoNow(s, todo.ID); got.DoneAt != nil || got.StartError != "" {
		t.Fatalf("the task must still wait: %+v", got)
	}
	if failedSignalled(s, todo.ID) || strings.Contains(feedKinds(s, "conv1"), feedReceipt) {
		t.Fatal("nobody hears of a failure while the task still waits")
	}
}

// Past runtime_busy_max_wait_minutes the start fails for good, once, with the ordinary receipt and supervisor signal.
func TestRuntimeBusyQueueFailsAfterConfiguredMaxWait(t *testing.T) {
	s, f, d := admissionHub(t)
	busyHealthy(d)
	limit := 5
	on := true
	s.admission.mu.Lock()
	s.admission.cached = &AdmissionSettings{Enabled: &on, RuntimeBusyMaxWaitMinutes: &limit}
	s.admission.at = time.Now()
	s.admission.mu.Unlock()
	f.mu.Lock()
	f.failStart = agyPoolFullErr()
	f.mu.Unlock()
	p, todo := queuedStart(t, s, "busy")
	if q := p.Tasks[0].Queue; q == nil || !strings.Contains(q.Reason, "5m0s") {
		t.Fatalf("the reason must name the configured limit: %+v", q)
	}
	if err := s.patchPlanTask(context.Background(), p.ID, 0, func(pt *PlanTask) {
		pt.Queue.QueuedAt = time.Now().Add(-6 * time.Minute)
		pt.Queue.NextAt = time.Now().Add(-time.Second)
	}); err != nil {
		t.Fatal(err)
	}
	s.admission.mu.Lock()
	s.admission.at = time.Now()
	s.admission.mu.Unlock()
	s.sweepAdmissionQueue(context.Background())
	waitFor(t, "the over-budget task to fail", func() bool { return todoNow(s, todo.ID).StartError != "" })
	if got := taskStartMachines(f); len(got) != 1 {
		t.Fatalf("an over-budget wait must not start again: %v", got)
	}
	if reason := todoNow(s, todo.ID).StartError; !strings.Contains(reason, "5m0s") {
		t.Fatalf("the failure must name the configured limit: %q", reason)
	}
	if q := loadedQueue(t, s, p.ID); q != nil {
		t.Fatalf("the queue must clear on failure: %+v", q)
	}
	if strings.Count(feedKinds(s, "conv1"), feedReceipt) != 1 {
		t.Fatalf("one failure receipt: %s", feedKinds(s, "conv1"))
	}
	if !failedSignalled(s, todo.ID) {
		t.Fatalf("the supervisor hears of the failure once the wait is over: %v", pendingKinds(s, todo.ID))
	}
}

// A non-retryable coded refusal still fails at once, as before.
func TestRuntimeIncompatibleStillFailsAtOnce(t *testing.T) {
	s, f, d := admissionHub(t)
	busyHealthy(d)
	f.mu.Lock()
	f.failStart = &rpc.Error{Code: proto.CodeAgyIncompatible, Message: "incompatible", Data: json.RawMessage(`{"delivered":"none"}`)}
	f.mu.Unlock()
	p, todo := queuedStart(t, s, "busy")
	if p.Tasks[0].Queue != nil {
		t.Fatalf("an incompatible runtime must not queue: %+v", p.Tasks[0].Queue)
	}
	waitFor(t, "the task to fail", func() bool { return todoNow(s, todo.ID).StartError != "" })
}

func TestRuntimeBusyMaxWaitSetting(t *testing.T) {
	if got := runtimeBusyMaxWaitOf(AdmissionSettings{}); got != time.Hour {
		t.Fatalf("default = %s, want 1h", got)
	}
	n := 90
	if got := runtimeBusyMaxWaitOf(AdmissionSettings{RuntimeBusyMaxWaitMinutes: &n}); got != 90*time.Minute {
		t.Fatalf("configured = %s, want 1h30m", got)
	}
	zero := 0
	if err := (AdmissionSettings{RuntimeBusyMaxWaitMinutes: &zero}).validate(); err == nil ||
		!strings.Contains(err.Error(), "runtime_busy_max_wait_minutes") {
		t.Fatalf("validate(0) = %v, want a runtime_busy_max_wait_minutes error", err)
	}
	if err := (AdmissionSettings{RuntimeBusyMaxWaitMinutes: &n}).validate(); err != nil {
		t.Fatalf("validate(90) = %v", err)
	}
	card := admissionChangeCard(i18n.En, AdmissionSettings{}, AdmissionSettings{RuntimeBusyMaxWaitMinutes: &n}, "")
	if !strings.Contains(card, i18n.T(i18n.En, "assistant-settings_tool.admission_runtime_busy_wait")) || !strings.Contains(card, "90") {
		t.Fatalf("the approval card must show the changed wait: %q", card)
	}
}

// A task first parked on a busy runtime that the admission gate then refuses starts a new admission stretch, so the
// generic bounds never inherit the busy-runtime wait.
func TestAdmissionEntryAfterRuntimeBusyStartsNewStretch(t *testing.T) {
	now := time.Now().UTC()
	before := &TaskQueue{Key: runtimeBusyQueueKey, Attempt: 7, QueuedAt: now.Add(-40 * time.Minute)}
	q := admissionQueueEntry(now, "load", "assistant-tasks.admission_load", false, before)
	if q.Attempt != 1 || !q.QueuedAt.Equal(now) {
		t.Fatalf("admission entry after a busy wait = %+v, want a new stretch", q)
	}
	busy := runtimeBusyQueueEntry(now, "busy", false, before)
	if busy.Attempt != 8 || !busy.QueuedAt.Equal(before.QueuedAt) {
		t.Fatalf("busy entry after a busy wait = %+v, want the same stretch", busy)
	}
	fresh := runtimeBusyQueueEntry(now, "busy", true, &TaskQueue{Key: "assistant-tasks.admission_load", Attempt: 4, QueuedAt: now.Add(-time.Hour)})
	if fresh.Attempt != 1 || !fresh.QueuedAt.Equal(now) || !fresh.Retry {
		t.Fatalf("busy entry after another wait = %+v, want a new stretch", fresh)
	}
}
