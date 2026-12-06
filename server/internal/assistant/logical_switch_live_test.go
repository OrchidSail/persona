//go:build !assistant_shard || assistant_fleet

package assistant

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// The node lists a native Claude Code conversation without an agent. Its first explicit switch adopts it as a
// Claude Code segment instead of refusing it as an unknown engine (live acceptance, 2026-11-21).
func TestLogicalSwitchAdoptsANativeClaudeRowWithoutAnAgent(t *testing.T) {
	s, f, d, _ := historyFixture(t, func(string, ...any) {})
	ctx := t.Context()
	f.known["fresh-chat"] = true
	f.setSessions("server", proto.Session{SessionID: "fresh-chat", Assistant: true, Rev: 100})
	f.answerNode("assistant.segment.check", func(string, json.RawMessage) (any, error) {
		return segmentTarget{Registered: true, Engine: "codex", SupervisionPolicy: true, Prepare: true}, nil
	})
	if _, err := s.beginLogicalSwitch(ctx, "server", "fresh-chat", logicalSwitchRequest{OperationID: "first", ExpectedEpoch: 1, MachineID: "server", Launcher: "codex"}); err != nil {
		t.Fatalf("native Claude Code source refused: %v", err)
	}
	c, err := d.LogicalConversation(ctx, "server", "fresh-chat")
	if err != nil || c == nil || len(c.Segments) != 1 || c.Segments[0].Engine != "claude" || c.Switch == nil || c.Switch.OperationID != "first" {
		t.Fatalf("adopted source: %+v %v", c, err)
	}
	// A runtime's row without an agent is still unknown: nothing is guessed for it.
	if got := sessionEngineAgent(proto.Session{SourceKind: proto.SourceRuntime}); got != "" {
		t.Fatalf("runtime without agent guessed as %q", got)
	}
	if got := sessionEngineAgent(proto.Session{Agent: "codex"}); got != "codex" {
		t.Fatalf("listed agent replaced: %q", got)
	}
}

// An adopted conversation's row is still read from the manager's fleet, not sent to a node as session.get (which
// no node knows): otherwise the conversation looks gone and its segments state and every later switch refuse it.
func TestLogicalAdoptedConversationRowIsReadFromTheFleet(t *testing.T) {
	s, _, st, _ := logicalPair(t, "codex")
	ctx := t.Context()
	raw := newFleetDevs()
	raw.add("server", "Computer")
	raw.setSessions("server", []proto.Session{
		{SessionID: "side-chat", Cwd: "/home/u/.persona/assistant", Assistant: true, Agent: "claude", Rev: 100},
		{SessionID: "target-chat", Cwd: "/home/u/.persona/assistant", Assistant: true, Agent: "codex", Rev: 100},
	})
	s.devs = &logicalDevices{Devices: raw, s: s}
	s.logicalChanged()
	row, ok := s.session(ctx, "server", "side-chat")
	if !ok || !row.Assistant || row.SessionID != "side-chat" {
		t.Fatalf("adopted conversation row: %+v %v", row, ok)
	}
	if calls := raw.callsTo("server", DeviceSessionGet); len(calls) != 0 {
		t.Fatalf("session.get reached the node: %s", calls)
	}
	if !s.keepsPickOn(ctx, "side-chat", "server") {
		t.Fatal("adopted conversation lost its pick (segments state refuses it)")
	}
	// Switched: the public root reads as its active segment, and the private segment stays hidden.
	activatePair(t, st)
	s.logicalChanged()
	row, ok = s.session(ctx, "server", "side-chat")
	if !ok || row.SessionID != "side-chat" || row.Agent != "codex" {
		t.Fatalf("switched conversation row: %+v %v", row, ok)
	}
	if !s.keepsPickOn(ctx, "side-chat", "server") {
		t.Fatal("switched conversation lost its pick (a switch back is refused)")
	}
	if _, ok := s.session(ctx, "server", "target-chat"); ok {
		t.Fatal("private segment readable as a session")
	}
	if calls := raw.callsTo("server", DeviceSessionGet); len(calls) != 0 {
		t.Fatalf("session.get reached the node: %s", calls)
	}
}

