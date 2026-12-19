package schedule

import (
	"context"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

// A routine that names no model resumes its conversation on the model picked for it, not the launcher's default;
// a routine that names one keeps its own. Effort follows the same order.
func TestTaskResumeBindingPrefersTaskThenConversationPick(t *testing.T) {
	defaults := TaskExecution{Launcher: "claude"}
	pinned := models.ModelPick{MachineID: "mac", Launcher: "claude", Model: "pinned-model", Effort: "medium"}
	for _, tc := range []struct {
		name     string
		ex       TaskExecution
		override assistantwire.ModelBinding
		pick     models.ModelPick
		picked   bool
		want     assistantwire.ModelBinding
	}{
		{"no task model follows the pick", defaults, assistantwire.ModelBinding{}, pinned, true,
			assistantwire.ModelBinding{Provider: "launcher.claude", Model: "pinned-model", Effort: "medium"}},
		{"pick over an inherited default", TaskExecution{Launcher: "claude", Model: "default-model", Effort: "low"}, assistantwire.ModelBinding{}, pinned, true,
			assistantwire.ModelBinding{Provider: "launcher.claude", Model: "pinned-model", Effort: "medium"}},
		{"task model wins", TaskExecution{Launcher: "claude", Model: "task-model", Effort: "high"},
			assistantwire.ModelBinding{Model: "task-model", Effort: "high"}, pinned, true,
			assistantwire.ModelBinding{Provider: "launcher.claude", Model: "task-model", Effort: "high"}},
		{"task model without effort keeps the pick's effort for another model out", TaskExecution{Launcher: "claude", Model: "task-model"},
			assistantwire.ModelBinding{Model: "task-model"}, pinned, true,
			assistantwire.ModelBinding{Provider: "launcher.claude", Model: "task-model"}},
		{"task effort only takes the pick's model", TaskExecution{Launcher: "claude", Effort: "high"},
			assistantwire.ModelBinding{Effort: "high"}, pinned, true,
			assistantwire.ModelBinding{Provider: "launcher.claude", Model: "pinned-model", Effort: "high"}},
		{"effort-only pick", TaskExecution{Launcher: "claude", Model: "default-model"}, assistantwire.ModelBinding{},
			models.ModelPick{MachineID: "mac", Launcher: "claude", Effort: "xhigh"}, true,
			assistantwire.ModelBinding{Provider: "launcher.claude", Model: "default-model", Effort: "xhigh"}},
		{"pick for another launcher is left alone", defaults, assistantwire.ModelBinding{},
			models.ModelPick{MachineID: "mac", Launcher: "codex", Model: "other-model", Effort: "high"}, true,
			assistantwire.ModelBinding{Provider: "launcher.claude"}},
		{"no pick keeps the resolved defaults", TaskExecution{Launcher: "claude", Model: "default-model", Effort: "low"}, assistantwire.ModelBinding{}, models.ModelPick{}, false,
			assistantwire.ModelBinding{Provider: "launcher.claude", Model: "default-model", Effort: "low"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := taskResumeBinding(tc.ex, tc.override, tc.pick, tc.picked); got != tc.want {
				t.Fatalf("taskResumeBinding = %+v, want %+v", got, tc.want)
			}
		})
	}
}

// resumePickModelsHost reads the conversation pick book from the store: no logical conversation holds the pick.
type resumePickModelsHost struct{ busyModelsHost }

func (h *resumePickModelsHost) LogicalPickConversation(context.Context, string, string) (*db.LogicalConversation, error) {
	return nil, nil
}

// The pick taskResumeModel reads is the conversation's own, on its computer, from the kept book.
func TestTaskResumeModelReadsTheConversationPick(t *testing.T) {
	base := platformtest.NewBase(t)
	mem := base.MemStore()
	picks := map[string]models.ModelPick{
		"own-chat":   {MachineID: "mac", Launcher: "claude", Model: "pinned-model", Effort: "medium"},
		"elsewhere":  {MachineID: "other", Launcher: "claude", Model: "elsewhere-model"},
		"other-chat": {MachineID: "mac", Launcher: "claude", Model: "unrelated-model"},
	}
	if err := mem.PutSetting(t.Context(), models.ModelPicksKey, picks); err != nil {
		t.Fatal(err)
	}
	mc := models.New(&resumePickModelsHost{busyModelsHost{store: mem, taskID: "fu_1"}})
	c := NewWithFeatures(&busyScheduleHost{t: t, base: base, models: mc}, nil, nil, nil)
	ex := TaskExecution{Launcher: "claude"}

	if got, want := c.taskResumeModel(t.Context(), "mac", "own-chat", ex, assistantwire.ModelBinding{}),
		(assistantwire.ModelBinding{Provider: "launcher.claude", Model: "pinned-model", Effort: "medium"}); got != want {
		t.Fatalf("routine without a model: %+v, want %+v", got, want)
	}
	own := TaskExecution{Launcher: "claude", Model: "routine-model", Effort: "high"}
	if got, want := c.taskResumeModel(t.Context(), "mac", "own-chat", own, assistantwire.ModelBinding{Model: "routine-model", Effort: "high"}),
		(assistantwire.ModelBinding{Provider: "launcher.claude", Model: "routine-model", Effort: "high"}); got != want {
		t.Fatalf("routine with its own model: %+v, want %+v", got, want)
	}
	if got, want := c.taskResumeModel(t.Context(), "mac", "elsewhere", ex, assistantwire.ModelBinding{}),
		(assistantwire.ModelBinding{Provider: "launcher.claude"}); got != want {
		t.Fatalf("a pick kept for another computer: %+v, want %+v", got, want)
	}
	if got, want := c.taskResumeModel(t.Context(), "mac", "unpicked", ex, assistantwire.ModelBinding{}),
		(assistantwire.ModelBinding{Provider: "launcher.claude"}); got != want {
		t.Fatalf("a conversation without a pick: %+v, want %+v", got, want)
	}
}
