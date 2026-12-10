// Package turnrecovery reads the turn errors an agent runtime vouches for as worth continuing in the same
// conversation, and decides how far the manager goes with them by itself (docs/assistant/agent-work.md "Runtime step
// desync" and "Upstream invalid argument"). It only computes from the words, codes and model rows it is handed; the
// assistant root package reads the session, sends the continue and stores the counts.
//
//persona:layer library
package turnrecovery

import (
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/modelretry"
	"github.com/nwverse/persona/server/internal/proto"
)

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

// desyncError is the start of the runtime's own words for a runtime step desync (#18239; Work.Wait keeps them,
// clipped). Besides the cancelled variant, two agy processes running one conversation end it with the expected step
// already run (got status CORTEX_STEP_STATUS_DONE) or replaced (got CORTEX_STEP_TYPE_PLANNER_RESPONSE).
var desyncError = lazyre.New(`^agent executor error: expected (?:pending )?tool step at index \d+, got (?:status CORTEX_STEP_STATUS_[A-Z_]+|CORTEX_STEP_TYPE_[A-Z_]+)\b`)

// desyncCancelled is the variant where the runtime cancelled the queued steps: only then are tools named as not run.
var desyncCancelled = lazyre.New(`^agent executor error: expected (?:pending )?tool step at index \d+, got status CORTEX_STEP_STATUS_CANCELL?ED\b`)

// notRun is the names of the tool steps that did not run, as the runtime appends them to the error: names only.
var notRun = lazyre.New(`\(not run: ([\w.:-]{1,80}(?:, [\w.:-]{1,80}){0,7})\)$`)

// invalidArgument is the model service's bare HTTP 400 as the Antigravity runtime reports it (its whole message,
// nothing naming a cause), with the tools the runtime cancelled after it when it names them.
var invalidArgument = lazyre.New(`^(?:INVALID_ARGUMENT \(code 400\): )?Request contains an invalid argument\.?(?: \(not run: [\w.:-]{1,80}(?:, [\w.:-]{1,80}){0,7}\))?$`)

// DesyncWords: text is the runtime's words for a runtime step desync.
func DesyncWords(text string) bool { return desyncError.MatchString(strings.TrimSpace(text)) }

// DesyncCollision: the desync is not the cancelled variant, so a step may have run twice or out of order and the
// continuation asks the model to check what already happened before it repeats anything.
func DesyncCollision(text string) bool {
	return DesyncWords(text) && !desyncCancelled.MatchString(strings.TrimSpace(text))
}

// DesyncTools: the tool names the runtime listed as not run, nil when it listed none or the desync is not the
// cancelled variant (a tool another executor ran must never be called not run).
func DesyncTools(text string) []string {
	if !desyncCancelled.MatchString(strings.TrimSpace(text)) {
		return nil
	}
	return notRunTools(text)
}

func notRunTools(text string) []string {
	m := notRun.FindStringSubmatch(strings.TrimSpace(text))
	if m == nil {
		return nil
	}
	return strings.Split(m[1], ", ")
}

// InvalidArgumentWords: text is the runtime's words for the service's bare generic 400 and nothing else.
func InvalidArgumentWords(text string) bool {
	return invalidArgument.MatchString(strings.TrimSpace(text))
}

// UpstreamInvalidArgument: a turn ended on the service's bare generic 400 that its runtime vouches for: the
// structured code, kind transient, and words that say nothing more (a cause in them keeps it the user's).
func UpstreamInvalidArgument(code, kind, text string) bool {
	return code == proto.TurnErrorUpstreamInvalidArgument && kind == proto.TurnErrorTransient && InvalidArgumentWords(text)
}

// InvalidArgumentTools: the tools the runtime named as not run after the refusal, nil when it named none.
func InvalidArgumentTools(text string) []string {
	if !InvalidArgumentWords(text) {
		return nil
	}
	return notRunTools(text)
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
