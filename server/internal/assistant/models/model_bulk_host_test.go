package models

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// A locked conversation says what it is to the assistant, who locked it and when (#22934).
func TestLockedConversationsSayWhoLockedThemAndWhen(t *testing.T) {
	at := time.Date(2026, 12, 6, 8, 0, 0, 0, time.UTC)
	plain := map[string]ModelPick{
		"main":  {MachineID: "m1", Launcher: "cx", Model: "gpt-5", At: at, Source: assistantwire.ModelPickBySwitch},
		"lead":  {MachineID: "m1", Launcher: "cx", Model: "gpt-5", At: at.Add(-time.Hour), Source: assistantwire.ModelPickByApp},
		"other": {MachineID: "m2", Launcher: "cx", Model: "gpt-5", At: at},
	}
	role := func(sid string) assistantwire.ModelConversationRole {
		return map[string]assistantwire.ModelConversationRole{"main": assistantwire.ModelConversationMain, "lead": assistantwire.ModelConversationSupervisor}[sid]
	}
	title := func(machine, sid string) string { return machine + "/" + sid }
	got := plainPickOverrides(plain, nil, role, title)
	if len(got) != 3 || got[0].SessionID != "lead" || got[1].SessionID != "main" || got[2].SessionID != "other" {
		t.Fatalf("the locks, by session id: %+v", got)
	}
	if g := got[1]; g.Role != assistantwire.ModelConversationMain || g.Source != assistantwire.ModelPickBySwitch || !g.PickedAt.Equal(at) || g.Title != "m1/main" || g.MachineID != "m1" {
		t.Fatalf("the main conversation's lock: %+v", g)
	}
	if g := got[0]; g.Role != assistantwire.ModelConversationSupervisor || g.Source != assistantwire.ModelPickByApp || !g.PickedAt.Equal(at.Add(-time.Hour)) {
		t.Fatalf("the supervisor's lock: %+v", g)
	}
	if g := got[2]; g.Role != "" || g.Source != "" || g.Logical {
		t.Fatalf("a plain conversation's lock: %+v", g)
	}
}
