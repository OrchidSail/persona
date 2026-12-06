package followdefaults

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

type memStore struct {
	raw  map[string]json.RawMessage
	fail bool
}

func (m *memStore) Setting(_ context.Context, key string, out any) (bool, error) {
	if m.fail {
		return false, errors.New("down")
	}
	raw, ok := m.raw[key]
	if !ok {
		return false, nil
	}
	return true, json.Unmarshal(raw, out)
}

func (m *memStore) PutSetting(_ context.Context, key string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if m.raw == nil {
		m.raw = map[string]json.RawMessage{}
	}
	m.raw[key] = raw
	return nil
}

// A mark holds for the conversation, machine and segment it names, survives a restart (a new Book reads it back),
// and goes when dropped.
func TestMarksNameTheirSegment(t *testing.T) {
	ctx, st, now := context.Background(), &memStore{}, time.Unix(1_800_000_000, 0)
	var b Book
	if err := b.SetAll(ctx, st, map[string][2]string{"plain": {"server", ""}, "switched": {"server", "seg-2"}}, now); err != nil {
		t.Fatal(err)
	}
	var again Book
	for _, c := range []struct {
		sid, machine, segment string
		want                  bool
	}{
		{"plain", "server", "", true},
		{"plain", "other", "", false},
		{"switched", "server", "seg-2", true},
		{"switched", "server", "", false},
		{"switched", "server", "seg-3", false},
		{"unknown", "server", "", false},
	} {
		if got := again.On(ctx, st, c.machine, c.sid, c.segment); got != c.want {
			t.Errorf("%s on %s/%q: %v, want %v", c.sid, c.machine, c.segment, got, c.want)
		}
	}
	if err := b.Drop(ctx, st, "plain"); err != nil {
		t.Fatal(err)
	}
	if b.On(ctx, st, "server", "plain", "") {
		t.Fatal("a dropped mark still holds")
	}
}

// An unreadable book marks nothing and refuses to be written over.
func TestUnreadableBookMarksNothing(t *testing.T) {
	ctx, st := context.Background(), &memStore{fail: true}
	var b Book
	if b.On(ctx, st, "server", "plain", "") {
		t.Fatal("an unreadable book marked a conversation")
	}
	if err := b.Set(ctx, st, "plain", "server", "", time.Now()); !errors.Is(err, ErrUnreadable) {
		t.Fatalf("write over an unreadable book: %v", err)
	}
}

// The book keeps at most maxMarks marks, dropping the oldest.
func TestBookDropsTheOldestMarks(t *testing.T) {
	ctx, st, start := context.Background(), &memStore{}, time.Unix(1_800_000_000, 0)
	var b Book
	all := map[string][2]string{}
	for i := range maxMarks {
		all[string(rune('a'+i%26))+time.Duration(i).String()] = [2]string{"server", ""}
	}
	if err := b.SetAll(ctx, st, all, start); err != nil {
		t.Fatal(err)
	}
	if err := b.Set(ctx, st, "newest", "server", "", start.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	marks, _ := b.marks(ctx, st)
	if len(marks) != maxMarks || !b.On(ctx, st, "server", "newest", "") {
		t.Fatalf("%d marks, newest kept %v", len(marks), b.On(ctx, st, "server", "newest", ""))
	}
}

// A failed handoff holds its target back for RetryAfter; another target, or a success, is not held.
func TestFailedHandoffIsHeldForItsTarget(t *testing.T) {
	var b Book
	now := time.Unix(1_800_000_000, 0)
	b.Note("main", "codex", now, true)
	if !b.Held("main", "codex", now.Add(time.Minute)) {
		t.Fatal("a failed target was not held")
	}
	if b.Held("main", "codex-gw", now.Add(time.Minute)) || b.Held("other", "codex", now) {
		t.Fatal("another target or conversation was held")
	}
	if b.Held("main", "codex", now.Add(RetryAfter)) {
		t.Fatal("held past RetryAfter")
	}
	b.Note("main", "codex", now, false)
	if b.Held("main", "codex", now.Add(time.Minute)) {
		t.Fatal("a success did not clear the failure")
	}
}
