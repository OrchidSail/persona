package assistant

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/modelbulk"
	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/wireids"
)

type planDirectionKey struct{}

func withPlanDirection(ctx context.Context, dirID string) context.Context {
	return context.WithValue(ctx, planDirectionKey{}, strings.TrimSpace(dirID))
}

func planDirectionFrom(ctx context.Context) string {
	v, _ := ctx.Value(planDirectionKey{}).(string)
	return strings.TrimSpace(v)
}

func (s *Service) directionModelPin(ctx context.Context, dirID string) (assistantwire.DirectionModelPin, bool) {
	return s.models().DirectionModelPin(ctx, dirID)
}

func (s *Service) directionLeadPin(ctx context.Context, sid string) (assistantwire.DirectionModelPin, bool) {
	if !s.isLeader(ctx, sid) {
		return assistantwire.DirectionModelPin{}, false
	}
	return s.directionModelPin(ctx, sid)
}

func (s *Service) directionLeadPick(ctx context.Context, machine, sid string) (models.ModelPick, bool) {
	pin, ok := s.directionLeadPin(ctx, sid)
	if !ok {
		return models.ModelPick{}, false
	}
	pinL, ok := strings.CutPrefix(string(pin.Provider), "launcher.")
	if !ok || pinL == "" {
		return models.ModelPick{}, false
	}
	return models.ModelPick{MachineID: machine, Launcher: pinL, Model: pin.Model, Effort: pin.Effort}, true
}

func (s *Service) callerDirectionID(ctx context.Context, self string) string {
	if s.isLeader(ctx, self) {
		return self
	}
	return ""
}

func (s *Service) planTaskDirectionID(ctx context.Context, t *PlanTask, fallback string) string {
	if t != nil {
		if id := strings.TrimSpace(t.DirectionID); id != "" {
			return id
		}
		if s.isLeader(ctx, t.Supervisor) {
			return t.Supervisor
		}
		for _, tid := range []string{t.TodoID, t.ReuseTodo} {
			if todo, ok := s.todoNow(tid); ok {
				if id := strings.TrimSpace(todo.DirectionID); id != "" {
					return id
				}
				if todo.Supervision != nil && s.isLeader(ctx, todo.Supervision.Supervisor) {
					return todo.Supervision.Supervisor
				}
			}
		}
	}
	if id := planDirectionFrom(ctx); id != "" {
		return id
	}
	if s.isLeader(ctx, fallback) {
		return fallback
	}
	return ""
}

func (s *Service) planTaskDirectionPinned(ctx context.Context, t *PlanTask) bool {
	_, ok := s.directionModelPin(ctx, s.planTaskDirectionID(ctx, t, ""))
	return ok
}

func (s *Service) beginDirectionPinSwitch(ctx context.Context, machine, sid, launcher, model, effort string) (assistantwire.ModelSwitchOperationID, bool, error) {
	epoch := int64(1)
	if st, ok := s.store().(logicalConversationStore); ok {
		if c, err := st.LogicalConversation(ctx, machine, sid); err != nil || (c != nil && c.Switch != nil) {
			return "", err == nil, err
		} else if c != nil {
			epoch = c.Epoch
		}
	}
	opID := "dir-pin-" + randomHex(12)
	_, err := s.beginLogicalSwitch(ctx, machine, sid, logicalSwitchRequest{
		OperationID: opID, ExpectedEpoch: epoch, MachineID: s.logicalExecutionMachine(ctx, machine, sid),
		Launcher: launcher, Model: model, Effort: effort, FollowsDefault: false,
	})
	if err != nil {
		return "", isLogicalRefusal(err, "busy") || errors.Is(err, db.ErrConversationSwitchBusy), err
	}
	return assistantwire.ModelSwitchOperationID(opID), false, nil
}

// markFollowing marks the conversations Switch all models unlocked as following the defaults, each on the segment it
// runs now.
func (s *Service) markFollowing(ctx context.Context, picks []assistantwire.ModelConversationPickOverride) error {
	conversations := map[string][2]string{}
	for _, p := range picks {
		c, err := s.logicalPickConversation(ctx, string(p.MachineID), string(p.SessionID))
		if err != nil {
			return err
		}
		segment := ""
		if c != nil {
			a, _ := c.Active()
			segment = a.ID
		}
		conversations[string(p.SessionID)] = [2]string{string(p.MachineID), segment}
	}
	return s.logical.follow.SetAll(ctx, followHost{s}.Store(), conversations, time.Now())
}

type modelBulkServiceHost struct{ *Service }

var _ models.ModelBulkServiceHost = modelBulkServiceHost{}

