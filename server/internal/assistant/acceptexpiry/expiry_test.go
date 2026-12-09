package acceptexpiry_test

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/acceptexpiry"
)

func TestRetiredOnlyPastTheWindowAfterTheClose(t *testing.T) {
	closed := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		name               string
		asked, closed, now time.Time
		want               bool
	}{
		{"open task", closed.Add(-time.Hour), time.Time{}, closed.Add(30 * 24 * time.Hour), false},
		{"claim in flight", time.Time{}, closed, closed.Add(30 * 24 * time.Hour), false},
		{"just closed", closed.Add(-time.Hour), closed, closed.Add(time.Minute), false},
		{"at the window", closed.Add(-time.Hour), closed, closed.Add(acceptexpiry.Window), false},
		{"past the window", closed.Add(-time.Hour), closed, closed.Add(acceptexpiry.Window + time.Second), true},
		{"asked after the close counts from the ask", closed.Add(3 * 24 * time.Hour), closed, closed.Add(acceptexpiry.Window + time.Hour), false},
		{"asked after the close, past its own window", closed.Add(3 * 24 * time.Hour), closed, closed.Add(10*24*time.Hour + time.Second), true},
	} {
		if got := acceptexpiry.Retired(c.asked, c.closed, c.now); got != c.want {
			t.Errorf("%s: Retired = %v, want %v", c.name, got, c.want)
		}
	}
}
