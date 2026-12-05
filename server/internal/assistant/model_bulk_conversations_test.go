//go:build !assistant_shard || assistant_conversation

package assistant

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// A bulk model switch carries the main conversation and the resident directions' supervisors through the same
// conversation switch batches as a switch someone asks for by name: planned read-only, switched with each
// conversation's outcome, restored by batch. Task Agents and one-off conversations are never part of it.
func TestBulkConversationsSwitchMainAndSupervisorsAndRestore(t *testing.T) {
	r := newConversationSwitchTestRig(t)
	ctx := context.Background()
	setSettings(t, r.s, func(cfg *Settings) { cfg.Main = "fresh-chat"; cfg.Leaders = []string{"busy-chat"} })
	r.f.mu.Lock()
	r.f.known["agent-at-work"] = true
	r.f.sessions["server"] = append(r.f.sessions["server"],
		proto.Session{SessionID: "agent-at-work", MachineID: "server", PaneID: "%7", Agent: "claude", Launcher: "sub", Status: proto.StatusWorking, State: proto.StateWorking, Rev: 100},
		proto.Session{SessionID: "one-off-chat", MachineID: "server", Assistant: true, Agent: "claude", Launcher: "sub", Status: proto.StatusIdle, State: proto.StateIdle, Rev: 100},
	)
	r.f.mu.Unlock()
	h := modelBulkHost{r.s}
	target := assistantwire.ModelBulkConversationTarget{Launcher: "fallback", Model: "new-model", Effort: "low"}

	// The plan lists only the main conversation and the supervisor, and starts nothing.
	plan, agents, err := h.PlanBulkConversations(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	if agents != 1 {
		t.Fatalf("active Agents = %d, want 1", agents)
	}
	byID := map[string]assistantwire.ModelBulkConversationChange{}
	for _, c := range plan {
		byID[string(c.SessionID)] = c
	}
	if len(plan) != 2 || byID["fresh-chat"].Role != assistantwire.ModelBulkConversationMain || byID["busy-chat"].Role != assistantwire.ModelBulkConversationSupervisor {
		t.Fatalf("plan = %+v, want the main conversation and the supervisor only", plan)
	}
	main := byID["fresh-chat"]
	if main.Outcome != assistantwire.ModelBulkConversationReady || !main.LauncherChange || main.Level == "" ||
		main.Before.Model != "old-model" || main.After.Model != "new-model" || main.After.Provider != "launcher.fallback" {
		t.Fatalf("main plan = %+v", main)
	}
	if busy := byID["busy-chat"]; busy.Outcome != assistantwire.ModelBulkConversationQueued {
		t.Fatalf("supervisor mid-turn = %+v, want queued (a running turn is never interrupted)", busy)
	}
	if calls := conversationSwitchTestUnexpectedPreviewCalls(r); len(calls) != 0 {
		t.Fatalf("the plan reached a node: %+v", calls)
	}

	// With no target the plan lists the conversations as they run.
	now, _, err := h.PlanBulkConversations(ctx, assistantwire.ModelBulkConversationTarget{})
	if err != nil || len(now) != 2 || now[0].Outcome != assistantwire.ModelBulkConversationUnchanged || now[0].Before.Model == "" {
		t.Fatalf("zero-target plan = %+v %v", now, err)
	}

	// Switching names only conversations it carries: a one-off conversation named alongside is ignored.
	report, err := h.SwitchBulkConversations(ctx, target, []assistantwire.ModelBulkConversationRef{
		{MachineID: "server", SessionID: "fresh-chat"}, {MachineID: "server", SessionID: "busy-chat"}, {MachineID: "server", SessionID: "one-off-chat"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if report.BatchID == "" || len(report.Conversations) != 2 {
		t.Fatalf("switch report = %+v", report)
	}
	for _, c := range report.Conversations {
		if c.SessionID == "one-off-chat" {
			t.Fatalf("a one-off conversation was switched: %+v", report)
		}
	}
	conversationSwitchTestDrive(t, r.s, string(report.BatchID), map[string]string{"fresh-chat": "switched", "busy-chat": "queued"})
	r.setTurn(proto.StatusIdle)
	conversationSwitchTestDrive(t, r.s, string(report.BatchID), map[string]string{"fresh-chat": "switched", "busy-chat": "switched"})
	status, err := h.BulkConversationBatch(ctx, report.BatchID)
	if err != nil || !status.Settled {
		t.Fatalf("batch status = %+v %v", status, err)
	}
	for _, c := range status.Conversations {
		if c.Outcome != assistantwire.ModelBulkConversationSwitched || c.Role == "" || c.Title == "" {
			t.Fatalf("settled conversation = %+v, want switched with its role and title", c)
		}
	}
	conversationSwitchTestNoSyntheticMessage(t, r)

	// The rollback point the same bulk switch made names the batch; the rollback view says so.
	r.s.models.mu.Lock()
	state, err := r.s.readModelProfileState(ctx)
	if err == nil {
		state.pushRollback(modelProfileImage{At: time.Now().UTC(), Purposes: map[string]ModelBinding{purposeMain: {}}})
		err = r.s.putModelProfileSettings(ctx, map[string]any{modelProfileStateKey: state})
	}
	r.s.models.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	rollback := assistantwire.ModelRollbackID(state.Previous.ID)
	if err := h.LinkRollbackConversations(ctx, rollback, report.BatchID); err != nil {
		t.Fatal(err)
	}
	if err := h.LinkRollbackConversations(ctx, "no-such-point", report.BatchID); err != nil {
		t.Fatalf("a point already rolled away: %v", err)
	}
	view, err := r.s.modelProfilesView(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if view.Rollback == nil || !slices.Equal(view.Rollback.ConversationBatches, []string{string(report.BatchID)}) {
		t.Fatalf("rollback view = %+v, want it to name batch %s", view.Rollback, report.BatchID)
	}

	// Restoring the batch switches both back to what they ran before.
	restoring, err := h.RestoreBulkConversations(ctx, report.BatchID)
	if err != nil {
		t.Fatal(err)
	}
	if restoring.BatchID == "" || restoring.RestoreOf != report.BatchID {
		t.Fatalf("restore report = %+v", restoring)
	}
	restored := conversationSwitchTestDrive(t, r.s, string(restoring.BatchID), map[string]string{"fresh-chat": "switched", "busy-chat": "switched"})
	if item := conversationSwitchTestItemFor(t, restored, "fresh-chat"); item.Target.Launcher != "sub" || item.Target.Model != "old-model" {
		t.Fatalf("restored main conversation target = %+v, want its settings before the switch", item.Target)
	}
	if _, err := h.RestoreBulkConversations(ctx, "missing-batch"); h.ConversationBatchStatus(err) != 404 {
		t.Fatalf("restoring a missing batch: %v", err)
	}
	conversationSwitchTestNoSyntheticMessage(t, r)
}
