package stallpolicy

import (
	"errors"
	"testing"
	"time"
)

func TestHoldsOnlyAnExternalWaitUnderTheCap(t *testing.T) {
	for _, c := range []struct {
		name     string
		policy   string
		external bool
		quiet    time.Duration
		want     bool
	}{
		{"external queue", KeepWaiting, true, 5 * time.Hour, true},
		{"just under the cap", KeepWaiting, true, MaxHold - time.Second, true},
		{"at the cap", KeepWaiting, true, MaxHold, false},
		{"default policy", "", true, time.Hour, false},
		{"owner or no wait", KeepWaiting, false, time.Hour, false},
	} {
		if got := Holds(c.policy, c.external, c.quiet); got != c.want {
			t.Errorf("%s: Holds = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestApply(t *testing.T) {
	str := func(s string) *string { return &s }
	if p, err := Apply("", str(" keep_waiting "), true); err != nil || p != KeepWaiting {
		t.Fatalf("keep_waiting on a linked task: %q %v", p, err)
	}
	if p, err := Apply(KeepWaiting, nil, true); err != nil || p != KeepWaiting {
		t.Fatalf("left out keeps it: %q %v", p, err)
	}
	for _, clear := range []string{Ask, ""} {
		if p, err := Apply(KeepWaiting, str(clear), true); err != nil || p != "" {
			t.Fatalf("%q restores the default: %q %v", clear, p, err)
		}
	}
	if p, err := Apply("", str("forever"), true); err == nil || p != "" {
		t.Fatalf("an unknown policy is refused and changes nothing: %q %v", p, err)
	}
	if p, err := Apply("", str(KeepWaiting), false); !errors.Is(err, ErrNeedsTodo) || p != "" {
		t.Fatalf("keep_waiting without a linked recurring task: %q %v", p, err)
	}
	if p, err := Apply("", nil, false); err != nil || p != "" {
		t.Fatalf("an unlinked task without a policy is fine: %q %v", p, err)
	}
}

func TestQuiet(t *testing.T) {
	base := time.Date(2026, 12, 7, 1, 0, 0, 0, time.UTC)
	if q := Quiet(time.Time{}, base); q != 0 {
		t.Fatalf("no streak: %v", q)
	}
	if q := Quiet(base, base.Add(2*time.Hour)); q != 2*time.Hour {
		t.Fatalf("quiet: %v", q)
	}
	if q := Quiet(base, base.Add(-time.Minute)); q != 0 {
		t.Fatalf("a read before the baseline: %v", q)
	}
}
