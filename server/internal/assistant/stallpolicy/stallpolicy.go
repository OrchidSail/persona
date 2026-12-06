// Package stallpolicy is a linked recurring follow-up's stall_policy (schedule_todo.go): whether a no-progress streak
// on its to-do raises the supervisor's no_progress signal and the owner's Change approach / Keep waiting question.
// "" (a tool's "ask") is the default: it raises them. keep_waiting holds both, only while the to-do waits on something
// external (a quota queue, stock, a remote build or release) and only for MaxHold; the streak is still assessed and
// counted, and nothing is marked raised, so the first check after the hold raises as before.
//
//persona:layer library
package stallpolicy

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// The policies a tool names. Ask is stored as "".
const (
	Ask         = "ask"
	KeepWaiting = "keep_waiting"
)

// MaxHold bounds a keep_waiting hold: a to-do quiet this long is raised as without a policy, so a wait that never
// ends still reaches the owner.
const MaxHold = 72 * time.Hour

// ErrNeedsTodo is a policy on a schedule with no to-do to watch: a one-off, or one without todo_id.
var ErrNeedsTodo = errors.New("stall_policy needs a todo_id on a recurring schedule")

// Apply is the stored policy after a tool call gave given (nil: left out) to a task whose policy is cur; linked: the
// task is recurring and has a todo_id. On an error the task keeps cur.
func Apply(cur string, given *string, linked bool) (string, error) {
	next := cur
	if given != nil {
		switch next = strings.TrimSpace(*given); next {
		case "", Ask:
			next = ""
		case KeepWaiting:
		default:
			return cur, fmt.Errorf("stall_policy %q: use \"ask\" (default: a long stall asks the owner) or \"keep_waiting\" (hold that ask while the to-do waits on something external)", next)
		}
	}
	if next != "" && !linked {
		return cur, ErrNeedsTodo
	}
	return next, nil
}

// Quiet is how long a no-progress streak went without anything new: from since, when the evidence its baseline
// compared with was read, to seen, this check's own read (a run sent while the one before it was still being read
// starts before that baseline was read). Zero without a streak.
func Quiet(since, seen time.Time) time.Duration {
	if !since.IsZero() && seen.After(since) {
		return seen.Sub(since)
	}
	return 0
}

// Holds says whether policy holds a streak quiet for quiet: keep_waiting, the to-do waits on something external
// (not on the owner, not on nothing), and quiet is under MaxHold.
func Holds(policy string, external bool, quiet time.Duration) bool {
	return policy == KeepWaiting && external && quiet < MaxHold
}
