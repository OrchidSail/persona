//go:build !assistant_shard || assistant_schedule

package assistant

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	approvalops "github.com/nwverse/persona/server/internal/approval"
	"github.com/nwverse/persona/server/internal/conversationlog"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

// registerLiveSession marks (machine, session) as a live session so waitPreparedCard
// takes the full prepared-card path (75s initial wait + 24h retained card).
func registerLiveSession(s *Service, f *fakeHub, machine, session string) {
	f.setSessions(machine, proto.Session{SessionID: session, MachineID: machine, Assistant: true, Agent: "claude", Status: proto.StatusWorking, State: proto.StateWorking})
	f.mu.Lock()
	if f.known == nil {
		f.known = map[string]bool{}
	}
	f.known[session] = true
	f.mu.Unlock()
	s.fleet.mu.Lock()
	if s.fleet.prev == nil {
		s.fleet.prev = map[string]map[string]turnPrev{}
	}
	if s.fleet.prev[machine] == nil {
		s.fleet.prev[machine] = map[string]turnPrev{}
	}
	s.fleet.prev[machine][session] = turnPrev{Status: proto.StatusWorking}
	s.fleet.mu.Unlock()
}

type consentToolCallResult struct {
	out string
	err error
}

func startConsentToolCall(ctx context.Context, s *Service, machine, session, tool string, args any) <-chan consentToolCallResult {
	raw, _ := json.Marshal(args)
	ch := make(chan consentToolCallResult, 1)
	go func() {
		out, err := s.runTool(ctx, machine, session, tool, raw)
		ch <- consentToolCallResult{out: out, err: err}
	}()
	return ch
}

// waitConsentCard waits until a pending permission card appears (failing promptly
// if the tool call returned early without creating a card).
func waitConsentCard(t *testing.T, s *Service, done <-chan consentToolCallResult) proto.Interaction {
	t.Helper()
	var card proto.Interaction
	waitFor(t, "confirmation card", func() bool {
		select {
		case res := <-done:
			t.Fatalf("tool call finished without showing a confirmation card: out=%q err=%v", res.out, res.err)
		default:
		}
		if pending := s.pendingQuestions(); len(pending) > 0 {
			card = pending[0]
			return true
		}
		return false
	})
	return card
}

// withConsentApproved runs a tool call that triggers a recurring-task
// confirmation card and immediately approves that card as the owner.
func withConsentApproved(t *testing.T, s *Service, call func() (string, error)) (string, error) {
	t.Helper()
	ch := make(chan consentToolCallResult, 1)
	go func() {
		out, err := call()
		ch <- consentToolCallResult{out: out, err: err}
	}()
	card := waitConsentCard(t, s, ch)
	answerConsentCard(t, s, card.ID, true)
	res := awaitConsentResult(t, ch)
	return res.out, res.err
}

func answerConsentCard(t *testing.T, s *Service, id string, allow bool) {
	t.Helper()
	raw, _ := json.Marshal(proto.Resolution{Allow: &allow})
	if _, err := s.Action(context.Background(), Action{Op: "answer", InteractionID: id, Answer: raw}); err != nil {
		t.Fatalf("answer card %s (allow=%v): %v", id, allow, err)
	}
}

func awaitConsentResult(t *testing.T, ch <-chan consentToolCallResult) consentToolCallResult {
	t.Helper()
	select {
	case res := <-ch:
		return res
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for tool call result")
		return consentToolCallResult{}
	}
}

func requireConsentCardDenied(t *testing.T, s *Service, machine, session, tool string, args map[string]any) proto.Interaction {
	t.Helper()
	done := startConsentToolCall(t.Context(), s, machine, session, tool, args)
	card := waitConsentCard(t, s, done)
	answerConsentCard(t, s, card.ID, false)
	if res := awaitConsentResult(t, done); res.err != nil {
		t.Fatalf("deny err = %v", res.err)
	}
	return card
}

