package followdefaults

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/textfmt"
)

// Host is what a handoff needs from the manager.
type Host interface {
	// Store is the manager's settings, nil without a database.
	Store() Store
	// Defaults is the launcher conversation sid's defaults name, with their model and effort; false when they name no
	// launcher (an API model, an external adapter) or can't be read.
	Defaults(ctx context.Context, machine, sid string) (launcher, model, effort string, ok bool)
	// Kind is the kind of agent launcher starts on machine (claude, codex…), "" when it can't be told.
	Kind(ctx context.Context, machine, launcher string) string
	// Switch begins the conversation switch of sid to launcher for the defaults it follows: its target segment gets no
	// model of its own (model and effort only prepare it). busy: a turn under way, a queue or another switch.
	Switch(ctx context.Context, machine, sid, launcher, model, effort string) (busy bool, err error)
	Logf(format string, args ...any)
}

// A Turn is the message about to go to a conversation that follows the defaults, and what it runs on now.
type Turn struct {
	machine, sid string
	// launcher and kind are what the conversation runs (its segment's), on the machine named on.
	launcher, kind, on string
	// content: the message says something, rather than asking what it would run on.
	content bool
}

// NewTurn is conversation sid's next message on machine; it runs launcher, an agent of kind, on machine on.
func NewTurn(machine, sid, launcher, kind, on string, content bool) Turn {
	return Turn{machine: machine, sid: sid, launcher: launcher, kind: kind, on: on, content: content}
}

// Next is what turn t runs on, for a conversation that follows the defaults: the defaults' launcher when it is of the
// conversation's own kind, or "" with handedOff when they moved to another kind and its switch began; the message then
// waits in the switch's queue and goes as the new agent's first turn. Otherwise "" and false: it stays on its agent.
// A busy conversation is never interrupted, and is tried again on its next message; a handoff that can't begin is
// logged and held back (RetryAfter).
func (b *Book) Next(ctx context.Context, h Host, t Turn, now time.Time) (launcher string, handedOff bool) {
	l, model, effort, ok := h.Defaults(ctx, t.machine, t.sid)
	if !ok || t.kind == "" || l == t.launcher {
		return "", false
	}
	switch target := h.Kind(ctx, t.on, l); {
	case target == "":
		return "", false
	case target == t.kind:
		return l, false
	case !t.content || b.Held(t.sid, l, now):
		return "", false
	}
	busy, err := h.Switch(ctx, t.machine, t.sid, l, model, effort)
	switch {
	case busy:
		h.Logf("[%s] %s: busy, handing it off to %s on a later message", t.machine, textfmt.Short(t.sid), l)
		return "", false
	case err != nil:
		b.Failed(h, t.sid, l, now, err.Error())
		return "", false
	}
	b.Note(t.sid, l, now, false)
	h.Logf("[%s] %s follows the defaults onto %s: handed off with this message", t.machine, textfmt.Short(t.sid), l)
	return "", true
}

// Model is the model and effort a segment that follows the defaults runs on their launcher: theirs when launcher is
// theirs, else model and effort as given.
func Model(ctx context.Context, h Host, machine, sid, launcher, model, effort string) (string, string) {
	if l, m, e, ok := h.Defaults(ctx, machine, sid); ok && l == launcher {
		return m, e
	}
	return model, effort
}

// Failed logs why conversation sid keeps its agent and holds target back for a while (RetryAfter).
func (b *Book) Failed(h Host, sid, target string, now time.Time, reason string) {
	b.Note(sid, target, now, true)
	h.Logf("assistant: %s keeps its agent: handing it off to %s failed: %s", textfmt.Short(sid), target, strings.TrimSpace(reason))
}

// Request is the launcher of a switch request that is a handoff for the defaults, false for any other request.
func Request(raw json.RawMessage) (string, bool) {
	var p struct {
		Launcher       string `json:"launcher"`
		FollowsDefault bool   `json:"follows_default"`
	}
	if json.Unmarshal(raw, &p) != nil || !p.FollowsDefault {
		return "", false
	}
	return p.Launcher, true
}