// A supervisor's switch prepares the target with the role's policy, as the first input will carry it: a Codex thread
// with no turn yet cannot be resumed, so a policy arriving only with that input restarted it under a new thread id.
func TestLogicalPreparationCarriesTheSupervisorPolicy(t *testing.T) {
	t.Run("queued input", func(t *testing.T) { logicalPreparationPolicy(t, false) })
	t.Run("direct node input", func(t *testing.T) { logicalPreparationPolicy(t, true) })
}

func logicalPreparationPolicy(t *testing.T, directFirst bool) {
	t.Helper()
	s, f, d, _ := logicalPair(t, "codex")
	ctx := t.Context()
	f.setSessions("server", proto.Session{SessionID: "side-chat", Assistant: true, Agent: "claude", Title: "Project notes", Rev: 100})
	setSettings(t, s, func(cfg *Settings) { cfg.Leaders = append(cfg.Leaders, "side-chat") })
	s.directionRolesChanged(ctx, nil, []string{"side-chat"})
	if err := d.ResolveConversationSwitch(ctx, "server", "side-chat", "operation", "rejected", ""); err != nil {
		t.Fatal(err)
	}
	request, _ := json.Marshal(logicalSwitchRequest{OperationID: "lead", ExpectedEpoch: 1, MachineID: "server", Launcher: "codex"})
	if err := d.BeginConversationSwitch(ctx, "server", "side-chat", db.ConversationSwitch{OperationID: "lead", ExpectedEpoch: 1, SourceSegment: "one", Request: request}); err != nil {
		t.Fatal(err)
	}
	if err := d.PutConversationHandoff(ctx, "server", "side-chat", "lead", json.RawMessage(`{"summary":"saved summary"}`)); err != nil {
		t.Fatal(err)
	}
	f.answerNode("assistant.segment.check", func(string, json.RawMessage) (any, error) {
		return segmentTarget{Registered: true, Engine: "codex", Prepare: true, SupervisionPolicy: true}, nil
	})
	var prepared map[string]any
	f.answerNode("assistant.segment.prepare", func(_ string, raw json.RawMessage) (any, error) {
		_ = json.Unmarshal(raw, &prepared)
		return map[string]any{"session_id": "lead-target", "prepared": true}, nil
	})
	want, err := s.supervisionInstructions(ctx, "server", "side-chat")
	if err != nil || want == "" {
		t.Fatalf("leader policy: %q %v", want, err)
	}
	c, _ := d.LogicalConversation(ctx, "server", "side-chat")
	if err := s.advanceLogicalConversation(ctx, d, c); err != nil {
		t.Fatal(err)
	}
	if prepared == nil {
		t.Fatal("no preparation")
	}
	if prepared["supervision_instructions"] != want {
		t.Fatalf("preparation policy: %v", prepared["supervision_instructions"])
	}
	if prepared["title"] != "Project notes" {
		t.Fatalf("preparation title: %v", prepared["title"])
	}
	for _, key := range []string{"text", "prompt", "images", "client_msg_id"} {
		if _, ok := prepared[key]; ok {
			t.Fatalf("preparation carried input %q", key)
		}
	}
	// A save between preparation and input must leave the prepared thread's first policy alone.
	f.setSessions("server", proto.Session{SessionID: "lead-target", Assistant: true, Agent: "codex", Rev: 100})
	if directFirst {
		accepted, err := d.AcceptIdleConversationSwitch(ctx, "server", "side-chat", "lead", 1)
		if err != nil || !accepted {
			t.Fatalf("accept idle switch: accepted=%v, %v", accepted, err)
		}
		s.logicalChanged()
	}
	change := make(chan directionSettingCall, 1)
	go func() {
		change <- callDirectionSetting(s, "main-chat", `{"action":"set","key":"assistant.leader_acceptance_prompt","value":"Verify the current artifacts against each criterion."}`)
	}()
	card, ok := awaitCard(s)
	if !ok {
		t.Fatal("the lead guidance change did not request approval")
	}
	answerDirectionSettingCard(t, s, card.ID, true)
	if result := waitDirectionSetting(t, change); result.isErr {
		t.Fatalf("saving the lead guidance failed: %s", result.text)
	}
	var policies []string
	f.answerNode(DeviceAssistantSend, func(_ string, raw json.RawMessage) (any, error) {
		var p struct {
			Policy    string `json:"supervision_instructions"`
			SessionID string `json:"session_id"`
		}
		if err := json.Unmarshal(raw, &p); err != nil || p.SessionID != "lead-target" {
			t.Fatalf("input did not reach the prepared target: %s (%v)", raw, err)
		}
		policies = append(policies, p.Policy)
		return map[string]string{"session_id": p.SessionID}, nil
	})
	for _, msg := range []string{"first", "second"} {
		p := map[string]string{"session_id": "side-chat", "text": msg, "client_msg_id": msg}
		inputCtx := ctx
		if directFirst && msg == "first" {
			delete(p, "client_msg_id")
			inputCtx = context.WithValue(ctx, logicalTransportKey{}, devicewire.NodeCall{MachineID: "server", Method: DeviceAssistantSend})
		}
		raw, _ := json.Marshal(p)
		if _, handled, err := s.logicalCall(inputCtx, "server", DeviceAssistantSend, raw); err != nil || !handled {
			t.Fatalf("%s input: handled=%v, %v", msg, handled, err)
		}
		c, err = d.LogicalConversation(ctx, "server", "side-chat")
		if err != nil {
			t.Fatal(err)
		}
		if err = s.drainLogicalInput(ctx, d, c); err != nil {
			t.Fatalf("drain %s input: %v", msg, err)
		}
	}
	if len(policies) != 2 {
		t.Fatalf("got %d sends, want 2", len(policies))
	}
	if policies[0] != want {
		t.Error("the first input did not use the prepared supervisor policy")
	}
	if !strings.Contains(policies[1], "Verify the current artifacts against each criterion.") {
		t.Error("the next input did not use the approved lead guidance")
	}
}