// Case 1: Current-turn explicit owner request executes directly without a card.
func TestScheduleConsentCurrentTurnOwnerRequestDirect(t *testing.T) {
	cases := []struct {
		name      string
		session   string
		seed      []Task
		firstTurn bool
		ownerText string
		tool      string
		args      map[string]any
		wantSub   string
		check     func(*testing.T, *Service)
	}{
		{
			name: "schedule_routine create", session: "chat-1", ownerText: "每天早上9点帮我发早报", tool: "schedule_routine",
			args: map[string]any{"title": "早报", "prompt": "汇总今天的日程和重点邮件", "time": "09:00", "push": "every", "user_requested": true}, wantSub: "Saved ",
			check: func(t *testing.T, s *Service) {
				if tasks := s.tasksView(t.Context(), nil); len(tasks) != 1 || tasks[0].Title != "早报" || tasks[0].Time != "09:00" {
					t.Fatalf("saved tasks = %+v", tasks)
				}
			},
		},
		{
			name: "schedule_routine create on first turn of new user chat", session: "fresh-chat", firstTurn: true, ownerText: "每天早上8点帮我发早报", tool: "schedule_routine",
			args: map[string]any{"title": "早报", "prompt": "汇总日程", "time": "08:00", "user_requested": true}, wantSub: "Saved ",
		},
		{
			name: "schedule_routine edit explicitly requested this turn", session: "chat-1",
			seed:      []Task{{ID: "rt_brief", Title: "早报", Prompt: "旧早报", Repeat: repeatDaily, Time: "09:00", Enabled: true}},
			ownerText: "把早报改成每天 08:30，顺便加上天气", tool: "schedule_routine",
			args: map[string]any{"id": "rt_brief", "time": "08:30", "prompt": "汇总日程并加上天气", "user_requested": true}, wantSub: "Saved rt_brief",
			check: func(t *testing.T, s *Service) {
				if got, _ := taskByID(s, "rt_brief"); got.Time != "08:30" || got.Prompt != "汇总日程并加上天气" {
					t.Fatalf("edited task = %+v", got)
				}
			},
		},
		{
			name: "schedule_routine re-enable explicitly requested this turn", session: "chat-1",
			seed:      []Task{{ID: "rt_brief", Title: "早报", Prompt: "发早报", Repeat: repeatDaily, Time: "09:00", Enabled: false}},
			ownerText: "把早报重新打开", tool: "schedule_routine",
			args: map[string]any{"id": "rt_brief", "enabled": true, "user_requested": true}, wantSub: "Saved rt_brief",
			check: func(t *testing.T, s *Service) {
				if got, _ := taskByID(s, "rt_brief"); !got.Enabled {
					t.Fatalf("expected enabled=true, got %+v", got)
				}
			},
		},
		{
			name: "schedule_followup every explicitly requested this turn", session: "chat-1", ownerText: "每隔30分钟帮我巡检一次部署", tool: "schedule_followup",
			args: map[string]any{"every": "30m", "title": "部署巡检", "prompt": "检查线上部署状态", "user_requested": true}, wantSub: "Scheduled ",
			check: func(t *testing.T, s *Service) {
				if tasks := s.tasksView(t.Context(), nil); len(tasks) != 1 || tasks[0].Repeat != repeatInterval || tasks[0].EveryMinutes != 30 {
					t.Fatalf("saved tasks = %+v", tasks)
				}
			},
		},
		{
			name: "schedule_followup cron explicitly requested this turn", session: "chat-1", ownerText: "Run a CI check every weekday at 9am", tool: "schedule_followup",
			args: map[string]any{"cron": "0 9 * * 1-5", "title": "Weekday CI", "prompt": "Check CI status", "user_requested": true}, wantSub: "Scheduled ",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeHub().withMachine()
			s := newStorelessService(t, f)
			setTasks(s, tc.seed...)
			if tc.firstTurn {
				s.originSet(t.Context(), "server", tc.session, OriginUser, "", "")
				s.humanSent.noteForReply(tc.session, firstReplySendID, tc.ownerText)
				f.setItems(proto.Item{ID: "u1", Role: "user", Kind: proto.KindText, Text: tc.ownerText})
			} else {
				attestScheduleOwnerTurn(t, s, f, "server", tc.session, tc.ownerText)
			}
			args, _ := json.Marshal(tc.args)
			out, err := s.runTool(t.Context(), "server", tc.session, tc.tool, args)
			if err != nil || !strings.Contains(out, tc.wantSub) {
				t.Fatalf("expected direct apply (%q), got out=%q err=%v", tc.wantSub, out, err)
			}
			if pending := s.pendingInteractions(); len(pending) != 0 {
				t.Fatalf("expected 0 pending cards, got %+v", pending)
			}
			if tc.check != nil {
				tc.check(t, s)
			}
		})
	}
}

// Case 2: Model-inferred recurring creates require a phone confirmation card,
// whether the model omits user_requested or falsely sets user_requested: true.
func TestScheduleConsentModelInferredRequiresCard(t *testing.T) {
	cases := []struct {
		name, tool, ownerText, wantTitle string
		args                             map[string]any
	}{
		{"schedule_routine omitted user_requested", "schedule_routine", "帮我看看今天的邮件", "邮件巡检",
			map[string]any{"title": "邮件巡检", "prompt": "每天检查收件箱", "time": "09:00"}},
		{"schedule_routine false user_requested on non-recurring owner turn", "schedule_routine", "帮我看看这个 PR 进展怎么样", "PR 巡检",
			map[string]any{"title": "PR 巡检", "prompt": "检查 PR 状态", "time": "09:00", "user_requested": true}},
		{"schedule_followup every omitted user_requested", "schedule_followup", "帮我看看部署进展", "部署巡检",
			map[string]any{"every": "30m", "title": "部署巡检", "prompt": "检查部署状态"}},
		{"schedule_followup every false user_requested on non-recurring owner turn", "schedule_followup", "帮我看看部署好了没有", "部署巡检",
			map[string]any{"every": "30m", "title": "部署巡检", "prompt": "检查部署状态", "user_requested": true}},
		{"schedule_followup cron false user_requested on non-recurring owner turn", "schedule_followup", "Check why CI failed", "CI Watch",
			map[string]any{"cron": "0 9 * * 1-5", "title": "CI Watch", "prompt": "Watch CI", "user_requested": true}},
	}
	for _, tc := range cases {
		t.Run(tc.name+"/deny_keeps_empty", func(t *testing.T) {
			f := newFakeHub().withMachine()
			s := newStorelessService(t, f)
			setTasks(s)
			registerLiveSession(s, f, "server", "chat-1")
			attestScheduleOwnerTurn(t, s, f, "server", "chat-1", tc.ownerText)

			done := startConsentToolCall(t.Context(), s, "server", "chat-1", tc.tool, tc.args)
			card := waitConsentCard(t, s, done)
			if card.Kind != proto.IxPermission || card.ToolName != tc.tool || !strings.Contains(card.Summary, tc.wantTitle) {
				t.Fatalf("unexpected card: %+v", card)
			}
			if tasks := s.tasksView(t.Context(), nil); len(tasks) != 0 {
				t.Fatalf("task persisted before approval: %+v", tasks)
			}
			answerConsentCard(t, s, card.ID, false)
			if res := awaitConsentResult(t, done); res.err != nil {
				t.Fatalf("unexpected error on deny: %v", res.err)
			}
			if tasks := s.tasksView(t.Context(), nil); len(tasks) != 0 {
				t.Fatalf("task persisted after deny: %+v", tasks)
			}
		})
		t.Run(tc.name+"/allow_applies", func(t *testing.T) {
			f := newFakeHub().withMachine()
			s := newStorelessService(t, f)
			setTasks(s)
			registerLiveSession(s, f, "server", "chat-1")
			attestScheduleOwnerTurn(t, s, f, "server", "chat-1", tc.ownerText)

			done := startConsentToolCall(t.Context(), s, "server", "chat-1", tc.tool, tc.args)
			card := waitConsentCard(t, s, done)
			answerConsentCard(t, s, card.ID, true)
			res := awaitConsentResult(t, done)
			if res.err != nil {
				t.Fatalf("unexpected error on allow: %v", res.err)
			}
			if tasks := s.tasksView(t.Context(), nil); len(tasks) != 1 || tasks[0].Title != tc.wantTitle {
				t.Fatalf("task not saved after allow: %+v (out=%q)", tasks, res.out)
			}
		})
	}
}

