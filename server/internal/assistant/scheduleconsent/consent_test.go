package scheduleconsent_test

import (
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/scheduleconsent"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

type leaderSilentCase struct {
	callerResolved   bool
	logicalSessionID string
	mainSessionID    string
	backgroundID     string
	leaders          []string
	directionLoaded  bool
	outsideDirection bool
	untrustedSource  bool
	push             string
	inbox            string
	hasDelivery      bool
	hasNewRunIf      bool
	runIfChanged     bool
}

func baseLeaderSilentCase() leaderSilentCase {
	return leaderSilentCase{
		callerResolved:   true,
		logicalSessionID: "lead-1",
		mainSessionID:    "main-1",
		backgroundID:     "bg-1",
		leaders:          []string{"lead-1", "lead-2"},
		directionLoaded:  true,
		outsideDirection: false,
		untrustedSource:  false,
		push:             assistantwire.PushAsked,
		inbox:            scheduleconsent.InboxOff,
		hasDelivery:      false,
		hasNewRunIf:      false,
		runIfChanged:     false,
	}
}

func TestResidentLeaderSilentAllowed(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*leaderSilentCase)
		want   bool
	}{
		{"resident leader silent push=asked inbox=off allowed", func(*leaderSilentCase) {}, true},
		{"resident leader silent push=asked inbox=worthy allowed", func(c *leaderSilentCase) { c.inbox = scheduleconsent.InboxWorthy }, true},
		{"unresolved caller denied", func(c *leaderSilentCase) { c.callerResolved = false }, false},
		{"empty logical session denied", func(c *leaderSilentCase) { c.logicalSessionID = "" }, false},
		{"ordinary non-leader conversation denied", func(c *leaderSilentCase) { c.logicalSessionID = "chat-ordinary" }, false},
		{"main conversation denied even if present in Leaders", func(c *leaderSilentCase) {
			c.logicalSessionID = "main-1"
			c.leaders = append(c.leaders, "main-1")
		}, false},
		{"background supervisor denied even if present in Leaders", func(c *leaderSilentCase) {
			c.logicalSessionID = "bg-1"
			c.leaders = append(c.leaders, "bg-1")
		}, false},
		{"direction store unreadable fails closed", func(c *leaderSilentCase) { c.directionLoaded = false }, false},
		{"outside coding agent direction denied", func(c *leaderSilentCase) { c.outsideDirection = true }, false},
		{"untrusted source denied", func(c *leaderSilentCase) { c.untrustedSource = true }, false},
		{"push empty (every) denied", func(c *leaderSilentCase) { c.push = "" }, false},
		{"push literal every denied", func(c *leaderSilentCase) { c.push = "every" }, false},
		{"new run_if command denied", func(c *leaderSilentCase) { c.hasNewRunIf = true }, false},
		{"modified or cleared run_if denied", func(c *leaderSilentCase) { c.runIfChanged = true }, false},
		{"external delivery enabled denied", func(c *leaderSilentCase) { c.hasDelivery = true }, false},
		{"inbox every denied", func(c *leaderSilentCase) { c.inbox = scheduleconsent.InboxEvery }, false},
		{"unknown inbox mode fails closed", func(c *leaderSilentCase) { c.inbox = "always" }, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := baseLeaderSilentCase()
			tc.mutate(&c)
			got := scheduleconsent.ResidentLeaderSilentAllowed(
				c.callerResolved, c.logicalSessionID, c.mainSessionID, c.backgroundID, c.leaders,
				c.directionLoaded, c.outsideDirection, c.untrustedSource,
				c.push, c.inbox, c.hasDelivery, c.hasNewRunIf, c.runIfChanged,
			)
			if got != tc.want {
				t.Fatalf("ResidentLeaderSilentAllowed(%+v) = %v, want %v", c, got, tc.want)
			}
		})
	}
}

func TestOwnerTextRequestsRecurring(t *testing.T) {
	if !scheduleconsent.OwnerTextRequestsRecurringCreate("每天早上9点帮我发早报", "") {
		t.Fatal("expected Chinese daily create match")
	}
	if !scheduleconsent.OwnerTextRequestsRecurringCreate("Run checks at 0 9 * * 1-5", "0 9 * * 1-5") {
		t.Fatal("expected explicit cron match")
	}
	if scheduleconsent.OwnerTextRequestsRecurringCreate("帮我看看这个 PR 进展怎么样", "") {
		t.Fatal("unexpected create match on non-recurring request")
	}
	if !scheduleconsent.OwnerTextRequestsRecurringEdit("把早报改成每天 08:30", "rt_1", "每日早报", "") {
		t.Fatal("expected Chinese edit match")
	}
	if scheduleconsent.OwnerTextRequestsRecurringEdit("今天早报收到了，内容不错", "rt_1", "每日早报", "") {
		t.Fatal("unexpected edit match without edit verb")
	}
	if !scheduleconsent.HasEditAction("resume the watch") || scheduleconsent.HasEditAction("check the status") {
		t.Fatal("HasEditAction classification mismatch")
	}
}
