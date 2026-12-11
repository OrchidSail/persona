//go:build !assistant_shard || assistant_todo

package assistant

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

// autonomousLeader puts the service on the autonomous tier with conv1 (the test supervisor) as the main conversation.
func autonomousLeader(t *testing.T, s *Service) {
	t.Helper()
	setSettings(t, s, func(v *Settings) { v.OrchestrationPolicy = orchestrationAutonomous; v.Main = "conv1" })
}

func wantUntilOf(a map[string]any) time.Time {
	at, _ := time.Parse(time.RFC3339Nano, a["until"].(string))
	return at
}

func parkArgsUntil(d time.Duration, reason string) map[string]any {
	a := internalParkArgs()
	a["until"] = time.Now().UTC().Add(d).Format(time.RFC3339Nano)
	if reason != "" {
		a["reason"] = reason
	}
	return a
}

func TestParkDelayAutonomousParksWithoutCard(t *testing.T) {
	s, _, todo := newSupervisedServiceOn(t, taskRecoveryDatabase(t))
	autonomousLeader(t, s)
	a := parkArgsUntil(12*time.Hour, "")
	out, err := reviewErr(s, todo.ID, a)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "was NOT parked") || !strings.Contains(out, "without asking the owner") {
		t.Fatalf("autonomous internal delay did not park directly: %q", out)
	}
	if ask := askOf(s, todo.ID); ask != nil {
		t.Fatalf("autonomous internal delay raised a card: %+v", ask)
	}
	if due, ok := todo.dueBy(time.UTC); !ok || !due.Before(wantUntilOf(a)) {
		t.Fatalf("fixture: want the estimated deadline (%v) before the wake time, so passing it is covered", due)
	}
	cur := todoNow(s, todo.ID)
	p := cur.Supervision.parking()
	if cur.Supervision.State != reviewParked || p == nil || p.ParkDelay != nil {
		t.Fatalf("not parked: state=%q parking=%+v", cur.Supervision.State, p)
	}
	wantUntil, _ := time.Parse(time.RFC3339Nano, a["until"].(string))
	if !p.Until.Equal(wantUntil) || p.Reason != a["reason"] || p.Evidence == nil || p.Evidence.NextActor != nextActorInternal {
		t.Fatalf("park lost its reason or wake time: %+v", p)
	}
	if p.Evidence.Wake != "The supervisor chooses to continue the remaining deployment batch" {
		t.Fatalf("supervisor's own wake condition was rewritten: %q", p.Evidence.Wake)
	}
	// The progress page reads supervision.parked from the list projection: reason and wake time are there.
	raw, err := json.Marshal(listSupervision(cur.Supervision))
	if err != nil {
		t.Fatal(err)
	}
	var wire struct {
		State  string `json:"state"`
		Parked *struct {
			Reason    string    `json:"reason"`
			Until     time.Time `json:"until"`
			WaitingOn string    `json:"waiting_on"`
		} `json:"parked"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatal(err)
	}
	if wire.State != reviewParked || wire.Parked == nil || wire.Parked.Reason != a["reason"] ||
		!wire.Parked.Until.Equal(wantUntil) || wire.Parked.WaitingOn != parkDate {
		t.Fatalf("progress view does not show reason and wake time: %s", raw)
	}
}

func TestParkDelayAutonomousFilledWakeIsReworded(t *testing.T) {
	s, _, todo := newSupervisedServiceOn(t, taskRecoveryDatabase(t))
	autonomousLeader(t, s)
	a := parkArgsUntil(6*time.Hour, "")
	delete(a["evidence"].(map[string]any), "wake")
	if _, err := reviewErr(s, todo.ID, a); err != nil {
		t.Fatal(err)
	}
	p := todoNow(s, todo.ID).Supervision.parking()
	if p == nil || p.Evidence == nil || p.Evidence.Wake != autonomousParkDelayWake {
		t.Fatalf("filled-in consent wake kept on a park without consent: %+v", p)
	}
}

func TestParkDelayAutonomousStillAsks(t *testing.T) {
	cases := map[string]func(t *testing.T, s *Service, todo Todo) map[string]any{
		"past the task's due time": func(t *testing.T, s *Service, todo Todo) map[string]any {
			due := time.Now().UTC().Add(3 * time.Hour).Format(time.RFC3339)
			raw, _ := json.Marshal(map[string]any{"id": todo.ID, "due": due})
			if _, err := s.toolTodoUpdate(context.Background(), "server", "conv1", raw); err != nil {
				t.Fatal(err)
			}
			if _, ok := todoNow(s, todo.ID).dueBy(time.UTC); !ok {
				t.Fatal("due time was not recorded")
			}
			return parkArgsUntil(12*time.Hour, "")
		},
		"too far ahead": func(*testing.T, *Service, Todo) map[string]any {
			return parkArgsUntil(autonomousParkDelayMax+time.Hour, "")
		},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			s, _, todo := newSupervisedServiceOn(t, taskRecoveryDatabase(t))
			autonomousLeader(t, s)
			out, err := reviewErr(s, todo.ID, setup(t, s, todo))
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(out, "was NOT parked") {
				t.Fatalf("expected the consent card: %q", out)
			}
			parkDelayAsk(t, s, todo.ID)
		})
	}
}

// A conversation that is not the main conversation, the background supervisor or a direction leader keeps the card
// under autonomous, and every supervisor keeps it under guided.
func TestParkDelayAutonomousOnlyForTrustedSupervisors(t *testing.T) {
	s, _, todo := newSupervisedServiceOn(t, taskRecoveryDatabase(t))
	autonomousLeader(t, s)
	ctx := context.Background()
	now := time.Now()
	p := Parked{Reason: "our next step can wait", WaitingOn: parkDate, Until: now.Add(time.Hour)}
	cur := todoNow(s, todo.ID)
	if !s.autonomousParkDelayAllowed(ctx, "conv1", cur, p, now) {
		t.Fatal("the main conversation's own postponement should park directly")
	}
	if s.autonomousParkDelayAllowed(ctx, "conv-side", cur, p, now) {
		t.Fatal("an untrusted conversation's postponement must ask the owner")
	}
	setSettings(t, s, func(v *Settings) { v.OrchestrationPolicy = orchestrationGuided })
	if s.autonomousParkDelayAllowed(ctx, "conv1", cur, p, now) {
		t.Fatal("guided must keep the consent card")
	}
}

func TestParkDelayAutonomousChainAsksOnThird(t *testing.T) {
	s, _, todo := newSupervisedServiceOn(t, taskRecoveryDatabase(t))
	autonomousLeader(t, s)
	reasons := []string{
		"Our deployment queue is done for tonight; our next step can wait until morning",
		"The low-traffic window moved; our next step can wait until the new window",
		"Still outside the maintenance window; our next step can wait until it opens",
	}
	for i, reason := range reasons[:autonomousParkDelayMaxChain] {
		out, err := reviewErr(s, todo.ID, parkArgsUntil(time.Duration(6+i)*time.Hour, reason))
		if err != nil || strings.Contains(out, "was NOT parked") {
			t.Fatalf("postponement %d: out=%q err=%v", i+1, out, err)
		}
	}
	if askOf(s, todo.ID) != nil {
		t.Fatal("silent postponements raised a card")
	}
	out, err := reviewErr(s, todo.ID, parkArgsUntil(8*time.Hour, reasons[autonomousParkDelayMaxChain]))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "was NOT parked") {
		t.Fatalf("postponement past the chain limit did not ask: %q", out)
	}
	parkDelayAsk(t, s, todo.ID)
}

func TestParkDelayWithinAutonomyDueDate(t *testing.T) {
	loc := time.FixedZone("UTC+8", 8*3600)
	now := time.Date(2026, 12, 10, 20, 0, 0, 0, loc)
	p := Parked{Reason: "our next step can wait", WaitingOn: parkDate, Until: time.Date(2026, 12, 11, 4, 0, 0, 0, loc)}
	if !parkDelayWithinAutonomy(Todo{}, false, p, now, loc) {
		t.Fatal("no due time: the postponement is within autonomy")
	}
	if !parkDelayWithinAutonomy(Todo{DueDate: "2026-12-11"}, false, p, now, loc) {
		t.Fatal("waking before the end of the due day is within autonomy")
	}
	if parkDelayWithinAutonomy(Todo{DueDate: "2026-12-10"}, false, p, now, loc) {
		t.Fatal("waking after the due day must ask")
	}
	due := time.Date(2026, 12, 11, 3, 0, 0, 0, loc)
	if parkDelayWithinAutonomy(Todo{DueAt: &due}, false, p, now, loc) {
		t.Fatal("waking after due_at must ask")
	}
	if !parkDelayWithinAutonomy(Todo{DueAt: &due}, true, p, now, loc) {
		t.Fatal("the hub's estimated deadline is not a commitment")
	}
}

// TestParkDelayGuidedUnchanged pins the guided tier to the consent card exactly as before the autonomous rule:
// the tool answer, the card and the kept park are byte for byte what they were, even for a trusted supervisor.
func TestParkDelayGuidedUnchanged(t *testing.T) {
	s, _, todo := newSupervisedServiceOn(t, taskRecoveryDatabase(t))
	setSettings(t, s, func(v *Settings) { v.OrchestrationPolicy = orchestrationGuided; v.Main = "conv1" })
	a := parkArgsUntil(12*time.Hour, "")
	delete(a["evidence"].(map[string]any), "wake")
	out, err := reviewErr(s, todo.ID, a)
	if err != nil {
		t.Fatal(err)
	}
	until, _ := time.Parse(time.RFC3339Nano, a["until"].(string))
	want := fmt.Sprintf("Task %s: the requested internal postponement until %s was NOT parked. The owner was asked whether to "+
		"postpone it, with options to agree or do it now. Only explicit agreement parks it; no answer and no deadline never "+
		"count as consent. Any other answer returns the task to you immediately. Do not park it again while this card is open.",
		todo.ID, until.In(s.location(context.Background())).Format(toolTimeLayout))
	if out != want {
		t.Fatalf("guided answer changed:\n got %q\nwant %q", out, want)
	}
	ask := parkDelayAsk(t, s, todo.ID)
	cur := todoNow(s, todo.ID)
	r := cur.Supervision.Reviews[len(cur.Supervision.Reviews)-1]
	if cur.Supervision.State != reviewNeedsUser || r.ParkDelay == nil || r.ParkDelay.Evidence == nil ||
		r.ParkDelay.Evidence.Wake != "The owner decides whether to postpone; after consent, the recorded time arrives" {
		t.Fatalf("guided consent review changed: %+v", r.ParkDelay)
	}
	loc := s.location(context.Background())
	want2 := parkDelayDecisionForLang(s.botLang(context.Background()), Parked{Reason: a["reason"].(string), Until: until}, committedDue(cur, nil, loc), loc)
	if ask.Recommend != want2.Recommend || len(ask.Options) != len(want2.Options) {
		t.Fatalf("guided card changed: %+v", ask)
	}
	for i, o := range want2.Options {
		if ask.Options[i].Label != o.Label {
			t.Fatalf("guided option %d = %q, want %q", i, ask.Options[i].Label, o.Label)
		}
	}
}