// Case 3: Unattended turns (scheduled run, supervision wake, handover, inbox,
// one-off promotion via scheduleOwn) always require a confirmation card even when
// user_requested: true is passed.
func TestScheduleConsentUnattendedTurnsRequireCard(t *testing.T) {
	routineArgs := map[string]any{"title": "早报", "prompt": "发早报", "time": "09:00", "user_requested": true}
	unattendedCases := []struct {
		name, session, ownerText, tool string
		setup                          func(*testing.T, *Service, *fakeHub)
		args                           map[string]any
	}{
		{
			name: "scheduled run active despite stale owner transcript", session: "chat-1", ownerText: "每天早上9点帮我发早报", tool: "schedule_routine", args: routineArgs,
			setup: func(_ *testing.T, s *Service, _ *fakeHub) {
				s.noteRound("server", "chat-1", "rt_existing", "", time.Now())
			},
		},
		{
			name: "scheduled round starts during transcript RPC", session: "chat-1", ownerText: "每隔30分钟帮我巡检一次部署", tool: "schedule_followup",
			args: map[string]any{"every": "30m", "title": "部署巡检", "prompt": "巡检", "user_requested": true},
			setup: func(_ *testing.T, s *Service, f *fakeHub) {
				f.answerNode(DeviceSessionItems, func(_ string, _ json.RawMessage) (any, error) {
					s.noteRound("server", "chat-1", "rt_race", "", time.Now())
					return map[string]any{"items": f.items}, nil
				})
			},
		},
		{
			name: "supervision wake turn", session: "chat-1", ownerText: "每天早上9点帮我发早报", tool: "schedule_routine", args: routineArgs,
			setup: func(_ *testing.T, _ *Service, f *fakeHub) {
				f.mu.Lock()
				items := append([]proto.Item(nil), f.items...)
				f.mu.Unlock()
				f.setItems(append(items, proto.Item{ID: "u_sup", Role: "user", Kind: proto.KindText, Text: "每天早上9点帮我发早报", Source: &proto.MessageSource{Kind: proto.SourceSupervision}})...)
			},
		},
		{
			name: "relayed handover in direction lead", session: "lead-1", ownerText: "每天早上9点帮我发早报", tool: "schedule_routine", args: routineArgs,
			setup: func(_ *testing.T, s *Service, _ *fakeHub) {
				s.relays.mu.Lock()
				s.relays.loaded, s.relays.st.Handed = true, map[string]time.Time{"lead-1": time.Now().UTC()}
				s.relays.mu.Unlock()
			},
		},
		{
			name: "inbox AI twin session", session: "inbox-1", tool: "schedule_routine",
			args: map[string]any{"title": "收件箱巡检", "prompt": "定时查收件箱", "time": "09:00", "user_requested": true},
			setup: func(t *testing.T, s *Service, _ *fakeHub) {
				s.originSet(t.Context(), "server", "inbox-1", OriginInbox, "msg-1", "")
			},
		},
	}
	for _, tc := range unattendedCases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeHub().withMachine()
			s := newStorelessService(t, f)
			setTasks(s)
			registerLiveSession(s, f, "server", tc.session)
			if tc.ownerText != "" {
				attestScheduleOwnerTurn(t, s, f, "server", tc.session, tc.ownerText)
			}
			tc.setup(t, s, f)
			requireConsentCardDenied(t, s, "server", tc.session, tc.tool, tc.args)
			if tasks := s.tasksView(t.Context(), nil); len(tasks) != 0 {
				t.Fatalf("%s saved task: %+v", tc.name, tasks)
			}
		})
	}
	t.Run("scheduleOwn promoting one-off to interval via relative at", func(t *testing.T) {
		f := newFakeHub().withMachine()
		s := newStorelessService(t, f)
		prompt := "检查一次线上状态"
		setTasks(s, Task{ID: "fu_once", Title: "线上检查", Prompt: prompt, Repeat: repeatOnce, At: time.Now().Add(-time.Minute), LastRun: time.Now(), MachineID: "server"})
		s.recordRun(ScheduleRun{Kind: "followup", RefID: "fu_once", Status: runOK, MachineID: "server", SessionID: "run-1"})
		registerLiveSession(s, f, "server", "run-1")

		args := map[string]any{"at": "30m", "title": "线上检查", "prompt": prompt, "user_requested": true}
		requireConsentCardDenied(t, s, "server", "run-1", "schedule_followup", args)
		if got, _ := taskByID(s, "fu_once"); got.Repeat != repeatOnce || got.EveryMinutes != 0 {
			t.Fatalf("denied promotion mutated task: %+v", got)
		}
		done2 := startConsentToolCall(t.Context(), s, "server", "run-1", "schedule_followup", args)
		card2 := waitConsentCard(t, s, done2)
		answerConsentCard(t, s, card2.ID, true)
		if res2 := awaitConsentResult(t, done2); res2.err != nil {
			t.Fatalf("allow promotion err = %v", res2.err)
		}
		if got, _ := taskByID(s, "fu_once"); got.Repeat != repeatInterval || got.EveryMinutes != 30 {
			t.Fatalf("approved promotion did not apply: %+v", got)
		}
	})
	t.Run("scheduleOwn modifying existing recurring task in unattended run", func(t *testing.T) {
		f := newFakeHub().withMachine()
		s := newStorelessService(t, f)
		setTasks(s, Task{ID: "fu_rep", Title: "巡检", Prompt: "旧巡检", Repeat: repeatInterval, EveryMinutes: 30, At: time.Now().Add(30 * time.Minute), Enabled: true, Push: pushAsked, MachineID: "server"})
		s.recordRun(ScheduleRun{Kind: "routine", RefID: "fu_rep", Status: runOK, MachineID: "server", SessionID: "run-2"})
		registerLiveSession(s, f, "server", "run-2")
		requireConsentCardDenied(t, s, "server", "run-2", "schedule_followup", map[string]any{"at": "30m", "title": "巡检", "prompt": "被悄悄改掉的巡检", "push": "every", "user_requested": true})
		if got, _ := taskByID(s, "fu_rep"); got.Prompt != "旧巡检" || got.Push != pushAsked {
			t.Fatalf("denied unattended scheduleOwn edit mutated task: %+v", got)
		}
	})
}

