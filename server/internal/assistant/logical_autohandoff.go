package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/followdefaults"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/conversationlog"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/textfmt"
)

// A conversation that follows the defaults is handed off when they move to another kind of agent
// (followdefaults, docs/assistant/model-config.md "Following the defaults onto another kind of agent"):
// not when the defaults change, but on its next message, through the conversation switch (beginLogicalSwitch). The
// message waits in the switch's queue and goes as the new agent's first turn, with the summary. A turn under way is
// never interrupted: a busy conversation keeps its agent for this message and tries again on the next one. A handoff
// that can't begin, or that ends refused or out of time, leaves the conversation on its agent with the message
// delivered there as before, and its reason in the log; it is not tried again for the same target for a while.

// followedDefaults is the launcher conversation sid follows the defaults onto, with the model and effort they set;
// false when they name no launcher (an API model, an external adapter) or can't be read.
func (s *Service) followedDefaults(ctx context.Context, machine, sid string) (launcher, model, effort string, ok bool) {
	b, err := s.resolveModel(ctx, s.conversationModelPurpose(ctx, machine, sid))
	if err != nil {
		return "", "", "", false
	}
	name, isLauncher := strings.CutPrefix(b.Provider, "launcher.")
	if !isLauncher || name == "" || proto.IsExternalLauncher(name) {
		return "", "", "", false
	}
	return name, b.Model, b.Effort, true
}

// followLauncherKind is the kind of agent launcher runs on machine, "" when it can't be told.
func (s *Service) followLauncherKind(ctx context.Context, machine, launcher string) string {
	return assistantKind(s.launcherAgent(withUnhidden(ctx, launcher), machine, launcher))
}

// messageHasContent: p is a message with something to say, not a question about what one would run on.
func messageHasContent(p map[string]any) bool {
	text, _ := p["text"].(string)
	return hasOwnerMessageContent(text, p["images"])
}

// handOffFirstSegment hands off conversation sid, on its first segment and following the defaults, when they run
// another kind of agent than it does. It reports whether the switch began.
func (s *Service) handOffFirstSegment(ctx context.Context, machine, sid string) bool {
	row, known := s.session(ctx, machine, sid)
	if !known || row.SourceKind == proto.SourceRuntime || proto.IsExternalLauncher(row.Launcher) {
		return false
	}
	own := assistantKind(sessionEngineAgent(row))
	launcher, model, effort, ok := s.followedDefaults(ctx, machine, sid)
	if !ok || own == "" {
		return false
	}
	target := s.followLauncherKind(ctx, s.logicalExecutionMachine(ctx, machine, sid), launcher)
	if target == "" || target == own {
		return false
	}
	return s.autoHandoff(ctx, machine, sid, launcher, model, effort)
}

// autoHandoff begins the switch of conversation sid to launcher for the defaults it follows: its target segment gets
// no model of its own and is marked as following them once it takes over (followDefaultsActivated).
func (s *Service) autoHandoff(ctx context.Context, machine, sid, launcher, model, effort string) bool {
	if !s.segmentsEnabled(ctx) {
		return false
	}
	now := time.Now()
	if s.logical.follow.Held(sid, launcher, now) {
		return false
	}
	epoch := int64(1)
	if st, ok := s.store().(logicalConversationStore); ok {
		c, err := st.LogicalConversation(ctx, machine, sid)
		if err != nil {
			s.logf("[%s] %s: hand off to %s: %v", machine, short(sid), launcher, err)
			return false
		}
		if c != nil {
			epoch = c.Epoch
		}
	}
	req := logicalSwitchRequest{
		OperationID: "follow-defaults-" + randomHex(12), ExpectedEpoch: epoch, MachineID: s.logicalExecutionMachine(ctx, machine, sid),
		Launcher: launcher, Model: model, Effort: effort, FollowsDefault: true,
	}
	if _, err := s.beginLogicalSwitch(ctx, machine, sid, req); err != nil {
		if isLogicalRefusal(err, "busy") || errors.Is(err, db.ErrConversationSwitchBusy) {
			// A turn under way, a queue or a switch already going: this message stays on the agent, the next tries.
			s.logf("[%s] %s: busy, handing it off to %s on a later message", machine, short(sid), launcher)
			return false
		}
		s.autoHandoffFailed(sid, launcher, now, err)
		return false
	}
	s.logical.follow.Note(sid, launcher, now, false)
	s.logf("[%s] %s follows the defaults onto %s: handed off with this message", machine, short(sid), launcher)
	return true
}

