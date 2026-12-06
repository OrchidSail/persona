// Package followdefaults keeps which conversations follow the defaults onto another kind of agent
// (docs/assistant/model-config.md "Following the defaults onto another kind of agent"). The main conversation, the
// resident and background supervisors and a scheduled task's conversation follow Model configuration on every message
// (the assistant's sendModel); so does an ordinary conversation Switch all models unlocked, which the book marks. When
// the defaults move to a launcher of another kind of agent, such a conversation is handed off on its next message
// through the conversation switch: the new segment carries no model of its own, and the book marks it instead.
//
// A mark names the segment it was set on ("" for a conversation's first one): a conversation switched by hand later
// runs a segment the mark does not name, and keeps what was picked for it. The book also holds back, for a while, a
// handoff that failed, so a conversation that can't move does not pay for a summary on every message.
//
//persona:layer application
package followdefaults

import (
	"context"
	"errors"
	"maps"
	"sync"
	"time"
)

const (
	// Key is the book's key in the manager's settings (Postgres).
	Key = "assistant.follow_defaults"
	// maxMarks bounds the book as the conversation picks are bounded: the oldest marks go first.
	maxMarks = 512
	// RetryAfter is how long a failed handoff is not tried again for the same target. A move of the defaults to
	// another launcher is another target, tried at once.
	RetryAfter = 30 * time.Minute
)

// ErrUnreadable: the book could not be read, so nothing is written over it.
var ErrUnreadable = errors.New("the conversations following the defaults can't be read")

// Store is where the book is kept: the manager's settings.
type Store interface {
	Setting(ctx context.Context, key string, out any) (bool, error)
	PutSetting(ctx context.Context, key string, v any) error
}

// mark is one conversation's mark as kept, by session id.
type mark struct {
	MachineID string    `json:"machine_id"`
	Segment   string    `json:"segment,omitempty"`
	At        time.Time `json:"at"`
}

type failure struct {
	target string
	at     time.Time
}

// Book is the marks in memory, read from the store once; the zero Book is an empty one not read yet. m is replaced,
// never changed in place, and write is held over the store's write, which readers never wait on.
type Book struct {
	mu     sync.Mutex
	write  sync.Mutex
	loaded bool
	m      map[string]mark

	failMu sync.Mutex
	failed map[string]failure
}

func (b *Book) marks(ctx context.Context, st Store) (map[string]mark, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.loaded {
		return b.m, true
	}
	m := map[string]mark{}
	if st != nil {
		if _, err := st.Setting(ctx, Key, &m); err != nil {
			return nil, false
		}
	}
	if m == nil {
		m = map[string]mark{}
	}
	b.m, b.loaded = m, true
	return m, true
}

// On says whether conversation sid on machine is marked to follow the defaults on segment ("" its first one). An
// unreadable book marks nothing: the conversation then keeps what it runs.
func (b *Book) On(ctx context.Context, st Store, machine, sid, segment string) bool {
	marks, ok := b.marks(ctx, st)
	if !ok {
		return false
	}
	m, had := marks[sid]
	return had && m.MachineID == machine && m.Segment == segment
}

// Set marks conversation sid on machine as following the defaults on segment.
func (b *Book) Set(ctx context.Context, st Store, sid, machine, segment string, at time.Time) error {
	return b.SetAll(ctx, st, map[string][2]string{sid: {machine, segment}}, at)
}

// SetAll marks each conversation (by session id: its machine and segment) as following the defaults.
func (b *Book) SetAll(ctx context.Context, st Store, conversations map[string][2]string, at time.Time) error {
	if len(conversations) == 0 {
		return nil
	}
	return b.update(ctx, st, func(next map[string]mark) bool {
		changed := false
		for sid, where := range conversations {
			if old, had := next[sid]; had && old.MachineID == where[0] && old.Segment == where[1] {
				continue
			}
			next[sid], changed = mark{MachineID: where[0], Segment: where[1], At: at}, true
		}
		return changed
	})
}

// Drop takes conversation sid's mark away.
func (b *Book) Drop(ctx context.Context, st Store, sid string) error {
	return b.update(ctx, st, func(next map[string]mark) bool {
		_, had := next[sid]
		delete(next, sid)
		return had
	})
}

func (b *Book) update(ctx context.Context, st Store, change func(map[string]mark) bool) error {
	if st == nil {
		return ErrUnreadable
	}
	b.write.Lock()
	defer b.write.Unlock()
	cur, ok := b.marks(ctx, st)
	if !ok {
		return ErrUnreadable
	}
	next := maps.Clone(cur)
	if !change(next) {
		return nil
	}
	for len(next) > maxMarks {
		oldest := ""
		for id, m := range next {
			if oldest == "" || m.At.Before(next[oldest].At) {
				oldest = id
			}
		}
		delete(next, oldest)
	}
	if err := st.PutSetting(ctx, Key, next); err != nil {
		return err
	}
	b.mu.Lock()
	b.m = next
	b.mu.Unlock()
	return nil
}

// Held says whether a handoff of conversation sid to target failed within RetryAfter of now.
func (b *Book) Held(sid, target string, now time.Time) bool {
	b.failMu.Lock()
	defer b.failMu.Unlock()
	f, ok := b.failed[sid]
	return ok && f.target == target && now.Sub(f.at) < RetryAfter
}

// Note records how a handoff of conversation sid to target went: a failure holds that target back, a success forgets
// an earlier failure.
func (b *Book) Note(sid, target string, now time.Time, failed bool) {
	b.failMu.Lock()
	defer b.failMu.Unlock()
	if !failed {
		delete(b.failed, sid)
		return
	}
	if b.failed == nil {
		b.failed = map[string]failure{}
	}
	b.failed[sid] = failure{target: target, at: now}
}
