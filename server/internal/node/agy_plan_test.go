package node

import (
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestRuntimePlanSanitizationAndForwarding(t *testing.T) {
	loc := time.FixedZone("UTC+8", 8*3600)
	at := time.Date(2026, 12, 1, 22, 30, 0, 0, loc)
	longTitle := strings.Repeat("🚀", 125) + "\nsecond line"

	h := &runtimeConn{hello: runtimeHello{Runtime: agyRuntimeID, Agent: agyAgent, Name: "Antigravity"}}
	rows := normalizeRuntimeSessions(h, []proto.Session{
		{
			SessionID: "agy-valid",
			Status:    proto.StatusWorking,
			Cwd:       "/tmp/work",
			Plan:      &proto.PlanInfo{Done: 2, Total: 5, Current: "  Run tests \r\nignored", At: at},
		},
		{
			SessionID: "agy-empty",
			Status:    proto.StatusWorking,
			Cwd:       "/tmp/work",
			Plan:      &proto.PlanInfo{Done: 0, Total: 0, Current: "bad", At: at},
		},
		{
			SessionID: "agy-clamped",
			Status:    proto.StatusWorking,
			Cwd:       "/tmp/work",
			Plan:      &proto.PlanInfo{Done: 9, Total: 3, Current: longTitle, At: at},
		},
		{
			SessionID: "agy-negative",
			Status:    proto.StatusWorking,
			Cwd:       "/tmp/work",
			Plan:      &proto.PlanInfo{Done: -2, Total: 4, Current: "", At: at},
		},
	})

	byID := map[string]proto.Session{}
	for _, s := range rows {
		byID[s.SessionID] = s
	}

	valid := byID["agy-valid"].Plan
	if valid == nil || valid.Done != 2 || valid.Total != 5 || valid.Current != "Run tests" || !valid.At.Equal(at.UTC()) || valid.At.Location() != time.UTC {
		t.Fatalf("valid runtime plan = %+v", valid)
	}
	if byID["agy-empty"].Plan != nil {
		t.Fatalf("empty runtime plan should be dropped: %+v", byID["agy-empty"].Plan)
	}
	clamped := byID["agy-clamped"].Plan
	if clamped == nil || clamped.Done != 3 || clamped.Total != 3 {
		t.Fatalf("clamped runtime plan counts = %+v", clamped)
	}
	if r := []rune(clamped.Current); len(r) != 120 || r[len(r)-1] != '…' || strings.ContainsAny(clamped.Current, "\r\n") {
		t.Fatalf("clamped runtime plan current (%d runes) = %q", len(r), clamped.Current)
	}
	neg := byID["agy-negative"].Plan
	if neg == nil || neg.Done != 0 || neg.Total != 4 || neg.Current != "" {
		t.Fatalf("negative done runtime plan = %+v", neg)
	}
}

func TestRuntimeSessionsEventForwardsPlan(t *testing.T) {
	n, _ := runtimeNode(t)
	h := dialRuntime(t, n, map[string]any{"runtime": agyRuntimeID, "agent": agyAgent, "name": "Antigravity"})
	at := time.Date(2026, 12, 1, 14, 35, 36, 0, time.UTC)

	_ = h.peer.Notify("runtime.sessions", map[string]any{
		"sessions": []map[string]any{{
			"session_id": "agy-plan-1",
			"cwd":        "/tmp/work",
			"status":     "working",
			"plan": map[string]any{
				"done":    1,
				"total":   4,
				"current": "Implement update_steps mapping",
				"at":      at.Format(time.RFC3339),
			},
		}},
	})
	waitFor(t, "runtime session with plan listed", func() bool {
		s, ok := listed(t, n)["agy-plan-1"]
		return ok && s.Plan != nil && s.Plan.Done == 1 && s.Plan.Total == 4
	})
	got := listed(t, n)["agy-plan-1"].Plan
	if got == nil || got.Done != 1 || got.Total != 4 || got.Current != "Implement update_steps mapping" || !got.At.Equal(at) {
		t.Fatalf("forwarded runtime Session.plan = %+v", got)
	}
}

func TestAgyPaneListMergesRuntimeRowPlan(t *testing.T) {
	n, f, home := herdrNode(t)
	t.Setenv("ANTIGRAVITY_CLI_CONFIG_DIR", "")
	a := agyTestAgent(agyTestPane, home, agyTestID)
	a["agent_status"] = proto.StatusWorking
	seedAgents(t, n, f, a)

	n.runtimes = newRuntimeRegistry()
	h := n.runtimes.add(nil)
	h.ready, h.hello.Runtime, h.hello.Agent = true, agyRuntimeID, agyAgent

	at := time.Date(2026, 12, 1, 14, 40, 0, 0, time.UTC)
	companionPlan := &proto.PlanInfo{Done: 2, Total: 5, Current: "Verify gate checks", At: at}
	row := proto.Session{
		SessionID: agyAgent + "-" + agyTestID,
		Status:    proto.StatusWorking,
		Cwd:       home,
		Plan:      companionPlan,
	}
	n.runtimes.setSessions(h, normalizeRuntimeSessions(h, []proto.Session{row}))

	var found *proto.Session
	for _, s := range listSessions(t, n) {
		if s.SessionID == agyTestRow {
			cp := s
			found = &cp
			break
		}
	}
	if found == nil || found.Plan == nil {
		t.Fatalf("merged AGY pane row missing Plan: %+v", found)
	}
	if found.Plan.Done != 2 || found.Plan.Total != 5 || found.Plan.Current != "Verify gate checks" || !found.Plan.At.Equal(at) {
		t.Fatalf("merged AGY pane Plan = %+v, want %+v", found.Plan, companionPlan)
	}
	// Mutating the returned copy must not alias the runtime row's stored PlanInfo.
	found.Plan.Done = 99
	stored, _, ok := n.runtimes.agyPaneRuntimeRow(agyAgent + "-" + agyTestID)
	if !ok || stored.Plan == nil || stored.Plan.Done != 2 {
		t.Fatalf("runtime row Plan was aliased/mutated: %+v", stored.Plan)
	}
}