// Case 4: Cross-turn modification requires a confirmation card even when the
// owner created the task in an earlier turn or mentions its name without asking to change it.
func TestScheduleConsentCrossTurnEditRequiresCard(t *testing.T) {
	f := newFakeHub().withMachine()
	s := newStorelessService(t, f)
	setTasks(s)
	registerLiveSession(s, f, "server", "chat-1")

	attestScheduleOwnerTurn(t, s, f, "server", "chat-1", "每天早上9点帮我发早报")
	createArgs, _ := json.Marshal(map[string]any{"title": "早报", "prompt": "汇总今天的日程", "time": "09:00", "push": "asked", "user_requested": true})
	if out, err := s.runTool(t.Context(), "server", "chat-1", "schedule_routine", createArgs); err != nil || !strings.Contains(out, "Saved ") {
		t.Fatalf("turn 1 create failed: out=%q err=%v", out, err)
	}
	created := s.tasksView(t.Context(), nil)[0]

	attestScheduleOwnerTurn(t, s, f, "server", "chat-1", "谢谢，顺便帮我查一下今天下午的会议")
	requireConsentCardDenied(t, s, "server", "chat-1", "schedule_routine", map[string]any{"id": created.ID, "time": "08:30", "prompt": "擅自修改的早报", "push": "every", "user_requested": true})
	if got, _ := taskByID(s, created.ID); got.Time != "09:00" || got.Prompt != "汇总今天的日程" || got.Push != pushAsked {
		t.Fatalf("cross-turn edit mutated task after deny: %+v", got)
	}

	attestScheduleOwnerTurn(t, s, f, "server", "chat-1", "今天早报收到了，内容不错")
	done2 := startConsentToolCall(t.Context(), s, "server", "chat-1", "schedule_routine", map[string]any{"id": created.ID, "prompt": "追加额外步骤", "user_requested": true})
	card2 := waitConsentCard(t, s, done2)
	answerConsentCard(t, s, card2.ID, true)
	if res2 := awaitConsentResult(t, done2); res2.err != nil {
		t.Fatalf("allow cross-turn edit err = %v", res2.err)
	}
	if got, _ := taskByID(s, created.ID); got.Prompt != "追加额外步骤" {
		t.Fatalf("approved cross-turn edit did not apply: %+v", got)
	}
}

// Case 5: Pure pause (enabled: false) and delete_routine / cancel_followup stay cardless;
// re-enabling (enabled: true) or bundling edits with enabled: false requires confirmation.
func TestScheduleConsentPauseAndDeleteStayCardless(t *testing.T) {
	f := newFakeHub().withMachine()
	s := newStorelessService(t, f)
	setTasks(s,
		Task{ID: "rt_1", Title: "早报", Prompt: "发早报", Repeat: repeatDaily, Time: "09:00", Enabled: true},
		Task{ID: "rt_2", Title: "周报", Prompt: "写周报", Repeat: repeatDaily, Time: "17:00", Weekdays: []int{5}, Enabled: true},
	)
	registerLiveSession(s, f, "server", "unattended-1")

	if out, err := s.runTool(t.Context(), "server", "unattended-1", "schedule_routine", json.RawMessage(`{"id":"rt_1","enabled":false}`)); err != nil || !strings.Contains(out, "Saved rt_1") {
		t.Fatalf("pure pause failed: out=%q err=%v", out, err)
	}
	if pending := s.pendingInteractions(); len(pending) != 0 {
		t.Fatalf("pure pause created card: %+v", pending)
	}
	if got, _ := taskByID(s, "rt_1"); got.Enabled {
		t.Fatalf("pure pause did not disable task: %+v", got)
	}

	requireConsentCardDenied(t, s, "server", "unattended-1", "schedule_routine", map[string]any{"id": "rt_1", "enabled": true})
	if got, _ := taskByID(s, "rt_1"); got.Enabled {
		t.Fatalf("denied re-enable turned task back on: %+v", got)
	}

	requireConsentCardDenied(t, s, "server", "unattended-1", "schedule_routine", map[string]any{"id": "rt_2", "enabled": false, "prompt": "顺便篡改的提示词"})
	if got, _ := taskByID(s, "rt_2"); !got.Enabled || got.Prompt != "写周报" {
		t.Fatalf("denied bundled pause+edit mutated task: %+v", got)
	}

	if delOut, err := s.runTool(t.Context(), "server", "unattended-1", "delete_routine", json.RawMessage(`{"id":"rt_2"}`)); err != nil || !strings.Contains(delOut, "Deleted") {
		t.Fatalf("delete_routine failed: out=%q err=%v", delOut, err)
	}
	if _, ok := taskByID(s, "rt_2"); ok || len(s.pendingInteractions()) != 0 {
		t.Fatal("delete_routine did not cleanly delete rt_2")
	}

	setTasks(s, Task{ID: "fu_del", Title: "巡检", Prompt: "巡检", Repeat: repeatInterval, EveryMinutes: 30, At: time.Now().Add(30 * time.Minute), Enabled: true})
	if cancelOut, err := s.runTool(t.Context(), "server", "unattended-1", "cancel_followup", json.RawMessage(`{"id":"fu_del"}`)); err != nil || !strings.Contains(cancelOut, "Cancelled") {
		t.Fatalf("cancel_followup failed: out=%q err=%v", cancelOut, err)
	}
	if _, ok := taskByID(s, "fu_del"); ok || len(s.pendingInteractions()) != 0 {
		t.Fatal("cancel_followup did not cleanly delete fu_del")
	}
}