func TestLogicalHandoffIncludesToolOutcomesAndPreviousExecution(t *testing.T) {
	items := []proto.Item{
		{ID: "1", Seq: 1, Role: "user", Kind: proto.KindText, Text: "Create a test to-do"},
		{ID: "2", Seq: 2, Role: "assistant", Kind: proto.KindToolUse, ToolName: "todo_create", ToolInput: json.RawMessage(`{"title":"Switch check"}`)},
		{ID: "3", Seq: 3, Role: "user", Kind: proto.KindToolResult, ToolName: "todo_create", Text: `{"id":"todo_1234","status":"open"}`},
		{ID: "4", Seq: 4, Role: "assistant", Kind: proto.KindText, Text: "Created todo_1234.", Model: "model-alpha"},
	}

	var roles []string
	var texts []string
	for _, item := range items {
		turn, ok, partial := logicalHandoffTurn(item)
		if !ok || partial {
			t.Fatalf("unexpected handoff turn for %+v: ok=%v partial=%v", item, ok, partial)
		}
		roles = append(roles, turn.Role)
		texts = append(texts, turn.Text)
	}
	if strings.Join(roles, ",") != "user,tool_use,tool_result,assistant" {
		t.Fatalf("handoff turn roles = %v", roles)
	}
	if !strings.Contains(texts[1], "todo_create") || !strings.Contains(texts[2], "todo_1234") {
		t.Fatalf("tool evidence missing from handoff turns: %v", texts)
	}

	c := &db.LogicalConversation{MachineID: "server", SessionID: "side-chat", Epoch: 1}
	launcher, model := logicalHandoffExecution(proto.Session{MachineID: "server", SessionID: "side-chat", Launcher: "primary-launcher"}, c, items)
	if launcher != "primary-launcher" || model != "model-alpha" {
		t.Fatalf("execution = (%q, %q), want (primary-launcher, model-alpha)", launcher, model)
	}

	renderedZH := renderLogicalHandoff("zh-Hans", mainHandoff{FromLauncher: launcher, FromModel: model, Summary: "Created todo_1234."}, "Continue")
	if !strings.Contains(renderedZH, "此前运行环境：启动器 primary-launcher，模型 model-alpha。") {
		t.Fatalf("zh-Hans handoff missing previous execution: %s", renderedZH)
	}
	renderedEN := renderLogicalHandoff("en", mainHandoff{FromLauncher: launcher, FromModel: model, Summary: "Created todo_1234."}, "Continue")
	if !strings.Contains(renderedEN, "Previous execution: launcher primary-launcher, model model-alpha.") {
		t.Fatalf("en handoff missing previous execution: %s", renderedEN)
	}
	renderedJA := renderLogicalHandoff("ja", mainHandoff{FromLauncher: launcher, FromModel: model, Summary: "Created todo_1234."}, "Continue")
	if !strings.Contains(renderedJA, "直前の実行環境：ランチャー primary-launcher、モデル model-alpha。") {
		t.Fatalf("ja handoff missing previous execution: %s", renderedJA)
	}
}