func (h modelBulkServiceHost) ConversationTitle(ctx context.Context, machine, sid string) string {
	return h.conversationTitle(ctx, machine, sid)
}

func (h modelBulkServiceHost) ConversationRole(ctx context.Context, sid string) assistantwire.ModelConversationRole {
	cfg := h.settings(ctx)
	switch {
	case sid == cfg.Main:
		return assistantwire.ModelConversationMain
	case slices.Contains(cfg.Leaders, sid):
		return assistantwire.ModelConversationSupervisor
	}
	return ""
}

func (h modelBulkServiceHost) ListScheduledTasks(ctx context.Context) []models.ModelBulkTaskView {
	views := h.schedule().TaskViews(ctx)
	out := make([]models.ModelBulkTaskView, 0, len(views))
	for _, tv := range views {
		out = append(out, models.ModelBulkTaskView{ID: tv.ID, Label: tv.Label})
	}
	return out
}

func (h modelBulkServiceHost) ListDirectionLeadInfos(ctx context.Context) ([]modelbulk.DirectionLeadInfo, error) {
	cfg, providers := h.settings(ctx), h.models().ModelProviders(ctx)
	var ids []string
	for _, id := range cfg.Leaders {
		if id == "" || id == cfg.Main {
			continue
		}
		if d := h.directionOf(id); d != nil && d.Outside != nil {
			continue
		}
		ids = append(ids, id)
	}
	names := h.leaderNames(ctx, ids)
	out := make([]modelbulk.DirectionLeadInfo, 0, len(ids))
	for _, id := range ids {
		m := h.directionMachine(ctx, cfg, id)
		proj := ""
		if d := h.directionOf(id); d != nil {
			proj = d.Project
		}
		var cur assistantwire.ModelBindingSummary
		var eng string
		var busy bool
		if row, ok := h.session(ctx, m, id); ok {
			cur = h.models().BindingSummary(assistantwire.ModelBinding{Provider: models.LauncherProvider(row.Launcher), Model: row.Model, Effort: row.Effort}, providers)
			eng = models.AssistantKind(sessionEngineAgent(row))
			busy = h.conversationSwitchBusy(m, id, row)
		}
		out = append(out, modelbulk.DirectionLeadInfo{
			DirectionID: wireids.ConversationID(id), MachineID: wireids.MachineID(m),
			Name: cmp.Or(names[id], h.conversationTitle(ctx, m, id), short(id)), Project: proj,
			Current: cur, Engine: eng, Busy: busy,
		})
	}
	return out, nil
}

func (h modelBulkServiceHost) ListResidentConversations(ctx context.Context) ([]modelbulk.ResidentConversationInfo, error) {
	cfg, providers := h.settings(ctx), h.models().ModelProviders(ctx)
	var out []modelbulk.ResidentConversationInfo
	add := func(mid, sid, title string, role assistantwire.ModelConversationRole, dirID string) {
		if sid == "" {
			return
		}
		var cur assistantwire.ModelBindingSummary
		var eng string
		var busy bool
		if row, ok := h.session(ctx, mid, sid); ok {
			cur = h.models().BindingSummary(assistantwire.ModelBinding{Provider: models.LauncherProvider(row.Launcher), Model: row.Model, Effort: row.Effort}, providers)
			eng = models.AssistantKind(sessionEngineAgent(row))
			busy = h.conversationSwitchBusy(mid, sid, row)
		}
		if !busy {
			if st, ok := h.store().(logicalConversationStore); ok {
				if c, err := st.LogicalConversation(ctx, mid, sid); err == nil && c != nil && c.Switch != nil {
					busy = true
				}
			}
		}
		out = append(out, modelbulk.ResidentConversationInfo{
			SessionID: wireids.SessionID(sid), MachineID: wireids.MachineID(mid), Title: cmp.Or(title, h.conversationTitle(ctx, mid, sid), short(sid)),
			Role: role, DirectionID: wireids.ConversationID(dirID), Current: cur, Engine: eng, Busy: busy,
		})
	}
	if cfg.Main != "" {
		add(cfg.mainRouteMachine(), cfg.Main, "", assistantwire.ModelConversationMain, "")
	}
	if cfg.BackgroundSupervisor != "" && cfg.BackgroundSupervisor != cfg.Main {
		add(cmp.Or(cfg.BackgroundSupervisorMachineID, cfg.MachineID), cfg.BackgroundSupervisor, "", assistantwire.ModelConversationBackground, "")
	}
	leads, err := h.ListDirectionLeadInfos(ctx)
	if err != nil {
		return nil, err
	}
	for _, l := range leads {
		out = append(out, modelbulk.ResidentConversationInfo{
			SessionID: wireids.SessionID(l.DirectionID), MachineID: l.MachineID, Title: l.Name,
			Role: assistantwire.ModelConversationSupervisor, DirectionID: l.DirectionID,
			Current: l.Current, Engine: l.Engine, Busy: l.Busy,
		})
	}
	return out, nil
}