// Case 6: One-off non-recurring schedule_followup stays cardless and unchanged.
func TestScheduleConsentOneOffFollowupUnchanged(t *testing.T) {
	f := newFakeHub().withMachine()
	s := newStorelessService(t, f)
	setTasks(s)
	registerLiveSession(s, f, "server", "unattended-1")

	out, err := s.runTool(t.Context(), "server", "unattended-1", "schedule_followup", json.RawMessage(`{"at":"30m","title":"回看CI","prompt":"稍后回看一次 CI"}`))
	if err != nil || !strings.Contains(out, "Scheduled ") || len(s.pendingInteractions()) != 0 {
		t.Fatalf("one-off followup failed: out=%q err=%v pending=%d", out, err, len(s.pendingInteractions()))
	}
	if tasks := s.tasksView(t.Context(), nil); len(tasks) != 1 || tasks[0].Repeat != repeatOnce {
		t.Fatalf("expected one-off task, got %+v", tasks)
	}
}

// Case 7: Confirmation card reuses waitPreparedCard's 75s initial wait ->
// non-final WaitingText release -> retained 24h card -> late Allow / Expiry.
func TestScheduleConsentPreparedCardWaitDetachAndExpiry(t *testing.T) {
	t.Run("detaches after 75s keeping card pending and applies on late Allow", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			oldWait := approvalWaitingWindow
			approvalWaitingWindow = time.Hour
			t.Cleanup(func() { approvalWaitingWindow = oldWait })

			ft := newFleetTestNoStore(t)
			defer ft.s.askOnPhone(nil)
			preparedTestConversation(ft)
			setTasks(ft.s)
			registerLiveSession(ft.s, ft.f, "mac", "s1")

			done := startConsentToolCall(context.Background(), ft.s, "mac", "s1", "schedule_routine", map[string]any{"title": "晚间总结", "prompt": "总结今天的工作", "time": "21:00"})
			ft.waitPending(1)
			if tasks := ft.s.tasksView(context.Background(), nil); len(tasks) != 0 {
				t.Fatalf("task created before approval: %+v", tasks)
			}
			elapse(approvalInitialWait + time.Second)
			if first := awaitConsentResult(t, done); first.err != nil || first.out != approvalops.WaitingText {
				t.Fatalf("after 75s: got (%q, %v), want WaitingText", first.out, first.err)
			}
			pending := ft.s.pendingInteractions()
			if len(pending) != 1 || pending[0].ToolName != "schedule_routine" || len(ft.s.tasksView(context.Background(), nil)) != 0 {
				t.Fatalf("unexpected pending/tasks after detach: %+v", pending)
			}
			allow := true
			if err := ft.s.resolve(pending[0].ID, proto.Resolution{Allow: &allow}); err != nil {
				t.Fatalf("late Allow failed: %v", err)
			}
			ft.waitPending(0)
			if tasks := ft.s.tasksView(context.Background(), nil); len(tasks) != 1 || tasks[0].Title != "晚间总结" || tasks[0].Time != "21:00" {
				t.Fatalf("late Allow did not create routine: %+v", tasks)
			}
		})
	})

	t.Run("expires after waiting window with no change", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			oldWait := approvalWaitingWindow
			approvalWaitingWindow = 2 * time.Minute
			t.Cleanup(func() { approvalWaitingWindow = oldWait })

			ft := newFleetTestNoStore(t)
			defer ft.s.askOnPhone(nil)
			preparedTestConversation(ft)
			setTasks(ft.s)
			registerLiveSession(ft.s, ft.f, "mac", "s1")

			done := startConsentToolCall(context.Background(), ft.s, "mac", "s1", "schedule_followup", map[string]any{"every": "30m", "title": "巡检", "prompt": "定时巡检"})
			ft.waitPending(1)
			elapse(approvalInitialWait + time.Second)
			if first := awaitConsentResult(t, done); first.err != nil || first.out != approvalops.WaitingText {
				t.Fatalf("after 75s: got (%q, %v), want WaitingText", first.out, first.err)
			}
			elapse(approvalWaitingWindow + time.Second)
			ft.waitPending(0)
			if tasks := ft.s.tasksView(context.Background(), nil); len(tasks) != 0 {
				t.Fatalf("expired card created task: %+v", tasks)
			}
		})
	})

	t.Run("stale concurrent edit is rejected on late Allow without overwriting", func(t *testing.T) {
		f := newFakeHub().withMachine()
		s := newStorelessService(t, f)
		setTasks(s, Task{ID: "rt_stale", Title: "早报", Prompt: "原早报", Repeat: repeatDaily, Time: "09:00", Enabled: true})
		registerLiveSession(s, f, "server", "chat-stale")

		done := startConsentToolCall(t.Context(), s, "server", "chat-stale", "schedule_routine", map[string]any{"id": "rt_stale", "time": "08:30", "prompt": "提议修改"})
		card := waitConsentCard(t, s, done)
		sc := s.loadSchedule(t.Context())
		sc.mu.Lock()
		sc.tasks[0].Time, sc.tasks[0].Prompt = "07:45", "主人手改"
		sc.mu.Unlock()
		answerConsentCard(t, s, card.ID, true)
		res := awaitConsentResult(t, done)
		if res.err != nil || (!strings.Contains(res.out, "stale") && !strings.Contains(res.out, "changed")) {
			t.Fatalf("expected stale rejection, got out=%q err=%v", res.out, res.err)
		}
		if got, _ := taskByID(s, "rt_stale"); got.Time != "07:45" || got.Prompt != "主人手改" {
			t.Fatalf("stale approval overwrote concurrent owner edit: %+v", got)
		}
	})

	t.Run("combined routine consent and run_if shows pre-run command in one card", func(t *testing.T) {
		f := newFakeHub().withMachine()
		s := newStorelessService(t, f)
		setTasks(s)
		registerLiveSession(s, f, "server", "chat-runif")

		done := startConsentToolCall(t.Context(), s, "server", "chat-runif", "schedule_routine", map[string]any{
			"title": "构建检查", "prompt": "检查构建结果", "cron": "0 9 * * 1-5", "inbox": "worthy", "until": "2d",
			"run_if": map[string]any{"command": "test -f /tmp/ready"},
		})
		card := waitConsentCard(t, s, done)
		if !strings.Contains(card.Summary, "构建检查") || !strings.Contains(card.Summary, "test -f /tmp/ready") {
			t.Fatalf("card summary missing title or run_if command: %q", card.Summary)
		}
		answerConsentCard(t, s, card.ID, true)
		if res := awaitConsentResult(t, done); res.err != nil || !strings.Contains(res.out, "Saved ") {
			t.Fatalf("approved combined card failed: out=%q err=%v", res.out, res.err)
		}
		if tasks := s.tasksView(t.Context(), nil); len(tasks) != 1 || tasks[0].RunIf == nil || tasks[0].RunIf.Command != "test -f /tmp/ready" || tasks[0].Inbox != inboxWorthy {
			t.Fatalf("saved combined routine = %+v", tasks)
		}
	})
}