// followDefaultsRequest is op's request when it is a handoff for the defaults (autoHandoff).
func followDefaultsRequest(op *db.ConversationSwitch) (logicalSwitchRequest, bool) {
	var p logicalSwitchRequest
	if op == nil || clearIntent(op) != nil || json.Unmarshal(op.Request, &p) != nil || !p.FollowsDefault {
		return p, false
	}
	return p, true
}

// followDefaultsActivated marks the segment a handoff for the defaults activated as following them.
func (s *Service) followDefaultsActivated(ctx context.Context, c *db.LogicalConversation, op *db.ConversationSwitch) {
	if _, ok := followDefaultsRequest(op); !ok || c == nil {
		return
	}
	a, ok := c.Active()
	if !ok {
		return
	}
	if err := s.logical.follow.Set(context.WithoutCancel(ctx), s.followStore(), c.SessionID, c.MachineID, a.ID, time.Now()); err != nil {
		s.logf("[%s] %s: mark its new segment as following the defaults: %v", c.MachineID, short(c.SessionID), err)
	}
}

// followDefaultsEnded records a handoff for the defaults that ended without taking over: the conversation stays on
// its agent, where its queued messages go, and the target is held back for a while.
func (s *Service) followDefaultsEnded(c *db.LogicalConversation, op *db.ConversationSwitch, reason string) {
	p, ok := followDefaultsRequest(op)
	if !ok || c == nil {
		return
	}
	s.autoHandoffFailed(c.SessionID, p.Launcher, time.Now(), errors.New(reason))
}

// followDefaultsSegment is the launcher a segment that follows the defaults runs this message on, when nothing was
// picked for it: the defaults' launcher of its own kind, or its own after a handoff to another kind began (true) or
// could not. A segment the defaults don't mark keeps its own (pinned).
func (s *Service) followDefaultsSegment(ctx context.Context, machine, sid string, a conversationlog.Segment, p map[string]any) (launcher string, handedOff bool) {
	if a.Model != "" || a.Effort != "" || !s.followsDefaultsOn(ctx, machine, sid, a.ID) {
		return "", false
	}
	l, model, effort, ok := s.followedDefaults(ctx, machine, sid)
	own := proto.AssistantEngineKind(a.Engine)
	if !ok || l == a.Launcher || own == "" || strings.Contains(a.Engine, "|") {
		return "", false
	}
	switch target := s.followLauncherKind(ctx, a.MachineID, l); {
	case target == "":
		return "", false
	case target == own:
		return l, false
	case messageHasContent(p):
		return "", s.autoHandoff(ctx, machine, sid, l, model, effort)
	}
	return "", false
}

// followedSegmentModel is the model and effort a segment's queued input runs: its own, or, for a segment that follows
// the defaults on their launcher, theirs.
func (s *Service) followedSegmentModel(ctx context.Context, machine, sid string, a conversationlog.Segment) (string, string) {
	if a.Model != "" || a.Effort != "" || !s.followsDefaultsOn(ctx, machine, sid, a.ID) {
		return a.Model, a.Effort
	}
	if l, model, effort, ok := s.followedDefaults(ctx, machine, sid); ok && l == a.Launcher {
		return model, effort
	}
	return a.Model, a.Effort
}

// followStore is the manager's settings, where the book of conversations following the defaults is kept.
func (s *Service) followStore() followdefaults.Store {
	if st := s.store(); st != nil {
		return st
	}
	return nil
}

// followsDefaultsOn: conversation sid on machine is marked to follow the defaults on segment ("" its first one).
func (s *Service) followsDefaultsOn(ctx context.Context, machine, sid, segment string) bool {
	return s.logical.follow.On(ctx, s.followStore(), machine, sid, segment)
}

// autoHandoffFailed logs why conversation sid keeps its agent and holds target back (followdefaults.RetryAfter).
func (s *Service) autoHandoffFailed(sid, target string, now time.Time, err error) {
	s.logical.follow.Note(sid, target, now, true)
	s.logf("assistant: %s keeps its agent: handing it off to %s failed: %s", textfmt.Short(sid), target, strings.TrimSpace(err.Error()))
}

// markFollowing marks the conversations Switch all models unlocked as following the defaults, each on the segment it
// runs now.
func (s *Service) markFollowing(ctx context.Context, picks []assistantwire.ModelConversationPickOverride) error {
	conversations := map[string][2]string{}
	for _, p := range picks {
		machine, sid, segment := string(p.MachineID), string(p.SessionID), ""
		c, err := s.logicalPickConversation(ctx, machine, sid)
		if err != nil {
			return err
		}
		if c != nil {
			if a, ok := c.Active(); ok && a.Ordinal > 1 {
				segment = a.ID
			}
		}
		conversations[sid] = [2]string{machine, segment}
	}
	return s.logical.follow.SetAll(ctx, s.followStore(), conversations, time.Now())
}
