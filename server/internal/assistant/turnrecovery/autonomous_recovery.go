package turnrecovery

import (
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/modelretry"
	"github.com/nwverse/persona/server/internal/proto"
)

// The autonomous tier's bounded recovery of the service's bare generic 400 (docs/assistant/agent-work.md "Upstream
// invalid argument"): once on the same model, then once on another healthy model of the same launcher. Every other
// tier stops on the card the words above give it.

var (
	// userErrorStatus: HTTP statuses a "Continue" cannot fix: a bad request (400), sign-in or permission (401, 403),
	// a request too large (413).
	userErrorStatus = lazyre.New(`\b(400|401|403|413)\b`)
	// userErrorWords: the auth and image-limit words shared with the node's failed-turn check
	// (assistantwire.AuthErrorWords, #4669; assistantwire.ImageLimitErrorWords, #13045), then a request the service
	// refuses as it is, a context too long, an interrupt.
	userErrorWords = append(append(slices.Clone(assistantwire.AuthErrorWords), assistantwire.ImageLimitErrorWords...),
		"invalid_request_error", "invalid request", "prompt is too long", "context length", "context window", "context_length_exceeded",
		"maximum context", "too many tokens",
		"interrupted by user", "request was aborted", "aborted by user", "user aborted")
)

// UserErrorWords: the words say the user must fix something (a status or words a "Continue" cannot fix).
func UserErrorWords(text string) bool {
	t := strings.ToLower(text)
	return userErrorStatus.MatchString(t) || slices.ContainsFunc(userErrorWords, func(w string) bool { return strings.Contains(t, w) })
}

// TransientWords: a model API error worth a "Continue" (the service failed for a moment), not one the user must fix
// (sign-in, key, the model picked, a request the service refuses as it is, a context too long, an interrupt). What the
// user must fix wins when the text says both.
func TransientWords(text string) bool {
	return proto.UnrecoverableTurnErrorCode(text) == "" && !UserErrorWords(text) && modelretry.Temporary(text)
}

// InvalidArgumentTools: the tools the runtime named as not run after the refusal, nil when it named none.
func InvalidArgumentTools(text string) []string {
	text = strings.TrimSpace(text)
	if !InvalidArgumentWords(text) {
		return nil
	}
	if m := notRun.FindStringSubmatch(text); m != nil {
		return strings.Split(m[1], ", ")
	}
	return nil
}

// MaxInvalidArgumentContinues is the hard bound of continues for one failed turn: one on the same model, then one on
// another model.
const MaxInvalidArgumentContinues = 2

// InvalidArgumentContinue is the recovery for a bare generic 400 given the tier (only autonomous recovers by itself),
// the continues already sent for the failed turn, and whether the conversation may run another model for one turn
// (not when its model is fixed: a direction's lead, the main conversation, a model the user picked). goOn false: no
// continue, the error is shown and the apps offer switching the model and retrying. otherModel: the continue runs on
// another healthy model of the same launcher, named on that send only; else on the model the conversation runs.
func InvalidArgumentContinue(autonomous bool, sent int, mayOtherModel bool) (goOn, otherModel bool) {
	switch {
	case !autonomous:
		return false, false
	case sent <= 0:
		return true, false
	case sent == 1 && mayOtherModel:
		return true, true
	}
	return false, false
}

// PickOtherModel is the id of the first model in rows other than current that is not unusable (cooling down after a
// capacity shortage, out of quota), the launcher's default first; "" when there is none. A row the user typed in
// (Custom) is never taken: nothing says it runs.
func PickOtherModel(current string, rows []proto.AgentModel, unusable func(id string) bool) string {
	current = strings.ToLower(strings.TrimSpace(proto.TrimModelWindow(current)))
	same := func(m proto.AgentModel) bool {
		if current == "" {
			return m.Default
		}
		ids := append([]string{m.ID, m.Resolved}, m.Aliases...)
		return slices.ContainsFunc(ids, func(id string) bool {
			return id != "" && strings.EqualFold(proto.TrimModelWindow(strings.TrimSpace(id)), current)
		})
	}
	ordered := slices.Clone(rows)
	slices.SortStableFunc(ordered, func(a, b proto.AgentModel) int {
		switch {
		case a.Default == b.Default:
			return 0
		case a.Default:
			return -1
		}
		return 1
	})
	for _, m := range ordered {
		if m.ID == "" || m.Custom || same(m) || unusable != nil && unusable(m.ID) {
			continue
		}
		return m.ID
	}
	return ""
}