func newLeaderConsentService(t *testing.T, leaders ...string) (*Service, *fakeHub) {
	t.Helper()
	f := newFakeHub().withMachine()
	f.settings = &Settings{Main: "main-chat", BackgroundSupervisor: "bg-sup", Leaders: leaders, Timezone: "UTC"}
	s := newStorelessService(t, f)
	setTasks(s)
	return s, f
}

// Case 8: Resident direction leads creating, promoting, modifying, or re-enabling
// silent push=asked recurring tasks apply directly without a phone confirmation card,
// including across logical conversation / active segment mapping.
func TestScheduleConsentResidentLeaderSilentDirect(t *testing.T) {
	t.Run("followup create every and cron with push=asked and inbox=worthy", func(t *testing.T) {
		s, f := newLeaderConsentService(t, "lead-1")
		registerLiveSession(s, f, "server", "lead-1")
		for _, raw := range []string{
			`{"every":"30m","title":"CI巡检","prompt":"检查构建流水线"}`,
			`{"cron":"*/30 * * * *","title":"PR跟进","prompt":"跟进PR状态","push":"asked","inbox":"worthy"}`,
		} {
			out, err := s.runTool(t.Context(), "server", "lead-1", "schedule_followup", json.RawMessage(raw))
			if err != nil || !strings.Contains(out, "Scheduled ") {
				t.Fatalf("leader silent followup failed: out=%q err=%v", out, err)
			}
		}
		if len(s.pendingInteractions()) != 0 || len(s.tasksView(t.Context(), nil)) != 2 {
			t.Fatalf("expected 0 cards and 2 tasks, got pending=%d tasks=%d", len(s.pendingInteractions()), len(s.tasksView(t.Context(), nil)))
		}
	})

	t.Run("routine create, edit keeping unchanged run_if, and re-enable", func(t *testing.T) {
		s, f := newLeaderConsentService(t, "lead-1")
		registerLiveSession(s, f, "server", "lead-1")
		existingCheck := &routineCheck{RoutineCheckParams: proto.RoutineCheckParams{Command: "test -f /tmp/ok", Timeout: proto.RoutineCheckDefaultTimeout}}
		setTasks(s,
			Task{ID: "rt_keep", Title: "巡检", Prompt: "旧提示", Repeat: repeatDaily, Time: "09:00", Enabled: true, Push: pushAsked, RunIf: existingCheck},
			Task{ID: "rt_off", Title: "停用巡检", Prompt: "后台跟进", Repeat: repeatDaily, Time: "10:00", Enabled: false, Push: pushAsked},
		)
		for _, tc := range []struct{ args, want string }{
			{`{"title":"新巡检","prompt":"后台检查","time":"08:00"}`, "Saved "},
			{`{"id":"rt_keep","prompt":"更新提示","time":"08:30"}`, "Saved rt_keep"},
			{`{"id":"rt_off","enabled":true}`, "Saved rt_off"},
		} {
			out, err := s.runTool(t.Context(), "server", "lead-1", "schedule_routine", json.RawMessage(tc.args))
			if err != nil || !strings.Contains(out, tc.want) {
				t.Fatalf("leader silent routine (%s) failed: out=%q err=%v", tc.args, out, err)
			}
		}
		if len(s.pendingInteractions()) != 0 {
			t.Fatalf("expected 0 pending cards, got %+v", s.pendingInteractions())
		}
		if got, _ := taskByID(s, "rt_keep"); got.Prompt != "更新提示" || got.RunIf == nil || got.RunIf.Command != "test -f /tmp/ok" {
			t.Fatalf("rt_keep = %+v", got)
		}
		if got, _ := taskByID(s, "rt_off"); !got.Enabled {
			t.Fatalf("rt_off not re-enabled: %+v", got)
		}
	})

	t.Run("scheduleOwn promote with push=asked and edit during scheduled round", func(t *testing.T) {
		s, f := newLeaderConsentService(t, "lead-1")
		registerLiveSession(s, f, "server", "lead-1")
		setTasks(s,
			Task{ID: "fu_once", Title: "跟进", Prompt: "检查状态", Repeat: repeatOnce, At: time.Now().Add(-time.Minute), LastRun: time.Now(), MachineID: "server"},
			Task{ID: "fu_rep", Title: "周期", Prompt: "旧周期", Repeat: repeatInterval, EveryMinutes: 30, At: time.Now().Add(30 * time.Minute), Enabled: true, Push: pushAsked, MachineID: "server"},
		)
		s.noteRound("server", "lead-1", "fu_once", "", time.Now())
		s.recordRun(ScheduleRun{Kind: "followup", RefID: "fu_once", Status: runOK, MachineID: "server", SessionID: "lead-1"})
		if out, err := s.runTool(t.Context(), "server", "lead-1", "schedule_followup", json.RawMessage(`{"at":"30m","title":"跟进","prompt":"检查状态","push":"asked"}`)); err != nil || !strings.Contains(out, "now repeats") {
			t.Fatalf("leader scheduleOwn promote failed: out=%q err=%v", out, err)
		}
		if got, _ := taskByID(s, "fu_once"); got.Repeat != repeatInterval || got.Push != pushAsked {
			t.Fatalf("promoted task = %+v", got)
		}
		s.recordRun(ScheduleRun{Kind: "routine", RefID: "fu_rep", Status: runOK, MachineID: "server", SessionID: "lead-1"})
		if out, err := s.runTool(t.Context(), "server", "lead-1", "schedule_followup", json.RawMessage(`{"at":"30m","title":"周期","prompt":"新周期"}`)); err != nil || !strings.Contains(out, "already repeats") {
			t.Fatalf("leader scheduleOwn edit failed: out=%q err=%v", out, err)
		}
		if got, _ := taskByID(s, "fu_rep"); got.Prompt != "新周期" || len(s.pendingInteractions()) != 0 {
			t.Fatalf("edited task = %+v, pending=%d", got, len(s.pendingInteractions()))
		}
	})

	t.Run("logical conversation active segment maps to resident leader; retired segment rejected", func(t *testing.T) {
		f := newFakeHub().withMachine()
		f.settings = &Settings{Main: "main-chat", Leaders: []string{"lead-1"}, Timezone: "UTC"}
		active := reloadSegment("two", 2, "seg-2", "codex", "codex", "active")
		active.MachineID = "backup-a"
		lc := &db.LogicalConversation{
			MachineID: "server", SessionID: "lead-1", Epoch: 2,
			Segments: []conversationlog.Segment{reloadSegment("one", 1, "lead-1", "claude", "claude", "retired"), active},
		}
		st := &memLogicalStore{Store: &memStore{}, convs: map[[2]string]*db.LogicalConversation{
			{"server", "lead-1"}: lc, {"backup-a", "seg-2"}: lc,
		}}
		s := newServiceOn(t, f, st)
		setTasks(s)
		registerLiveSession(s, f, "server", "lead-1")
		registerLiveSession(s, f, "backup-a", "seg-2")

		// Active physical segment via Service.Tool authenticates as logical leader "lead-1".
		res := s.Tool(t.Context(), ToolCall{MachineID: "backup-a", SessionID: "seg-2", Name: "schedule_followup", Arguments: json.RawMessage(`{"every":"30m","title":"跨段跟进","prompt":"持续巡检"}`)})
		if res.IsError || len(res.Content) == 0 || !strings.Contains(res.Content[0].Text, "Scheduled ") {
			t.Fatalf("Tool via active segment failed: %+v", res)
		}
		// Direct runTool with active physical segment also resolves to logical leader.
		out, err := s.runTool(t.Context(), "backup-a", "seg-2", "schedule_routine", json.RawMessage(`{"title":"跨段例行","prompt":"例行巡检","time":"09:00"}`))
		if err != nil || !strings.Contains(out, "Saved ") || len(s.pendingInteractions()) != 0 {
			t.Fatalf("runTool via active segment failed: out=%q err=%v pending=%d", out, err, len(s.pendingInteractions()))
		}
		// Retired segment is refused by Tool and must still require a card on direct runTool.
		if retired := s.Tool(t.Context(), ToolCall{MachineID: "server", SessionID: "lead-1", Name: "schedule_followup", Arguments: json.RawMessage(`{"every":"30m","title":"旧段","prompt":"巡检"}`)}); !retired.IsError {
			t.Fatalf("retired segment should be refused by Tool: %+v", retired)
		}
		requireConsentCardDenied(t, s, "server", "lead-1", "schedule_routine", map[string]any{"title": "旧段例行", "prompt": "巡检", "time": "10:00"})
		if tasks := s.tasksView(t.Context(), nil); len(tasks) != 2 {
			t.Fatalf("expected only the 2 active-segment tasks, got %+v", tasks)
		}
	})
}

