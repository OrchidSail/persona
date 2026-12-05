package assistant

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"slices"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

// A bulk model switch (modelbulk) carries the main conversation and the supervisors of the resident directions along
// through the conversation switch batches here (conversations_switch.go, logical_switch.go): the same durable plan,
// the same per-conversation fences and the same restore_batch_id as a switch someone asks for by name. Task Agents and
// one-off conversations are never part of it.

// bulkConversation is one conversation a bulk switch carries: the main conversation, or a resident direction's
// supervisor, on the machine it runs on.
type bulkConversation struct {
	role    assistantwire.ModelBulkConversationRole
	machine string
	session string
}

// bulkConversations are the main conversation and the supervisors of the resident directions that are still open
// (the same set the idle fresh-segment rotation looks after, auto_fresh_segment.go), each once.
func (s *Service) bulkConversations(ctx context.Context) []bulkConversation {
	cfg := s.settings(ctx)
	var out []bulkConversation
	add := func(role assistantwire.ModelBulkConversationRole, machine, sid string) {
		machine = cmp.Or(machine, cfg.MachineID)
		if machine == "" || sid == "" || slices.ContainsFunc(out, func(c bulkConversation) bool { return c.session == sid }) {
			return
		}
		out = append(out, bulkConversation{role: role, machine: machine, session: sid})
	}
	if cfg.Main != "" {
		add(assistantwire.ModelBulkConversationMain, cfg.mainRouteMachine(), cfg.Main)
	}
	for _, leader := range cfg.Leaders {
		if d := s.directionOf(leader); d != nil && (d.Outside != nil || d.EndedAt != nil) {
			continue
		}
		add(assistantwire.ModelBulkConversationSupervisor, s.directionMachine(ctx, cfg, leader), leader)
	}
	return out
}

// bulkConversationResolver resolves a conversation of list on its own machine, and any other (a restore's) on the
// machine its batch item names.
func (s *Service) bulkConversationResolver(list []bulkConversation) conversationSwitchResolver {
	machines := make(map[string]string, len(list))
	for _, c := range list {
		machines[c.session] = c.machine
	}
	return func(ctx context.Context, machine, id string) (proto.Session, error) {
		if m, ok := machines[id]; ok {
			machine = m
		}
		row, ok := s.session(ctx, machine, id)
		if !ok {
			return proto.Session{}, errors.New("conversation not found")
		}
		row.MachineID = cmp.Or(row.MachineID, machine)
		return row, nil
	}
}

// activeAgentCount counts the task Agents at work on the online computers: what a bulk switch leaves alone.
func (s *Service) activeAgentCount(ctx context.Context) int {
	n := 0
	for _, d := range s.devices(ctx) {
		if !d.Online {
			continue
		}
		rows, err := s.sessions(ctx, d.ID)
		if err != nil {
			continue
		}
		for _, row := range rows {
			if !row.Assistant && row.PaneID != "" && !row.IsDeleted() && (row.State == proto.StateWorking || row.Status == proto.StatusWorking) {
				n++
			}
		}
	}
	return n
}

func (h modelBulkHost) executionSummary(e conversationExecution, providers []ModelProvider) assistantwire.ModelBindingSummary {
	if e.Launcher == "" {
		return assistantwire.ModelBindingSummary{}
	}
	return h.bindingSummary(ModelBinding{Provider: launcherProvider(e.Launcher), Model: e.Model, Effort: e.Effort}, providers)
}

// bulkConversationNow is c as it runs now, for a plan with no target or a refused one.
func (h modelBulkHost) bulkConversationNow(ctx context.Context, c bulkConversation, providers []ModelProvider) assistantwire.ModelBulkConversationChange {
	out := assistantwire.ModelBulkConversationChange{
		ModelBulkConversationRef: assistantwire.ModelBulkConversationRef{MachineID: wireids.MachineID(c.machine), SessionID: wireids.SessionID(c.session)},
		Role:                     c.role,
		Title:                    cmp.Or(h.conversationTitle(ctx, c.machine, c.session), short(c.session)),
		Outcome:                  assistantwire.ModelBulkConversationUnchanged,
	}
	row, ok := h.session(ctx, c.machine, c.session)
	if !ok {
		out.Outcome, out.Reason = assistantwire.ModelBulkConversationRefused, "conversation not found"
		return out
	}
	var logical *db.LogicalConversation
	if st, ok := h.store().(logicalSwitchStore); ok {
		logical, _ = st.LogicalConversation(ctx, c.machine, c.session)
	}
	out.Before = h.executionSummary(conversationExecutionNow(c.machine, row, logical), providers)
	return out
}

