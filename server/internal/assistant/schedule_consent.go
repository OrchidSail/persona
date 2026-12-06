package assistant

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"time"

	approvalops "github.com/nwverse/persona/server/internal/approval"
	"github.com/nwverse/persona/server/internal/assistant/scheduleconsent"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

const (
	recurringConsentCreate  = "create"
	recurringConsentEdit    = "edit"
	recurringConsentPromote = "promote"
)

// recurringConsentRequest describes a recurring-task creation, edit, or
// one-off promotion that must either be verified as an explicit current-turn
// owner request or be confirmed by the owner on a prepared approval card.
type recurringConsentRequest struct {
	ToolName      string
	MachineID     string
	SessionID     string
	UserRequested bool
	Action        string
	TargetID      string
	TargetTitle   string
	Candidate     Task
	Previous      *Task
	NewRunIf      *routineCheck
}

// hasFirst verifies the very first human message of a brand-new user-opened
// conversation (recorded by Start under firstReplySendID because the first
// transcript line has no client_msg_id; #5200). It succeeds only while no
// subsequent SendParams has been recorded for the session, so a later turn can
// never reuse the first message.
func (h *humanSends) hasFirst(session, text, line string) bool {
	if session == "" || line == "" {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	ids := h.m[session]
	if len(ids) != 1 {
		return false
	}
	sent, ok := ids[firstReplySendID]
	if !ok || sent.words == "" || !sent.matches(text, false, line) {
		return false
	}
	if sent.line == "" {
		sent.line = line
		ids[firstReplySendID] = sent
	}
	return true
}

// recurringCallUnattended reports whether the calling conversation is in an
// unattended or non-owner execution context where direct cardless recurring
// task creation/modification is never permitted.
func (s *Service) recurringCallUnattended(ctx context.Context, machine, session string) bool {
	if machine == "" || session == "" {
		return true
	}
	if s.roundUnderWay(machine, session) || s.cleanRoundSession(session) {
		return true
	}
	if _, waking := s.activeExternalWatchWake(machine, session, time.Now()); waking {
		return true
	}
	if s.handedOver(session) {
		return true
	}
	if s.isInboxAgent(session) || s.isInboxModelCall(ctx, machine, session, "") {
		return true
	}
	if s.isPageRoutineSession(ctx, session) {
		return true
	}
	if s.isGuest(ctx, machine, session) {
		return true
	}
	return false
}

// verifiedOwnerTurnTexts reads the latest turn of (machine, session) and
// returns the hub-vouched owner message texts only when:
//  1. the conversation is user-opened (OriginUser, originByStart, no extension);
//  2. no unattended activity (scheduled round, handover, inbox, page routine,
//     guest) is active before OR after the transcript RPC;
//  3. every non-tool-result user item in the current turn is a hub-vouched owner
//     message with no scheduled/supervision/relay/injected/task/wake provenance.
func (s *Service) verifiedOwnerTurnTexts(ctx context.Context, machine, session string) ([]string, bool) {
	if s.recurringCallUnattended(ctx, machine, session) {
		return nil, false
	}
	if !s.userOpened(ctx, session) {
		return nil, false
	}
	var res struct {
		Items []proto.Item `json:"items"`
	}
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := s.call(cctx, machine, DeviceSessionItems, map[string]any{"session_id": session, "turns": 1, "lazy_images": true}, &res); err != nil {
		return nil, false
	}
	if len(res.Items) == 0 || len(res.Items) >= handoffTurnMost {
		return nil, false
	}
	if scheduledTurn(res.Items) {
		return nil, false
	}
	if first := res.Items[0]; first.Role != "user" || (first.Kind != proto.KindText && first.Kind != proto.KindImage) || first.Queued {
		return nil, false
	}
	var texts []string
	for idx, it := range res.Items {
		if it.Role != "user" || it.Kind == proto.KindToolResult || it.ToolUseID != "" {
			continue
		}
		if it.Source != nil || it.Injected != nil || it.From != "" || it.Task != nil || it.Wake || prompts.ItemSource(it) != nil {
			return nil, false
		}
		line := handoffLine(it.ID)
		if it.Kind == proto.KindImage {
			if !s.humanSent.has(session, it.ClientMsgID, "", true, line) {
				return nil, false
			}
			continue
		}
		if it.Kind != proto.KindText {
			return nil, false
		}
		if it.ClientMsgID != "" {
			if !s.humanSent.has(session, it.ClientMsgID, it.Text, false, line) {
				return nil, false
			}
		} else if idx != 0 || !s.humanSent.hasFirst(session, it.Text, line) {
			return nil, false
		}
		if cleaned := strings.TrimSpace(withoutContext(it.Text)); cleaned != "" {
			texts = append(texts, cleaned)
		}
	}
	// Recheck live unattended activity after the RPC in case a scheduled round
	// or handover began while the transcript still showed an earlier owner turn.
	if s.recurringCallUnattended(ctx, machine, session) {
		return nil, false
	}
	return texts, len(texts) > 0
}

// ownerExplicitlyRequestedRecurring verifies on the server that the current
// call is directly authorized by an explicit owner message in this turn.
// The model's user_requested flag is necessary (to distinguish model-inferred
// proposals) but never sufficient on its own.
func (s *Service) ownerExplicitlyRequestedRecurring(ctx context.Context, req recurringConsentRequest) bool {
	if !req.UserRequested {
		return false
	}
	texts, ok := s.verifiedOwnerTurnTexts(ctx, req.MachineID, req.SessionID)
	if !ok {
		return false
	}
	combined := strings.TrimSpace(strings.Join(texts, "\n"))
	if combined == "" {
		return false
	}
	switch req.Action {
	case recurringConsentCreate, recurringConsentPromote:
		return scheduleconsent.OwnerTextRequestsRecurringCreate(combined, req.Candidate.Cron)
	case recurringConsentEdit:
		return scheduleconsent.OwnerTextRequestsRecurringEdit(combined, req.TargetID, req.TargetTitle, req.Candidate.Cron)
	default:
		return false
	}
}

// allowsDirectRecurring reports whether req may apply without a phone
// confirmation card: either explicitly requested by the owner in this turn, or
// a silent (push=asked) recurring follow-up/routine managed by a resident
// direction lead within the strict safety boundary.
func (s *Service) allowsDirectRecurring(ctx context.Context, req recurringConsentRequest) bool {
	return s.ownerExplicitlyRequestedRecurring(ctx, req) || s.residentLeaderSilentRecurringAllowed(ctx, req)
}

func (s *Service) resolveScheduleConsentCaller(ctx context.Context, machine, session string) (lm, ls, pm, ps string, ok bool) {
	if machine == "" || session == "" {
		return "", "", "", "", false
	}
	if auth, verified := ctx.Value(logicalAuthenticatedKey{}).(logicalAuthenticated); verified &&
		auth.current() && auth.Machine == machine && auth.Session == session {
		return auth.Machine, auth.Session, auth.PhysicalMachine, auth.PhysicalSession, true
	}
	lm, ls, _, err := s.logicalCaller(ctx, machine, session)
	if err != nil {
		return "", "", "", "", false
	}
	return lm, ls, machine, session, true
}

func (s *Service) hasUntrustedScheduleOrigin(ctx context.Context, machine, session string) bool {
	b := &s.origins
	b.mu.Lock()
	defer b.mu.Unlock()
	if !s.originsLocked(ctx) {
		return true
	}
	o := b.m[session]
	if o == nil || (o.MachineID != "" && !s.sameMachine(machine, o.MachineID)) {
		return false
	}
	return o.Ext != "" || o.Origin == OriginInbox || o.Origin == OriginAside || o.Origin == OriginExtension || o.Origin == OriginLarkAgent
}

func (s *Service) scheduleCallerUntrusted(ctx context.Context, pairs ...[2]string) bool {
	now := time.Now()
	var prev [2]string
	for _, p := range pairs {
		m, sid := p[0], p[1]
		if sid == "" || p == prev {
			continue
		}
		prev = p
		if _, guest, err := s.guestOf(ctx, m, sid); err != nil || guest {
			return true
		}
		if s.isInboxAgent(sid) || s.isInboxModelCall(ctx, m, sid, "") {
			return true
		}
		if _, waking := s.activeExternalWatchWake(m, sid, now); waking || s.ownerSubscribedExternalWatch(ctx, m, sid, now) {
			return true
		}
		if s.isPageRoutineSession(ctx, sid) || s.cleanRoundSession(sid) || s.hasUntrustedScheduleOrigin(ctx, m, sid) {
			return true
		}
	}
	return false
}

func (s *Service) residentLeaderSilentRecurringAllowed(ctx context.Context, req recurringConsentRequest) bool {
	lm, ls, pm, ps, resolved := s.resolveScheduleConsentCaller(ctx, req.MachineID, req.SessionID)
	if !resolved {
		return false
	}
	cfg := s.settings(ctx)
	d, known, loaded := s.directionSnapshot(ctx, ls)
	runIfChanged := req.Candidate.RunIf != nil
	if req.Previous != nil {
		runIfChanged = !sameRoutineCheck(req.Previous.RunIf, req.Candidate.RunIf)
	}
	return scheduleconsent.ResidentLeaderSilentAllowed(
		resolved, ls, cfg.Main, cfg.BackgroundSupervisor, cfg.Leaders,
		loaded, known && d.Outside != nil,
		s.scheduleCallerUntrusted(ctx, [2]string{lm, ls}, [2]string{pm, ps}),
		req.Candidate.Push, req.Candidate.Inbox,
		req.Candidate.Delivery != nil, req.NewRunIf != nil, runIfChanged,
	)
}

// taskDefinitionSnapshot captures every user-configurable definition field of a
// Task so no-op detection and stale-edit checks ignore runtime-only timestamps
// (LastRun, LastStatus, etc.) while catching any real schedule/prompt change.
type taskDefinitionSnapshot struct {
	Title              string        `json:"title,omitempty"`
	Prompt             string        `json:"prompt,omitempty"`
	Repeat             string        `json:"repeat,omitempty"`
	Time               string        `json:"time,omitempty"`
	Weekdays           []int         `json:"weekdays,omitempty"`
	Cron               string        `json:"cron,omitempty"`
	EveryMinutes       int           `json:"every_minutes,omitempty"`
	At                 time.Time     `json:"at,omitzero"`
	Enabled            bool          `json:"enabled"`
	Report             bool          `json:"report,omitempty"`
	Push               string        `json:"push,omitempty"`
	Inbox              string        `json:"inbox,omitempty"`
	Until              time.Time     `json:"until,omitzero"`
	RunIf              *routineCheck `json:"run_if,omitempty"`
	FreshEachRun       bool          `json:"fresh_each_run,omitempty"`
	TodoID             string        `json:"todo_id,omitempty"`
	StallPolicy        string        `json:"stall_policy,omitempty"`
	PageID             string        `json:"page_id,omitempty"`
	Tier               string        `json:"tier,omitempty"`
	Delivery           *TaskDelivery `json:"delivery,omitempty"`
	SessionID          string        `json:"session_id,omitempty"`
	PromptSelections   bool          `json:"prompt_selections,omitempty"`
	ExecutionMachineID string        `json:"execution_machine_id,omitempty"`
	Cwd                string        `json:"cwd,omitempty"`
	Launcher           string        `json:"launcher,omitempty"`
	Model              string        `json:"model,omitempty"`
	PermissionMode     string        `json:"permission_mode,omitempty"`
	Effort             string        `json:"effort,omitempty"`
	Space              string        `json:"space,omitempty"`
	Facts              bool          `json:"facts,omitempty"`
	WakeOn             *taskWakeOn   `json:"wake_on,omitempty"`
}

func canonicalTaskDefinition(t Task) []byte {
	at := t.At
	if t.Repeat != repeatOnce {
		// Repeating tasks recompute At on runs and rearm; ignore next-run drift
		// so only real schedule/definition changes mark a task changed or stale.
		at = time.Time{}
	}
	raw, _ := json.Marshal(taskDefinitionSnapshot{
		Title:              t.Title,
		Prompt:             t.Prompt,
		Repeat:             t.Repeat,
		Time:               t.Time,
		Weekdays:           t.Weekdays,
		Cron:               t.Cron,
		EveryMinutes:       t.EveryMinutes,
		At:                 at.UTC(),
		Enabled:            t.Enabled,
		Report:             t.Report,
		Push:               t.Push,
		Inbox:              t.Inbox,
		Until:              t.Until.UTC(),
		RunIf:              t.RunIf,
		FreshEachRun:       t.FreshEachRun,
		TodoID:             t.TodoID,
		StallPolicy:        t.StallPolicy,
		PageID:             t.PageID,
		Tier:               t.Tier,
		Delivery:           t.Delivery,
		SessionID:          t.SessionID,
		PromptSelections:   t.PromptSelections,
		ExecutionMachineID: t.ExecutionMachineID,
		Cwd:                t.Cwd,
		Launcher:           t.Launcher,
		Model:              t.Model,
		PermissionMode:     t.PermissionMode,
		Effort:             t.Effort,
		Space:              t.Space,
		Facts:              t.Facts,
		WakeOn:             t.WakeOn,
	})
	return raw
}

func sameTaskDefinition(a, b Task) bool {
	return bytes.Equal(canonicalTaskDefinition(a), canonicalTaskDefinition(b))
}

func scheduleConsentPushLabel(l i18n.Lang, t Task) string {
	if t.pushesOnlyAsked() {
		return i18n.T(l, "assistant-schedule.consent_push_asked")
	}
	return i18n.T(l, "assistant-schedule.consent_push_every")
}

func scheduleConsentSummary(l i18n.Lang, loc *time.Location, req recurringConsentRequest) string {
	key := "assistant-schedule.consent_create"
	switch req.Action {
	case recurringConsentEdit:
		key = "assistant-schedule.consent_edit"
	case recurringConsentPromote:
		key = "assistant-schedule.consent_promote"
	}
	title := req.Candidate.labelIn(l)
	schedule := ruleText(req.Candidate, loc)
	pushLabel := scheduleConsentPushLabel(l, req.Candidate)
	lines := []string{
		i18n.T(l, key, i18n.Args{"title": title, "schedule": schedule, "push": pushLabel}),
	}
	if promptSummary := clip(oneLine(req.Candidate.Prompt), 160); promptSummary != "" {
		lines = append(lines, i18n.T(l, "assistant-schedule.consent_prompt", i18n.Args{"prompt": promptSummary}))
	}
	if req.NewRunIf != nil && strings.TrimSpace(req.NewRunIf.Command) != "" {
		lines = append(lines, i18n.T(l, "assistant-schedule.consent_run_if", i18n.Args{"command": clip(oneLine(req.NewRunIf.Command), 160)}))
	}
	return strings.Join(lines, "\n")
}

func scheduleConsentToolInput(loc *time.Location, req recurringConsentRequest) json.RawMessage {
	summarize := func(t Task) json.RawMessage {
		var runIf json.RawMessage
		if t.RunIf != nil {
			runIf, _ = canonicalRoutineCheck(t.RunIf)
		}
		var until string
		if !t.Until.IsZero() {
			until = t.Until.In(loc).Format("2006-01-02 15:04")
		}
		return scheduleconsent.MarshalTaskSummary(t.ID, t.label(), ruleText(t, loc), t.Enabled, t.Push, t.Inbox, t.Tier, until, t.Prompt, runIf)
	}
	var prev json.RawMessage
	if req.Previous != nil {
		prev = summarize(*req.Previous)
	}
	return scheduleconsent.FormatToolInput(req.Action, summarize(req.Candidate), prev)
}

// confirmRecurringTask routes an unverified, model-inferred, unattended, or
// cross-turn recurring task change through waitPreparedCard so the owner sees
// a phone confirmation card (75s initial wait, 24h retained card). Nothing is
// written unless the owner explicitly approves.
func (s *Service) confirmRecurringTask(ctx context.Context, req recurringConsentRequest, apply func(context.Context, proto.Resolution) (string, error)) (string, error) {
	l := s.lang(ctx)
	loc := s.location(ctx)
	now := time.Now().UTC()
	replacement := req.MachineID + "\x00" + req.SessionID + "\x00schedule\x00new\x00" + req.Candidate.label() + "\x00" + ruleText(req.Candidate, loc)
	if req.TargetID != "" {
		replacement = req.MachineID + "\x00" + req.SessionID + "\x00schedule\x00" + req.TargetID
	}
	ix := proto.Interaction{
		ID:            "ix_" + randomHex(6),
		MachineID:     req.MachineID,
		SessionID:     req.SessionID,
		Kind:          proto.IxPermission,
		ToolName:      req.ToolName,
		Summary:       scheduleConsentSummary(l, loc, req),
		ToolInput:     scheduleConsentToolInput(loc, req),
		SessionTitle:  "Persona",
		DecisionClass: proto.DecisionDirection,
		CreatedAt:     now,
		ExpiresAt:     now.Add(settingCardWait),
	}
	op := approvalops.Operation{
		Replacement: replacement,
		Denied:      "The owner declined this recurring task change; nothing changed.",
		Unanswered:  prompts.RenderSettingUnanswered(),
		Apply:       apply,
	}
	outcome, err := s.waitPreparedCard(ctx, ix, op)
	return outcome.Text, err
}