func (h modelBulkServiceHost) HandoffDirectionPin(ctx context.Context, dirID wireids.ConversationID, machine wireids.MachineID, pin *assistantwire.DirectionModelPin) (assistantwire.DirectionPinHandoffState, assistantwire.ModelSwitchOperationID, error) {
	sid, mid := string(dirID), string(machine)
	_ = h.models().SetModelPick(ctx, sid, nil)
	if pin == nil {
		_ = h.markFollowing(ctx, []assistantwire.ModelConversationPickOverride{{SessionID: wireids.SessionID(sid), MachineID: machine}})
		return assistantwire.DirectionPinHandoffNone, "", nil
	}
	_ = h.logical.follow.Drop(ctx, followHost{h.Service}.Store(), sid)
	pinL, ok := strings.CutPrefix(string(pin.Provider), "launcher.")
	if !ok || pinL == "" {
		return assistantwire.DirectionPinHandoffNone, "", nil
	}
	var ownKind string
	if sess, ok := h.session(ctx, mid, sid); ok {
		ownKind = models.AssistantKind(sess.Agent)
	}
	pinKind := models.AssistantKind(h.models().LauncherAgent(ctx, h.settings(ctx).MachineID, pinL))
	if ownKind == "" || pinKind == "" || ownKind == pinKind || !h.segmentsEnabled(ctx) {
		return assistantwire.DirectionPinHandoffNone, "", nil
	}
	opID, busy, err := h.beginDirectionPinSwitch(ctx, mid, sid, pinL, pin.Model, pin.Effort)
	if busy {
		return assistantwire.DirectionPinHandoffDeferredBusy, "", nil
	}
	if err != nil {
		return assistantwire.DirectionPinHandoffDeferredBusy, "", err
	}
	return assistantwire.DirectionPinHandoffStarted, opID, nil
}

func (h modelBulkServiceHost) TriggerImmediateHandoff(ctx context.Context, machine wireids.MachineID, session wireids.SessionID, launcher, model, effort string) (assistantwire.ModelSwitchOperationID, bool, bool, error) {
	mid, sid := string(machine), string(session)
	epoch := int64(1)
	if st, ok := h.store().(logicalConversationStore); ok {
		if c, err := st.LogicalConversation(ctx, mid, sid); err != nil {
			return "", false, false, err
		} else if c != nil {
			if c.Switch != nil {
				return "", false, true, nil
			}
			epoch = c.Epoch
		}
	}
	opID := "bulk-imm-" + randomHex(12)
	_, err := h.beginLogicalSwitch(ctx, mid, sid, logicalSwitchRequest{
		OperationID: opID, ExpectedEpoch: epoch, MachineID: h.logicalExecutionMachine(ctx, mid, sid),
		Launcher: launcher, Model: model, Effort: effort, FollowsDefault: true,
	})
	if err != nil {
		if isLogicalRefusal(err, "busy") || errors.Is(err, db.ErrConversationSwitchBusy) {
			return "", false, true, nil
		}
		return "", false, false, err
	}
	return assistantwire.ModelSwitchOperationID(opID), false, false, nil
}

func (h modelBulkServiceHost) SwitchOperationState(ctx context.Context, machine wireids.MachineID, session wireids.SessionID, opID assistantwire.ModelSwitchOperationID) (assistantwire.ModelSwitchBatchItemState, string) {
	st, ok := h.store().(logicalSwitchStore)
	if !ok {
		return assistantwire.ModelSwitchBatchRunning, ""
	}
	op, err := st.ConversationSwitch(ctx, string(machine), string(session), string(opID))
	if err != nil || op == nil {
		return assistantwire.ModelSwitchBatchRunning, ""
	}
	switch op.Phase {
	case "activated", "completed", "done":
		return assistantwire.ModelSwitchBatchHandedOff, ""
	case "rejected", "failed", "expired", "cancelled":
		if op.Error == "busy" {
			return assistantwire.ModelSwitchBatchDeferredBusy, op.Error
		}
		return assistantwire.ModelSwitchBatchFailed, op.Error
	default:
		return assistantwire.ModelSwitchBatchRunning, ""
	}
}

func (h modelBulkServiceHost) MarkFollowing(ctx context.Context, picks []assistantwire.ModelConversationPickOverride) error {
	return h.markFollowing(ctx, picks)
}

func (h modelBulkServiceHost) Publish(ctx context.Context) {
	h.publish(ctx)
}