// bulkConversationItem is one batch item as the bulk switch shows it; roles names the conversations it carries.
func (h modelBulkHost) bulkConversationItem(ctx context.Context, item conversationSwitchItem, roles map[string]assistantwire.ModelBulkConversationRole, providers []ModelProvider, preview bool) assistantwire.ModelBulkConversationChange {
	out := assistantwire.ModelBulkConversationChange{
		ModelBulkConversationRef: assistantwire.ModelBulkConversationRef{MachineID: wireids.MachineID(item.Machine), SessionID: wireids.SessionID(item.ConversationID)},
		Role:                     roles[item.ConversationID],
		Title:                    cmp.Or(h.conversationTitle(ctx, item.Machine, item.ConversationID), short(item.ConversationID)),
		Before:                   h.executionSummary(item.Before, providers),
		After:                    h.executionSummary(item.Target, providers),
		Outcome:                  assistantwire.ModelBulkConversationOutcome(item.Outcome),
		Phase:                    item.Phase,
		Reason:                   item.Reason,
		Level:                    item.Level,
	}
	if item.Outcome == conversationSwitchRefused {
		return out
	}
	out.LauncherChange = item.Before.Launcher != "" && item.Before.Launcher != item.Target.Launcher
	if preview {
		if h.sameExecutionNow(ctx, item.Before, item.Target) {
			out.Outcome, out.After, out.LauncherChange = assistantwire.ModelBulkConversationUnchanged, out.Before, false
			return out
		}
		out.Level = h.execDecl(ctx).classifySwitch(item.Before, item.Target)
	}
	return out
}

func bulkConversationRoles(list []bulkConversation) map[string]assistantwire.ModelBulkConversationRole {
	roles := make(map[string]assistantwire.ModelBulkConversationRole, len(list))
	for _, c := range list {
		roles[c.session] = c.role
	}
	return roles
}

func bulkConversationArgs(h modelBulkHost, ctx context.Context, target assistantwire.ModelBulkConversationTarget, ids []string) (conversationsSwitchArgs, error) {
	a := conversationsSwitchArgs{ConversationIDs: ids, Machine: h.settings(ctx).MachineID, Launcher: target.Launcher, Model: target.Model, Effort: target.Effort}
	return a, a.validate(false)
}

// PlanBulkConversations previews the switch of the main and resident supervisor conversations to target (a zero
// target lists them as they run). The preview is the conversation switch batch's own, read-only plan.
func (h modelBulkHost) PlanBulkConversations(ctx context.Context, target assistantwire.ModelBulkConversationTarget) ([]assistantwire.ModelBulkConversationChange, int, error) {
	list := h.bulkConversations(ctx)
	active := h.activeAgentCount(ctx)
	out := make([]assistantwire.ModelBulkConversationChange, 0, len(list))
	if len(list) == 0 {
		return out, active, nil
	}
	providers := h.modelProviders(ctx)
	if target.Launcher == "" {
		for _, c := range list {
			out = append(out, h.bulkConversationNow(ctx, c, providers))
		}
		return out, active, nil
	}
	ids := make([]string, 0, len(list))
	for _, c := range list {
		ids = append(ids, c.session)
	}
	a, err := bulkConversationArgs(h, ctx, target, ids)
	if err == nil {
		var report conversationSwitchReport
		if report, err = h.previewConversationSwitches(ctx, a, h.bulkConversationResolver(list)); err == nil {
			roles := bulkConversationRoles(list)
			for _, item := range report.Items {
				out = append(out, h.bulkConversationItem(ctx, item, roles, providers, true))
			}
			return out, active, nil
		}
	}
	// The target itself cannot run a conversation (no such launcher, an unknown model): every conversation says why.
	for _, c := range list {
		item := h.bulkConversationNow(ctx, c, providers)
		item.Outcome, item.Reason = assistantwire.ModelBulkConversationRefused, err.Error()
		out = append(out, item)
	}
	return out, active, nil
}

