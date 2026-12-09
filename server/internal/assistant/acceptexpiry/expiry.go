// Package acceptexpiry says when a closed task's owner round stops waiting (assistant/acceptance.go, acceptAskEnded):
// a "Please verify" or a conclusion that only tells, still unanswered once its task has been closed (by its review or
// the hub's auto-judge) for Window, retires instead of waiting in the owner's lists, the briefing and the snapshot for
// good. An open task's round, so a personal verification (user_check) and any decision still waiting, never retires
// here: only a task's close starts the clock.
//
//persona:layer library
package acceptexpiry

import "time"

// Window is how long a closed task's round keeps waiting for the owner, from the later of its ask and the close: a
// week, as the task's completion report is only made within 7 days of its close.
const Window = 7 * 24 * time.Hour

// Retired says a round asked at asked, on a task closed at closed, has waited past Window at now. A zero asked (a claim
// still going out) or closed (the task is open) never retires.
func Retired(asked, closed, now time.Time) bool {
	if asked.IsZero() || closed.IsZero() {
		return false
	}
	from := closed
	if asked.After(closed) {
		from = asked
	}
	return now.Sub(from) > Window
}
