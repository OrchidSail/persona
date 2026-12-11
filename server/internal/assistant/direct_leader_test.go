//go:build !assistant_shard || assistant_todo

package assistant

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/supervisionrole"
	"github.com/nwverse/persona/server/internal/prompts"
)

// stableContextRe masks what the fixture varies between runs: the time, random to-do ids and the computers' map order.
var stableContextRe = []*regexp.Regexp{regexp.MustCompile(`(?m)^- (现在|Now|現在)[：:].*$`), regexp.MustCompile(`todo_[0-9a-f]{16}`),
	regexp.MustCompile(`(?m)^- 在线的电脑：(.*)$`)}

func stableContext(text string) string {
	text = stableContextRe[1].ReplaceAllString(stableContextRe[0].ReplaceAllString(text, "- <now>"), "todo_<id>")
	return stableContextRe[2].ReplaceAllStringFunc(text, func(line string) string {
		names := strings.Split(strings.TrimPrefix(line, "- 在线的电脑："), "、")
		slices.Sort(names)
		return "- 在线的电脑：" + strings.Join(names, "、")
	})
}

// The direct prompt profile for direction leaders (docs/assistant/assistant.md "Prompt profiles"). Under every tier a
// leader's system prompt is its complete role policy followed by its direction's notes, byte for byte (never a pointer
// or a file). Under autonomous its per-turn context is the direct one, keeping its role line, the direction's name and
// project status and the owner's rulebooks and decisions. Under guided (which a stored or written model_led now becomes)
// the main conversation's and the leaders' contexts and policies are the bytes the build before this profile rendered
// (testdata/direct_leader, recorded from that build with stableContext; UPDATE_GOLDEN=1 rewrites them).
func TestDirectLeaderProfile(t *testing.T) {
	for _, policy := range []string{orchestrationGuided, orchestrationAutonomous} {
		s, _ := notesEnv(t)
		ctx := context.Background()
		setSettings(t, s, func(v *Settings) { v.Main, v.MachineID, v.OrchestrationPolicy = "conv1", "server", policy })
		if _, _, err := s.setDirectionNotes(ctx, "conv_lead", "Readings: the store build number.\n- Never deploy on Fridays.", nil); err != nil {
			t.Fatal(err)
		}
		parts := s.settings(ctx).supervisionParts(supervisionrole.RoleLeader())
		full := prompts.RenderSupervisionReference(parts)
		notes := prompts.RenderDirectionNotes(s.directionPrompt(ctx, "conv_lead"))
		if got := dispatchedPolicy(t, s, "conv_lead"); parts.Direct || got != full+"\n\n"+notes || !strings.Contains(got, "Never deploy on Fridays.") ||
			strings.Contains(got, prompts.SupervisionReferenceFile) || mustSupervisionInstructions(t, s, ctx, "server", "conv_other") != full {
			t.Fatalf("%s: a leader's policy is not its complete role policy and notes:\n%s", policy, got)
		}
		direct := policy == orchestrationAutonomous
		for _, id := range []string{"conv1", "conv_lead", "conv_other"} {
			text := s.Context(ctx, ContextParams{MachineID: "server", SessionID: id}).Text
			if id != "conv1" && (!strings.HasPrefix(text, "**这是 leader 对话**（主管，方向「") ||
				strings.Contains(text, "需要时用工具查") != direct || strings.Contains(text, "Autonomous tier active")) {
				t.Fatalf("%s %s: not the leader's %v-direct context:\n%s", policy, id, direct, text)
			}
			if id == "conv_lead" && (!strings.Contains(text, "「Weather」") || !strings.Contains(text, "天气 App 的 iOS 和安卓版")) {
				t.Fatalf("%s: leader context lost the direction or its project status:\n%s", policy, text)
			}
			if logged, _ := s.live.profiles.Load(id); id == "conv_lead" && logged != map[bool]string{true: "direct leader", false: "standard leader"}[direct] {
				t.Fatalf("%s: the logged prompt profile is %v", policy, logged)
			}
			if direct {
				for _, kept := range []string{s.leaderRulebooksSection(ctx, "server", id), s.leaderDecisionsSection(ctx, "server", id)} {
					if !strings.Contains(text, kept) {
						t.Fatalf("direct %s context lost the owner's rules or decisions %q", id, kept)
					}
				}
				continue
			}
			got := stableContext(text) + "\n---- supervision_instructions ----\n" + mustSupervisionInstructions(t, s, ctx, "server", id)
			path := filepath.Join("testdata", "direct_leader", policy+"."+id+".golden")
			if os.Getenv("UPDATE_GOLDEN") == "1" {
				_ = os.MkdirAll(filepath.Dir(path), 0o755)
				if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if want, err := os.ReadFile(path); err != nil || got != string(want) {
				t.Fatalf("%s %s differs from the upstream bytes in %s (%v):\n%s", policy, id, path, err, got)
			}
		}
	}
}