// autoHandoffFixture: the defaults run Codex ("codex", model gpt-5) while the main conversation, a resident supervisor
// and an ordinary conversation run Claude Code. The node prepares each target as target-<n>; nodeSends collects what
// reaches the node as assistant.send.
type autoHandoffEnv struct {
	s        *Service
	f        *fakeHub
	d        *db.DB
	checks   int
	prepares int
	refuse   bool
	sends    []map[string]any
	rows     map[string]proto.Session
}

func newAutoHandoffEnv(t *testing.T) *autoHandoffEnv {
	t.Helper()
	s, f, d, _ := historyFixture(t, func(string, ...any) {})
	e := &autoHandoffEnv{s: s, f: f, d: d, rows: map[string]proto.Session{}}
	f.mu.Lock()
	f.known["plain-chat"] = true
	f.mu.Unlock()
	for _, id := range []string{"main-chat", "lead-chat", "plain-chat"} {
		e.rows[id] = proto.Session{SessionID: id, Assistant: true, Agent: "claude", Launcher: "claude", Rev: 100}
	}
	e.publishRows()
	for _, method := range []string{"assistant.segment.restore", "assistant.segment.retire"} {
		f.answerNode(method, func(string, json.RawMessage) (any, error) { return map[string]bool{"ok": true}, nil })
	}
	f.answerNode("assistant.segment.check", func(_ string, raw json.RawMessage) (any, error) {
		e.checks++
		var p struct {
			Launcher string `json:"launcher"`
		}
		_ = json.Unmarshal(raw, &p)
		return segmentTarget{Registered: true, Engine: p.Launcher, SupervisionPolicy: true, Prepare: true}, nil
	})
	f.answerNode("assistant.segment.prepare", func(string, json.RawMessage) (any, error) {
		if e.refuse {
			return nil, &rpc.Error{Code: "prepare_refused", Message: "no Codex here", Data: json.RawMessage(`{"delivered":"none"}`)}
		}
		e.prepares++
		return map[string]any{"session_id": "target-" + strconv.Itoa(e.prepares), "prepared": true}, nil
	})
	f.answerNode(DeviceAssistantSend, func(_ string, raw json.RawMessage) (any, error) {
		var p map[string]any
		_ = json.Unmarshal(raw, &p)
		e.sends = append(e.sends, p)
		return map[string]any{"session_id": p["session_id"]}, nil
	})
	setModel(t, s, "assistant", ModelBinding{Provider: "launcher.codex", Model: "gpt-5"})
	return e
}

func (e *autoHandoffEnv) publishRows() {
	var list []proto.Session
	for _, id := range slices.Sorted(maps.Keys(e.rows)) {
		list = append(list, e.rows[id])
	}
	e.f.setSessions("server", list...)
	e.s.logicalChanged()
}

// send is a message to sid as the app sends it: its params, then the delivery through the logical boundary. It
// returns the params and whether the delivery waits in a switch's queue.
func (e *autoHandoffEnv) send(t *testing.T, sid, text string) (map[string]any, bool) {
	t.Helper()
	ctx := t.Context()
	p, err := e.s.SendParams(ctx, SendParams{MachineID: "server", SessionID: sid, Params: map[string]any{"text": text, "client_msg_id": text}})
	if err != nil {
		t.Fatalf("send %q to %s refused: %v", text, sid, err)
	}
	p["session_id"] = sid
	raw, _ := json.Marshal(p)
	out, handled, err := e.s.logicalCall(ctx, "server", DeviceAssistantSend, raw)
	if err != nil {
		t.Fatalf("deliver %q to %s: %v", text, sid, err)
	}
	if !handled {
		e.sends = append(e.sends, p) // the ordinary device path: straight to the node
		return p, false
	}
	var reply logicalQueuedReply
	_ = json.Unmarshal(out, &reply)
	return p, reply.Queued
}