// SwitchBulkConversations switches the named conversations to target in one conversation switch batch. Only the
// main and resident supervisor conversations can be named; any other is ignored.
func (h modelBulkHost) SwitchBulkConversations(ctx context.Context, target assistantwire.ModelBulkConversationTarget, refs []assistantwire.ModelBulkConversationRef) (assistantwire.ModelBulkConversationsReport, error) {
	list := h.bulkConversations(ctx)
	var chosen []bulkConversation
	for _, c := range list {
		if slices.ContainsFunc(refs, func(r assistantwire.ModelBulkConversationRef) bool { return string(r.SessionID) == c.session }) {
			chosen = append(chosen, c)
		}
	}
	empty := assistantwire.ModelBulkConversationsReport{Settled: true, Conversations: []assistantwire.ModelBulkConversationChange{}}
	if len(chosen) == 0 {
		return empty, nil
	}
	ids := make([]string, 0, len(chosen))
	for _, c := range chosen {
		ids = append(ids, c.session)
	}
	a, err := bulkConversationArgs(h, ctx, target, ids)
	if err != nil {
		return empty, err
	}
	report, _, err := h.executeConversationSwitches(ctx, a, "", h.bulkConversationResolver(chosen), nil)
	if err != nil {
		return empty, err
	}
	return h.bulkConversationsReport(ctx, report, list), nil
}

func (h modelBulkHost) bulkConversationsReport(ctx context.Context, report conversationSwitchReport, list []bulkConversation) assistantwire.ModelBulkConversationsReport {
	roles, providers := bulkConversationRoles(list), h.modelProviders(ctx)
	out := assistantwire.ModelBulkConversationsReport{
		BatchID:       assistantwire.ModelConversationBatchID(report.BatchID),
		RestoreOf:     assistantwire.ModelConversationBatchID(report.RestoreOf),
		Settled:       report.Settled,
		Conversations: make([]assistantwire.ModelBulkConversationChange, 0, len(report.Items)),
	}
	for _, item := range report.Items {
		out.Conversations = append(out.Conversations, h.bulkConversationItem(ctx, item, roles, providers, false))
	}
	return out
}

// BulkConversationBatch reports a conversation switch batch as it stands, settling what is due first.
func (h modelBulkHost) BulkConversationBatch(ctx context.Context, batch assistantwire.ModelConversationBatchID) (assistantwire.ModelBulkConversationsReport, error) {
	report, err := h.conversationSwitchStatus(ctx, string(batch), nil)
	if err != nil {
		return assistantwire.ModelBulkConversationsReport{}, err
	}
	return h.bulkConversationsReport(ctx, report, h.bulkConversations(ctx)), nil
}

// RestoreBulkConversations switches a batch's conversations back with restore_batch_id: each is fenced on the
// settings the batch left it on, so one changed since keeps its newer settings and is reported refused.
func (h modelBulkHost) RestoreBulkConversations(ctx context.Context, batch assistantwire.ModelConversationBatchID) (assistantwire.ModelBulkConversationsReport, error) {
	a := conversationsSwitchArgs{RestoreBatchID: string(batch)}
	if err := a.validate(false); err != nil {
		return assistantwire.ModelBulkConversationsReport{}, err
	}
	report, _, err := h.executeConversationSwitches(ctx, a, "", h.bulkConversationResolver(nil), nil)
	if err != nil {
		return assistantwire.ModelBulkConversationsReport{}, err
	}
	return h.bulkConversationsReport(ctx, report, h.bulkConversations(ctx)), nil
}

// LinkRollbackConversations notes batch on rollback point id, which the same bulk switch pushed, so the rollback list
// can say which conversations went with it. A point already rolled away is left as it is.
func (h modelBulkHost) LinkRollbackConversations(ctx context.Context, id assistantwire.ModelRollbackID, batch assistantwire.ModelConversationBatchID) error {
	h.models.mu.Lock()
	defer h.models.mu.Unlock()
	state, err := h.readModelProfileState(ctx)
	if err != nil {
		return err
	}
	stack := state.rollbackStack()
	i := findRollbackIndex(stack, string(id))
	if i < 0 {
		return nil
	}
	stack[i].ConversationBatch = string(batch)
	state.setRollbacks(stack)
	return h.putModelProfileSettings(ctx, map[string]any{modelProfileStateKey: state})
}

// ConversationBatchStatus is the HTTP status of a conversation switch batch error.
func (h modelBulkHost) ConversationBatchStatus(err error) int {
	switch {
	case errors.Is(err, errConversationSwitchBatchNotFound):
		return http.StatusNotFound
	case errors.Is(err, errConversationSwitchInvalid):
		return http.StatusBadRequest
	}
	return http.StatusInternalServerError
}
