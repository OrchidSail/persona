package schedule

import (
	"context"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// taskResumeModel is the binding a run that goes on in its own conversation sends. The task's own model and effort
// (its record, its tier, or a launcher fallback's) win; what it leaves unset follows the model picked for that
// conversation (the chat's menu, Switch) before the defaults the execution resolved. Without the pick, a task that
// names no model resumed a conversation pinned to one on the launcher's default instead.
func (c *Component) taskResumeModel(ctx context.Context, machine, sid string, ex TaskExecution, override assistantwire.ModelBinding) assistantwire.ModelBinding {
	pick, picked := c.host.Models().ModelPickOf(ctx, machine, sid)
	return taskResumeBinding(ex, override, pick, picked)
}

// taskResumeBinding is taskResumeModel's choice: task over conversation pick over resolved defaults. A pick for
// another launcher is left alone, since the conversation goes on with the launcher the execution resolved. The
// pick's effort only comes with its model, or when it names the model the run uses anyway or none.
func taskResumeBinding(ex TaskExecution, override assistantwire.ModelBinding, pick models.ModelPick, picked bool) assistantwire.ModelBinding {
	b := assistantwire.ModelBinding{Provider: models.LauncherProvider(ex.Launcher), Model: ex.Model, Effort: ex.Effort}
	if !picked || (pick.Launcher != "" && pick.Launcher != ex.Launcher) {
		return b
	}
	fromPick := false
	if override.Model == "" && pick.Model != "" {
		b.Model, fromPick = pick.Model, true
	}
	if override.Effort == "" && pick.Effort != "" && (fromPick || pick.Model == "" || pick.Model == b.Model) {
		b.Effort = pick.Effort
	}
	return b
}