func (e *autoHandoffEnv) conversation(t *testing.T, sid string) *db.LogicalConversation {
	t.Helper()
	c, err := e.d.LogicalConversation(t.Context(), "server", sid)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// takeOver runs sid's switch to its end, as the sweep does: the saved summary, preparation, activation, and the queued
// message delivered to the new segment.
func (e *autoHandoffEnv) takeOver(t *testing.T, sid string) *db.LogicalConversation {
	t.Helper()
	ctx := t.Context()
	c := e.conversation(t, sid)
	if c == nil || c.Switch == nil {
		t.Fatalf("%s: no switch under way: %+v", sid, c)
	}
	if err := e.d.PutConversationHandoff(ctx, "server", sid, c.Switch.OperationID, json.RawMessage(`{"summary":"saved summary"}`)); err != nil {
		t.Fatal(err)
	}
	target := "target-" + strconv.Itoa(e.prepares+1)
	e.rows[target] = proto.Session{SessionID: target, Assistant: true, Agent: "codex", Launcher: "codex", Rev: 100}
	e.publishRows()
	for range 3 {
		if err := e.s.advanceLogicalConversation(ctx, e.d, e.conversation(t, sid)); err != nil {
			t.Fatalf("%s: advance: %v", sid, err)
		}
	}
	return e.conversation(t, sid)
}

func autoHandoffRequest(t *testing.T, c *db.LogicalConversation) logicalSwitchRequest {
	t.Helper()
	p, ok := followDefaultsRequest(c.Switch)
	if !ok {
		t.Fatalf("not a handoff for the defaults: %+v", c.Switch)
	}
	return p
}

// The main conversation and a resident supervisor follow the defaults: once those run another kind of agent, their
// next message hands them off through the conversation switch and waits in its queue as the new agent's first turn.
// The new segment has no model of its own and follows the defaults from then on.
func TestFollowingConversationHandsOffOnItsNextMessage(t *testing.T) {
	for _, sid := range []string{"main-chat", "lead-chat"} {
		t.Run(sid, func(t *testing.T) {
			e := newAutoHandoffEnv(t)
			ctx := t.Context()
			if _, queued := e.send(t, sid, "first"); !queued {
				t.Fatal("the message did not wait for the handoff")
			}
			c := e.conversation(t, sid)
			p := autoHandoffRequest(t, c)
			if p.Launcher != "codex" || p.Model != "gpt-5" {
				t.Fatalf("handoff target: %+v", p)
			}
			c = e.takeOver(t, sid)
			a, _ := c.Active()
			if c.Epoch != 2 || a.Engine != "codex" || a.Launcher != "codex" {
				t.Fatalf("not handed off: epoch %d, active %+v", c.Epoch, a)
			}
			if a.Model != "" || a.Effort != "" {
				t.Fatalf("the new segment has a model of its own: %+v", a)
			}
			if !e.s.followsDefaultsOn(ctx, "server", sid, a.ID) {
				t.Fatal("the new segment is not marked as following the defaults")
			}
			picks, ok := e.s.modelPicksSet()
			if _, own := picks[sid]; !ok || own {
				t.Fatalf("the conversation shows a model of its own: %+v", picks[sid])
			}
			if len(e.sends) != 1 || e.sends[0]["session_id"] != a.SessionID || e.sends[0]["launcher"] != "codex" || e.sends[0]["model"] != "gpt-5" {
				t.Fatalf("first turn on the new agent: %+v", e.sends)
			}
			if text, _ := e.sends[0]["text"].(string); !strings.Contains(text, "first") || !strings.Contains(text, "saved summary") {
				t.Fatalf("first turn lost the message or the summary: %q", text)
			}
			// Its next message runs on the defaults as they are, with no handoff.
			setModel(t, e.s, "assistant", ModelBinding{Provider: "launcher.codex", Model: "gpt-5-mini"})
			p2, queued := e.send(t, sid, "second")
			if queued || p2["launcher"] != "codex" || p2["model"] != "gpt-5-mini" {
				t.Fatalf("second message: queued=%v %v/%v", queued, p2["launcher"], p2["model"])
			}
			if e.conversation(t, sid).Switch != nil && e.conversation(t, sid).Switch.Phase != "active" {
				t.Fatal("a second handoff began on the same kind of agent")
			}
		})
	}
}

// An ordinary conversation keeps what it runs: it is not handed off unless Switch all models unlocked it, which marks
// it as following the defaults.
func TestOnlyMarkedOrdinaryConversationsHandOff(t *testing.T) {
	e := newAutoHandoffEnv(t)
	ctx := t.Context()
	p, queued := e.send(t, "plain-chat", "unmarked")
	if queued || e.conversation(t, "plain-chat") != nil {
		t.Fatal("an unmarked ordinary conversation was handed off")
	}
	if p["launcher"] != "claude" {
		t.Fatalf("an unmarked ordinary conversation left its launcher: %v", p["launcher"])
	}
	if err := e.s.setModelPick(ctx, "plain-chat", &modelPick{MachineID: "server", Launcher: "claude", Model: "opus"}); err != nil {
		t.Fatal(err)
	}
	// Switch all models with "Let all current conversations follow the defaults": its host takes the pick away.
	unlock := []assistantwire.ModelConversationPickOverride{{SessionID: "plain-chat", MachineID: "server"}}
	if err := (modelBulkHost{e.s}).ClearConversationPicks(ctx, unlock); err != nil {
		t.Fatalf("switch all: %v", err)
	}
	if _, own := e.s.modelPickOf(ctx, "server", "plain-chat"); own {
		t.Fatal("the pick was kept")
	}
	if !e.s.followsDefaultsOn(ctx, "server", "plain-chat", "") {
		t.Fatal("the unlocked conversation is not marked as following the defaults")
	}
	if _, queued := e.send(t, "plain-chat", "marked"); !queued {
		t.Fatal("the unlocked conversation was not handed off")
	}
	c := e.takeOver(t, "plain-chat")
	if a, _ := c.Active(); a.Engine != "codex" || a.Model != "" || !e.s.followsDefaultsOn(ctx, "server", "plain-chat", a.ID) {
		t.Fatalf("handed off segment: %+v", a)
	}
}

// Undoing the switch puts the defaults back on the first kind of agent: the handed-off conversation goes back the same
// way on its next message, again with no model of its own. A conversation switched by hand keeps its pick.
func TestUndoHandsOffBackSymmetrically(t *testing.T) {
	e := newAutoHandoffEnv(t)
	ctx := t.Context()
	e.send(t, "main-chat", "over")
	e.takeOver(t, "main-chat")
	setModel(t, e.s, "assistant", ModelBinding{Provider: "launcher.claude"})
	if _, queued := e.send(t, "main-chat", "back"); !queued {
		t.Fatal("the undo did not hand the conversation back")
	}
	c := e.conversation(t, "main-chat")
	if p := autoHandoffRequest(t, c); p.Launcher != "claude" || p.ExpectedEpoch != 2 {
		t.Fatalf("handoff back: %+v", p)
	}
	if err := e.d.PutConversationHandoff(ctx, "server", "main-chat", c.Switch.OperationID, json.RawMessage(`{"summary":"saved summary"}`)); err != nil {
		t.Fatal(err)
	}
	e.rows["target-2"] = proto.Session{SessionID: "target-2", Assistant: true, Agent: "claude", Launcher: "claude", Rev: 100}
	e.publishRows()
	for range 3 {
		if err := e.s.advanceLogicalConversation(ctx, e.d, e.conversation(t, "main-chat")); err != nil {
			t.Fatal(err)
		}
	}
	c = e.conversation(t, "main-chat")
	a, _ := c.Active()
	if c.Epoch != 3 || a.Engine != "claude" || a.Model != "" || !e.s.followsDefaultsOn(ctx, "server", "main-chat", a.ID) {
		t.Fatalf("handed back: epoch %d %+v", c.Epoch, a)
	}
	// A segment the mark does not name (a switch by hand) keeps its launcher whatever the defaults say.
	if err := e.s.logical.follow.Drop(ctx, e.s.followStore(), "main-chat"); err != nil {
		t.Fatal(err)
	}
	setModel(t, e.s, "assistant", ModelBinding{Provider: "launcher.codex"})
	if p, queued := e.send(t, "main-chat", "pinned"); queued || p["launcher"] != "claude" {
		t.Fatalf("a segment switched by hand followed the defaults: queued=%v %v", queued, p["launcher"])
	}
}

// A handoff that can't begin, or that is refused while it prepares, leaves the conversation on its agent: the message
// is delivered there, nothing is lost, the reason is logged, and the same target is not tried on every message.
func TestFailedHandoffFallsBackWithoutLosingTheMessage(t *testing.T) {
	t.Run("refused at once", func(t *testing.T) {
		e := newAutoHandoffEnv(t)
		var mu sync.Mutex
		var logs []string
		e.s.logf = func(format string, args ...any) {
			mu.Lock()
			logs = append(logs, fmt.Sprintf(format, args...))
			mu.Unlock()
		}
		e.f.answerNode("assistant.segment.check", func(string, json.RawMessage) (any, error) {
			e.checks++
			return segmentTarget{Registered: true, Engine: "", Prepare: true}, nil
		})
		if _, queued := e.send(t, "main-chat", "kept"); queued || e.conversation(t, "main-chat") != nil {
			t.Fatal("a refused handoff held the message")
		}
		if len(e.sends) != 1 || e.sends[0]["text"] == nil {
			t.Fatalf("the message was not delivered: %+v", e.sends)
		}
		mu.Lock()
		logged := slices.ContainsFunc(logs, func(l string) bool { return strings.Contains(l, "keeps its agent") })
		mu.Unlock()
		if !logged {
			t.Fatal("no reason logged")
		}
		checks := e.checks
		e.send(t, "main-chat", "again")
		if e.checks != checks {
			t.Fatal("the failed target was tried again at once")
		}
		if len(e.sends) != 2 {
			t.Fatalf("second message: %+v", e.sends)
		}
	})
	t.Run("refused while preparing", func(t *testing.T) {
		e := newAutoHandoffEnv(t)
		ctx := t.Context()
		e.refuse = true
		if _, queued := e.send(t, "main-chat", "waiting"); !queued {
			t.Fatal("the message did not wait for the handoff")
		}
		c := e.conversation(t, "main-chat")
		operation := c.Switch.OperationID
		if err := e.d.PutConversationHandoff(ctx, "server", "main-chat", operation, json.RawMessage(`{"summary":"saved summary"}`)); err != nil {
			t.Fatal(err)
		}
		_ = e.s.advanceLogicalConversation(ctx, e.d, c)
		c = e.conversation(t, "main-chat")
		op, err := e.d.ConversationSwitch(ctx, "server", "main-chat", operation)
		if err != nil || op == nil || op.Phase != "rejected" || c.Epoch != 1 {
			t.Fatalf("switch after refusal: epoch %d %+v %v", c.Epoch, op, err)
		}
		if err := e.s.drainLogicalInput(ctx, e.d, c); err != nil {
			t.Fatalf("drain to the source: %v", err)
		}
		if len(e.sends) != 1 || e.sends[0]["session_id"] != "main-chat" || e.sends[0]["text"] != "waiting" {
			t.Fatalf("the queued message did not reach the conversation's own agent: %+v", e.sends)
		}
		if !e.s.logical.follow.Held("main-chat", "codex", time.Now()) {
			t.Fatal("the refusal was not recorded")
		}
	})
}

// A turn under way is never interrupted: the message goes to the conversation's agent as before, and the next message
// after the turn hands it off.
func TestHandoffWaitsForTheTurnUnderWay(t *testing.T) {
	e := newAutoHandoffEnv(t)
	row := e.rows["main-chat"]
	row.Status = proto.StatusWorking
	e.rows["main-chat"] = row
	e.publishRows()
	if _, queued := e.send(t, "main-chat", "during"); queued || e.conversation(t, "main-chat") != nil && e.conversation(t, "main-chat").Switch != nil {
		t.Fatal("a busy conversation was switched")
	}
	if len(e.sends) != 1 {
		t.Fatalf("the message was not delivered: %+v", e.sends)
	}
	if e.s.logical.follow.Held("main-chat", "codex", time.Now()) {
		t.Fatal("a busy conversation was held back as a failure")
	}
	row.Status = proto.StatusIdle
	e.rows["main-chat"] = row
	e.publishRows()
	if _, queued := e.send(t, "main-chat", "after"); !queued {
		t.Fatal("the next message after the turn did not hand off")
	}
}