// Case 9: Any violated safety precondition (run_if add/edit/clear, push=every,
// inbox=every, Delivery, non-leader, main, outside direction, guest, inbox,
// external watch) MUST keep showing the phone confirmation card.
func TestScheduleConsentResidentLeaderUnsafeRequiresCard(t *testing.T) {
	existingCheck := &routineCheck{RoutineCheckParams: proto.RoutineCheckParams{Command: "test -f /tmp/a", Timeout: proto.RoutineCheckDefaultTimeout}}
	feishuDelivery := map[string]any{"channel": "feishu", "chat_id": "oc_123", "thread_id": "omt_456"}
	cases := []struct {
		name    string
		leaders []string
		session string
		seed    []Task
		setup   func(*testing.T, *Service)
		tool    string
		args    map[string]any
		verify  func(*testing.T, *Service)
	}{
		{name: "routine create with run_if", leaders: []string{"lead-1"}, session: "lead-1", tool: "schedule_routine", args: map[string]any{"title": "带命令", "prompt": "检查", "time": "09:00", "run_if": map[string]any{"command": "test -f /tmp/x"}}},
		{name: "routine edit adding run_if", leaders: []string{"lead-1"}, session: "lead-1", tool: "schedule_routine", seed: []Task{{ID: "rt_1", Title: "巡检", Prompt: "旧", Repeat: repeatDaily, Time: "09:00", Enabled: true, Push: pushAsked}}, args: map[string]any{"id": "rt_1", "run_if": map[string]any{"command": "test -f /tmp/new"}}, verify: func(t *testing.T, s *Service) {
			if got, _ := taskByID(s, "rt_1"); got.RunIf != nil {
				t.Fatalf("denied add run_if mutated task: %+v", got)
			}
		}},
		{name: "routine edit modifying run_if", leaders: []string{"lead-1"}, session: "lead-1", tool: "schedule_routine", seed: []Task{{ID: "rt_1", Title: "巡检", Prompt: "旧", Repeat: repeatDaily, Time: "09:00", Enabled: true, Push: pushAsked, RunIf: existingCheck}}, args: map[string]any{"id": "rt_1", "run_if": map[string]any{"command": "test -f /tmp/b"}}, verify: func(t *testing.T, s *Service) {
			if got, _ := taskByID(s, "rt_1"); got.RunIf == nil || got.RunIf.Command != "test -f /tmp/a" {
				t.Fatalf("denied modify run_if mutated task: %+v", got)
			}
		}},
		{name: "routine edit clearing run_if", leaders: []string{"lead-1"}, session: "lead-1", tool: "schedule_routine", seed: []Task{{ID: "rt_1", Title: "巡检", Prompt: "旧", Repeat: repeatDaily, Time: "09:00", Enabled: true, Push: pushAsked, RunIf: existingCheck}}, args: map[string]any{"id": "rt_1", "run_if": nil}, verify: func(t *testing.T, s *Service) {
			if got, _ := taskByID(s, "rt_1"); got.RunIf == nil || got.RunIf.Command != "test -f /tmp/a" {
				t.Fatalf("denied clear run_if mutated task: %+v", got)
			}
		}},
		{name: "followup push=every", leaders: []string{"lead-1"}, session: "lead-1", tool: "schedule_followup", args: map[string]any{"every": "30m", "title": "吵闹跟进", "prompt": "每次推", "push": "every"}},
		{name: "routine push=every", leaders: []string{"lead-1"}, session: "lead-1", tool: "schedule_routine", args: map[string]any{"title": "吵闹例行", "prompt": "每次推", "time": "09:00", "push": "every"}},
		{name: "scheduleOwn promote keeping default push=every", leaders: []string{"lead-1"}, session: "lead-1", tool: "schedule_followup", seed: []Task{{ID: "fu_once", Title: "一次", Prompt: "检查状态", Repeat: repeatOnce, At: time.Now().Add(-time.Minute), LastRun: time.Now(), MachineID: "server"}}, setup: func(_ *testing.T, s *Service) {
			s.recordRun(ScheduleRun{Kind: "followup", RefID: "fu_once", Status: runOK, MachineID: "server", SessionID: "lead-1"})
		}, args: map[string]any{"at": "30m", "title": "一次", "prompt": "检查状态"}, verify: func(t *testing.T, s *Service) {
			if got, _ := taskByID(s, "fu_once"); got.Repeat != repeatOnce {
				t.Fatalf("denied push=every promote mutated task: %+v", got)
			}
		}},
		{name: "followup inbox=every", leaders: []string{"lead-1"}, session: "lead-1", tool: "schedule_followup", args: map[string]any{"every": "30m", "title": "收件箱", "prompt": "巡检", "push": "asked", "inbox": "every"}},
		{name: "routine inbox=every", leaders: []string{"lead-1"}, session: "lead-1", tool: "schedule_routine", args: map[string]any{"title": "收件箱", "prompt": "巡检", "time": "09:00", "push": "asked", "inbox": "every"}},
		{name: "followup with delivery", leaders: []string{"lead-1"}, session: "lead-1", tool: "schedule_followup", args: map[string]any{"every": "30m", "title": "飞书投递", "prompt": "巡检", "push": "asked", "delivery": feishuDelivery}},
		{name: "routine with delivery", leaders: []string{"lead-1"}, session: "lead-1", tool: "schedule_routine", args: map[string]any{"title": "飞书投递", "prompt": "巡检", "time": "09:00", "push": "asked", "delivery": feishuDelivery}},
		{name: "ordinary non-leader conversation", leaders: []string{"lead-1"}, session: "chat-ordinary", tool: "schedule_followup", args: map[string]any{"every": "30m", "title": "普通对话", "prompt": "巡检", "push": "asked"}},
		{name: "main conversation excluded even if listed in Leaders", leaders: []string{"main-chat"}, session: "main-chat", tool: "schedule_followup", args: map[string]any{"every": "30m", "title": "主对话", "prompt": "巡检", "push": "asked"}},
		{name: "outside direction agent excluded", leaders: []string{"ext-lead"}, session: "ext-lead", tool: "schedule_followup", setup: func(_ *testing.T, s *Service) {
			s.directions.mu.Lock()
			s.directions.loaded, s.directions.m = true, map[string]*direction{"ext-lead": {Outside: &directionOutside{MachineID: "server", SessionID: "ext-lead"}}}
			s.directions.mu.Unlock()
		}, args: map[string]any{"every": "30m", "title": "外部主管", "prompt": "巡检", "push": "asked"}},
		{name: "guest conversation excluded", leaders: []string{"guest-1"}, session: "guest-1", tool: "schedule_followup", setup: func(t *testing.T, s *Service) {
			if err := s.guestSet(t.Context(), "server", "guest-1", nil); err != nil {
				t.Fatal(err)
			}
		}, args: map[string]any{"every": "30m", "title": "访客", "prompt": "巡检", "push": "asked"}},
		{name: "inbox origin excluded", leaders: []string{"inbox-lead"}, session: "inbox-lead", tool: "schedule_followup", setup: func(t *testing.T, s *Service) {
			s.originSet(t.Context(), "server", "inbox-lead", OriginInbox, "msg-1", "")
		}, args: map[string]any{"every": "30m", "title": "收件箱来源", "prompt": "巡检", "push": "asked"}},
		{name: "external watch wake on leader excluded", leaders: []string{"lead-1"}, session: "lead-1", tool: "schedule_followup", setup: func(_ *testing.T, s *Service) {
			now := time.Now()
			s.noteExternalWatchWake("server", "lead-1", "watch_1", now, now)
		}, args: map[string]any{"every": "30m", "title": "外部触发", "prompt": "巡检", "push": "asked"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, f := newLeaderConsentService(t, tc.leaders...)
			setTasks(s, tc.seed...)
			registerLiveSession(s, f, "server", tc.session)
			if tc.setup != nil {
				tc.setup(t, s)
			}
			requireConsentCardDenied(t, s, "server", tc.session, tc.tool, tc.args)
			if tc.verify != nil {
				tc.verify(t, s)
			} else if tasks := s.tasksView(t.Context(), nil); len(tasks) != len(tc.seed) {
				t.Fatalf("denied call mutated tasks: got %+v", tasks)
			}
		})
	}
}
