package assistant

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

// After a switch, the first message is dispatched to the new segment before its runtime writes a transcript (Claude
// Code needs a few seconds). Reads in that window keep the earlier segments instead of refusing the whole conversation
// with missing_generation / not_found, which clients drew as a failed sync and lost the just-sent message.
func TestFirstTranscriptPendingSegmentReadsEarlierHistory(t *testing.T) {
	for _, mode := range []string{"not_found", "empty"} {
		t.Run(mode, func(t *testing.T) {
			rig := setupZeroTurnPlaceholderRig(t, 6, mode, false)
			ctx := t.Context()
			if err := rig.d.MarkConversationSegmentDispatched(ctx, "server", "side-chat", "seg-two"); err != nil {
				t.Fatal(err)
			}
			c, err := rig.d.LogicalConversation(ctx, "server", "side-chat")
			if err != nil || c == nil {
				t.Fatalf("load logical conversation: %+v %v", c, err)
			}
			active, _ := c.Active()
			if rig.s.isZeroTurnPreparedSegment(ctx, c, active) {
				t.Fatal("a dispatched segment is no zero-turn placeholder; switch decisions must keep refusing it")
			}
			if !rig.s.isFirstTranscriptPendingSegment(ctx, c, active) {
				t.Fatalf("dispatched segment with no observed generation is pending its first transcript: %+v", active)
			}
			page, err := rig.s.logicalHistoryPage(ctx, rig.d, c, historyParams{Turns: 10, LazyImages: true})
			if err != nil {
				t.Fatalf("history read refused while the first transcript is pending: %v", err)
			}
			if len(page.Items) != 2 || page.Items[0].Text != "earlier question" || page.Items[1].Text != "earlier answer" || page.Partial {
				t.Fatalf("unexpected page: %+v", page)
			}
			after := 0
			fwd, err := rig.s.logicalHistoryPage(ctx, rig.d, c, historyParams{After: &after, LazyImages: true})
			if err != nil || len(fwd.Items) != 2 || intValue(fwd.ToSeq) != 6 {
				t.Fatalf("forward read: %+v err=%v", fwd, err)
			}
			raw, handled, err := rig.s.logicalCall(ctx, "server", DeviceSessionItems, json.RawMessage(`{"session_id":"side-chat"}`))
			if !handled || err != nil || !strings.Contains(string(raw), "earlier answer") {
				t.Fatalf("session.items through the logical root: %s handled=%v err=%v", raw, handled, err)
			}
			winReq, _ := json.Marshal(proto.ItemsWindowRequest{SessionID: "side-chat", FromSeq: 1, ThroughSeq: 6, History: c.History})
			winRaw, handled, err := rig.s.logicalCall(ctx, "server", proto.MethodSessionItemsWindow, winReq)
			if !handled || err != nil || !strings.Contains(string(winRaw), "earlier question") {
				t.Fatalf("items window: %s handled=%v err=%v", winRaw, handled, err)
			}
		})
	}
}

// Once the segment's source was observed, a missing transcript is a real loss, not a pending first turn: still refused.
func TestFirstTranscriptPendingNeedsNoObservedGeneration(t *testing.T) {
	rig := setupZeroTurnPlaceholderRig(t, 6, "not_found", false)
	ctx := t.Context()
	if err := rig.d.MarkConversationSegmentDispatched(ctx, "server", "side-chat", "seg-two"); err != nil {
		t.Fatal(err)
	}
	if err := rig.d.ObserveConversationSource(ctx, "server", "prepared-zero-turn", "observed-generation"); err != nil {
		t.Fatal(err)
	}
	c, err := rig.d.LogicalConversation(ctx, "server", "side-chat")
	if err != nil || c == nil {
		t.Fatalf("load logical conversation: %+v %v", c, err)
	}
	active, _ := c.Active()
	if rig.s.isFirstTranscriptPendingSegment(ctx, c, active) {
		t.Fatalf("an observed generation is not a pending first transcript: %+v", active)
	}
	if _, err := rig.s.logicalHistoryPage(ctx, rig.d, c, historyParams{Turns: 10, LazyImages: true}); err == nil {
		t.Fatal("a vanished transcript of an observed segment must still be refused")
	}
}
