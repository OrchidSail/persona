package settings

import "strings"

// IsActiveProjectStatus reports whether a KB project's status keeps it active: merged, ignored, done and paused
// projects are not (the self-check's throughput scan reads only active projects' directories).
func IsActiveProjectStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "merged", "ignored", "done", "paused":
		return false
	default:
		return true
	}
}
