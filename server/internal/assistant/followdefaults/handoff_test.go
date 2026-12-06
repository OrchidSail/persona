package followdefaults

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// fakeHost: the defaults name launcher (model gpt-5), kinds says each launcher's kind, and switches records each
// switch begun; busy and refuse are its answer.
type fakeHost struct {
	launcher string
	kinds    map[string]string
	busy     bool
	refuse   error
	switches []string
	logs     []string
}

func (h *fakeHost) Store() Store { return nil }
func (h *fakeHost) Defaults(context.Context, string, string) (string, string, string, bool) {
	return h.launcher, "gpt-5", "high", h.launcher != ""
}
func (h *fakeHost) Kind(_ context.Context, _, launcher string) string { return h.kinds[launcher] }
func (h *fakeHost) Switch(_ context.Context, machine, sid, launcher, model, effort string) (bool, error) {
	if h.busy {
		return true, errors.New("busy")
	}
	if h.refuse != nil {
		return false, h.refuse
	}
	h.switches = append(h.switches, fmt.Sprintf("%s/%s→%s %s %s", machine, sid, launcher, model, effort))
	return false, nil
}
func (h *fakeHost) Logf(format string, args ...any) {
	h.logs = append(h.logs, fmt.Sprintf(format, args...))
}

func newFakeHost(launcher string) *fakeHost {
	return &fakeHost{launcher: launcher, kinds: map[string]string{"claude": "claude", "claude-work": "claude", "codex": "codex"}}
}

var t0 = time.Date(2026, 12, 6, 9, 0, 0, 0, time.UTC)

// On Claude Code with the defaults on Codex, the next message hands the conversation off, with the defaults' model
// only to prepare the target; back on Claude Code, the next message hands it back the same way.
func TestNextHandsOffToTheDefaultsOtherKindAndBack(t *testing.T) {
	var b Book
	h := newFakeHost("codex")
	if l, handedOff := b.Next(t.Context(), h, NewTurn("m1", "main", "claude", "claude", "m1", true), t0); l != "" || !handedOff {
		t.Fatalf("Next = %q, %v; want a handoff", l, handedOff)
	}
	h.launcher = "claude"
	if _, handedOff := b.Next(t.Context(), h, NewTurn("m1", "main", "codex", "codex", "m1", true), t0); !handedOff {
		t.Fatal("not handed back")
	}
	if want := []string{"m1/main→codex gpt-5 high", "m1/main→claude gpt-5 high"}; fmt.Sprint(h.switches) != fmt.Sprint(want) {
		t.Fatalf("switches %v, want %v", h.switches, want)
	}
}

// Defaults of the conversation's own kind are run as they are, with no handoff; a message with nothing in it, or
// defaults that name no launcher or one of an unknown kind, change nothing.
func TestNextHandsOffOnlyAMessageToAnotherKind(t *testing.T) {
	var b Book
	h := newFakeHost("claude-work")
	if l, handedOff := b.Next(t.Context(), h, NewTurn("m1", "main", "claude", "claude", "m1", true), t0); l != "claude-work" || handedOff {
		t.Fatalf("own kind: %q, %v", l, handedOff)
	}
	for name, turn := range map[string]Turn{
		"no content":         NewTurn("m1", "main", "claude", "claude", "m1", false),
		"same launcher":      NewTurn("m1", "main", "codex", "codex", "m1", true),
		"unknown own kind":   NewTurn("m1", "main", "claude", "", "m1", true),
		"unknown kind there": NewTurn("m1", "main", "claude", "claude", "m1", true),
	} {
		h := newFakeHost("codex")
		if name == "unknown kind there" {
			delete(h.kinds, "codex")
		}
		if l, handedOff := b.Next(t.Context(), h, turn, t0); l != "" || handedOff || len(h.switches) != 0 {
			t.Errorf("%s: %q, %v, %v", name, l, handedOff, h.switches)
		}
	}
	if _, handedOff := b.Next(t.Context(), newFakeHost(""), NewTurn("m1", "main", "claude", "claude", "m1", true), t0); handedOff {
		t.Error("handed off with no launcher in the defaults")
	}
}

// A turn under way is not interrupted: the message stays on its agent, nothing is held back, and the next message
// tries again.
func TestNextLeavesABusyConversationForItsNextMessage(t *testing.T) {
	var b Book
	h := newFakeHost("codex")
	h.busy = true
	turn := NewTurn("m1", "main", "claude", "claude", "m1", true)
	if _, handedOff := b.Next(t.Context(), h, turn, t0); handedOff || b.Held("main", "codex", t0) {
		t.Fatal("a busy conversation was handed off or held back")
	}
	h.busy = false
	if _, handedOff := b.Next(t.Context(), h, turn, t0.Add(time.Second)); !handedOff {
		t.Fatal("the next message did not hand off")
	}
}

// A handoff that can't begin leaves the conversation on its agent with the reason logged, and the same target is not
// tried again for RetryAfter; another target is tried at once.
func TestNextHoldsBackAFailedTarget(t *testing.T) {
	var b Book
	h := newFakeHost("codex")
	h.refuse = errors.New("no Codex here ")
	turn := NewTurn("m1", "main-conversation", "claude", "claude", "m1", true)
	if _, handedOff := b.Next(t.Context(), h, turn, t0); handedOff {
		t.Fatal("handed off though refused")
	}
	if len(h.logs) != 1 || !strings.Contains(h.logs[0], "main-con keeps its agent: handing it off to codex failed: no Codex here") {
		t.Fatalf("logs %q", h.logs)
	}
	h.refuse = nil
	if _, handedOff := b.Next(t.Context(), h, turn, t0.Add(RetryAfter-time.Second)); handedOff {
		t.Fatal("the failed target was tried again at once")
	}
	h.kinds["codex-work"] = "codex"
	h.launcher = "codex-work"
	if _, handedOff := b.Next(t.Context(), h, turn, t0.Add(time.Minute)); !handedOff {
		t.Fatal("another target was held back")
	}
	h.launcher = "codex"
	if _, handedOff := b.Next(t.Context(), h, NewTurn("m1", "other", "claude", "claude", "m1", true), t0.Add(time.Minute)); !handedOff {
		t.Fatal("another conversation was held back")
	}
	if _, handedOff := b.Next(t.Context(), h, turn, t0.Add(RetryAfter)); !handedOff {
		t.Fatal("not tried again after RetryAfter")
	}
}

func TestRequestNamesOnlyAHandoffForTheDefaults(t *testing.T) {
	if l, ok := Request(json.RawMessage(`{"launcher":"codex","model":"gpt-5","follows_default":true}`)); !ok || l != "codex" {
		t.Fatalf("Request = %q, %v", l, ok)
	}
	for _, raw := range []string{`{"launcher":"codex"}`, `not json`, ``} {
		if _, ok := Request(json.RawMessage(raw)); ok {
			t.Errorf("Request(%s) took it for a handoff", raw)
		}
	}
}

func TestModelIsTheDefaultsOnlyOnTheirLauncher(t *testing.T) {
	h := newFakeHost("codex")
	if m, e := Model(t.Context(), h, "m1", "main", "codex", "", ""); m != "gpt-5" || e != "high" {
		t.Fatalf("on their launcher: %q %q", m, e)
	}
	if m, e := Model(t.Context(), h, "m1", "main", "claude", "", ""); m != "" || e != "" {
		t.Fatalf("on another launcher: %q %q", m, e)
	}
}
