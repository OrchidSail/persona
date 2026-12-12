package assistant

import (
	"context"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/turnrecovery"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// desyncRetryAllowed: a runtime step desync is continued once per input. retries counts the continues sent since
// (carryCounts carries it only from a desync turn, and a stop resets it: the next turn can only come from an input).
func desyncRetryAllowed(c proto.Session, retries int) bool {
	return !runtimeStepDesync(c) || retries < 1
}

// desyncCarries: a desync turn, or a bare 400's, carries the continue count only from a turn of its own kind before
// it, so earlier transient errors of another kind do not use up its continues.
func desyncCarries(c proto.Session, lastWait string) bool {
	if upstreamInvalidArgument(c) {
		return turnrecovery.InvalidArgumentWords(lastWait)
	}
	return !runtimeStepDesync(c) || turnrecovery.DesyncWords(lastWait)
}

func desyncStoppedLine(l i18n.Lang, errText string) string {
	return clip(oneLine(workT(l, "runtime_step_desync_stopped", i18n.Args{"error": errText})), 120)
}

// invalidArgumentRecovers: c's bare 400 is one the manager may continue by itself: only under the autonomous tier
// (personal build; upstream stops every tier on a card). invalidArgumentGoesOn bounds the continues.
func (s *Service) invalidArgumentRecovers(ctx context.Context, c proto.Session) bool {
	return upstreamInvalidArgument(c) && s.autonomousOrchestration(ctx)
}

// invalidArgumentGoesOn: the manager continues c's bare 400 by itself, sent continues for the failed turn so far:
// only the autonomous tier does, and never on another model in a conversation whose model is fixed.
func (s *Service) invalidArgumentGoesOn(ctx context.Context, machine string, c proto.Session, sent int) bool {
	auto := s.autonomousOrchestration(ctx)
	goOn, _ := turnrecovery.InvalidArgumentContinue(auto, sent, auto && sent == 1 && s.invalidArgumentModel(ctx, machine, c) != "")
	return goOn
}

// invalidArgumentModel is the model c's second continue runs on, for that send only (its pick is never changed): another
// healthy model of its launcher; "" when there is none or c's model is fixed (the main conversation, a direction's
// lead, the background supervisor, a model the user picked).
func (s *Service) invalidArgumentModel(ctx context.Context, machine string, c proto.Session) string {
	if p, picked := s.models().ModelPickOf(ctx, machine, c.SessionID); c.Launcher == "" || picked && p.Model != "" ||
		c.ModelPick != nil && c.ModelPick.Model != "" || s.protectedModelConversation(ctx, machine, c.SessionID) {
		return ""
	}
	return s.models().OtherHealthyModel(ctx, machine, c.Launcher, c.QuotaScope(), c.Model, time.Now())
}

func invalidArgumentLine(l i18n.Lang, key, errText string) string {
	return clip(oneLine(strings.TrimSpace(workT(l, key, i18n.Args{"error": errText}))), 120)
}
