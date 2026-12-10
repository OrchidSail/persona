package node

import (
	"os"
	"path/filepath"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

// The manager's direct prompt profile (orchestration_policy autonomous, assistant/settings/prompt_profile.go) as this
// node applies it to the main conversation and the direction leaders (directRole): its Claude process gets Claude Code's whole built-in tool set and bundled
// skills (claudeAssistantMCPAndToolsFor, assistantCompactionSettings), and the command gate does not ask about a
// program name only an expansion supplies when nothing in the command names a gate or lark-cli (larkCheckOutcome).
// Hooks, the health directory's read denials, credential and privacy refusals, and every other conversation stay as
// they are. Only the manager says which profile a directory has: a directory it has not prepared since this node
// started is standard.

const promptProfileDirect = "direct"

// directBuiltinTools is --tools under the direct profile: every Claude Code built-in tool.
const directBuiltinTools = "default"

// writeSupervisionReference keeps the main conversation's complete supervision policy beside its instructions under
// the direct profile (prompts.SupervisionReferenceFile, which the supervision pointer names), and removes it otherwise.
func writeSupervisionReference(dir, profile, reference string) error {
	path := filepath.Join(dir, prompts.SupervisionReferenceFile)
	if profile == promptProfileDirect && reference != "" {
		return writeIfChanged(path, []byte(reference))
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// directPrompt reports whether the manager last prepared cwd with the direct profile.
func (n *Node) directPrompt(cwd string) bool {
	key := assistantPrepareDir(cwd)
	if key == "" {
		return false
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.assistantPrepared[key].direct
}

// directRole reports whether a conversation with these marks takes the direct profile in a direct directory: the
// main conversation, or a direction leader (the role the manager's supervision policy names). Side chats, the
// background supervisor and task Agents keep the standard launch.
func directRole(isMain bool, role assistantwire.SupervisionRole) bool {
	return isMain || role == assistantwire.SupervisionRoleLeader
}

// directSession reports whether session is the main conversation or a direction leader of a directory under the
// direct profile.
func (n *Node) directSession(session string) bool {
	if n.state == nil || session == "" {
		return false
	}
	st, ok := n.state.get(session)
	return ok && directRole(st.IsMain, st.SupervisionRole) && n.directPrompt(st.Cwd)
}

// directDynamicName reports a command whose only reason for a card is a program name an expansion supplies ($TOOL,
// "$DIR/run"): nothing in it names a gate or lark-cli, it holds no gated or CLI call, and it sets no executable-loading
// environment. Such a command is no different from a script whose code it does not show, which the gate leaves to the
// usual permission flow; under the direct profile's main conversation or a leader the dynamic name is treated the same way.
// held covers what always asks: a gate write, a call past its boundary, the gateway's owner approval, a space, remote
// or guest conversation, and the Inbox.
func directDynamicName(cfg proto.AssistantLark, v larkVerdict, command string, held bool) bool {
	return !held && v.dynamic && v.deny == "" && !v.unparsed && !v.unsure && !v.cliWrite && len(v.calls) == 0 && len(v.unread) == 0 &&
		!v.nonCallMentionsGateOrCLI && !v.executableEnv && !larkCLIRe.MatchString(command) && !textMentionsGateOrCLI(cfg.Gates, command)
}
