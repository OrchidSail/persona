package node

import (
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

// assistant.prepare with the direct profile marks the directory and writes the main conversation's complete
// supervision policy beside its instructions; a standard prepare takes both back.
func TestDirectPromptPrepareTracksTheProfile(t *testing.T) {
	t.Setenv("PERSONA_SKILLS_DIR", t.TempDir())
	t.Setenv("PERSONA_PLUGIN_SKILLS_DIR", t.TempDir())
	n, _ := testNode(t)
	n.dir, n.bin, n.logger = t.TempDir(), "/opt/example/personad", log.New(io.Discard, "", 0)
	prepare := func(params map[string]any) string {
		t.Helper()
		out, err := n.handle(t.Context(), "assistant.prepare", mustJSON(params))
		if err != nil {
			t.Fatal(err)
		}
		return out.(map[string]any)["cwd"].(string)
	}
	params := map[string]any{"dir": ".persona/assistant", "claude_md": "# Persona\n", "prompt_profile": "direct", "supervision_reference": "the complete policy"}
	cwd := prepare(params)
	ref := filepath.Join(cwd, prompts.SupervisionReferenceFile)
	if got, err := os.ReadFile(ref); err != nil || string(got) != "the complete policy" || !n.directPrompt(cwd) {
		t.Fatalf("direct prepare: reference %q %v, direct %v", got, err, n.directPrompt(cwd))
	}
	n.assistantPrepared = nil // a node restart: only the manager's next prepare says the profile again
	if n.directPrompt(cwd) {
		t.Fatal("a directory not prepared since the node started counted as direct")
	}
	delete(params, "prompt_profile")
	delete(params, "supervision_reference")
	cwd = prepare(params)
	if _, err := os.Stat(ref); !os.IsNotExist(err) || n.directPrompt(cwd) {
		t.Fatalf("standard prepare kept the direct profile: %v %v", err, n.directPrompt(cwd))
	}
}

// The direct main conversation gets every built-in tool; its MCP servers, allow and deny rules (the health
// directory's included) are the standard ones, and an Inbox conversation and a supervision round keep their lists.
func TestDirectPromptMainBuiltinTools(t *testing.T) {
	n, _ := testNode(t)
	cwd := t.TempDir()
	standard := n.claudeAssistantMCPAndToolsWith("main", cwd, false, "", false)
	direct := n.claudeAssistantMCPAndToolsWith("main", cwd, false, "", true)
	if argAfter(direct, "--tools") != directBuiltinTools || argAfter(standard, "--tools") == directBuiltinTools ||
		!slices.Contains(strings.Split(argAfter(standard, "--tools"), ","), "Bash") {
		t.Fatalf("--tools standard %q direct %q", argAfter(standard, "--tools"), argAfter(direct, "--tools"))
	}
	for _, flag := range []string{"--mcp-config", "--allowedTools", "--disallowedTools"} {
		if argAfter(direct, flag) != argAfter(standard, flag) {
			t.Errorf("%s differs: %q / %q", flag, argAfter(standard, flag), argAfter(direct, flag))
		}
	}
	if round := n.claudeAssistantMCPAndToolsWith("main", cwd, false, "round", true); argAfter(round, "--tools") != claudeShellBuiltins(runtime.GOOS, roundBuiltinTools) {
		t.Errorf("a supervision round got %q", argAfter(round, "--tools"))
	}
	n.state.put("inbox", sessionState{Origin: originInbox, OriginKnown: true})
	if inbox := n.claudeAssistantMCPAndToolsWith("inbox", cwd, false, "", true); argAfter(inbox, "--tools") != claudeShellBuiltins(runtime.GOOS, assistantInboxBuiltinTools) {
		t.Errorf("an Inbox conversation got %q", argAfter(inbox, "--tools"))
	}
}

// The direct main conversation's settings keep Claude Code's bundled skills; the hooks, permissions and the
// development plugins it never uses are as under the standard profile.
func TestDirectPromptKeepsBundledSkills(t *testing.T) {
	n := assistantNode(t)
	n.dir = t.TempDir()
	settings := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(settings, []byte(`{"hooks":{"PermissionRequest":[]},"permissions":{"deny":["Read(/health/**)"]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, direct := range []bool{false, true} {
		path, err := n.assistantCompactionSettings("test-id", n.home, settings, assistantCompaction{window: 400_000, capacity: 1_000_000, pin: true, direct: direct})
		if err != nil {
			t.Fatal(err)
		}
		s, err := readLauncherSettings(path, n.home, n.home)
		if err != nil {
			t.Fatal(err)
		}
		env, _ := s["env"].(map[string]any)
		plugins, _ := s["enabledPlugins"].(map[string]any)
		if _, off := env["CLAUDE_CODE_DISABLE_BUNDLED_SKILLS"]; off == direct || s["hooks"] == nil || s["permissions"] == nil ||
			plugins["feature-dev@claude-plugins-official"] != false {
			t.Fatalf("direct=%v settings %v", direct, s)
		}
	}
}

// Under the direct profile the main conversation's command whose program name only an expansion supplies takes the
// usual permission flow instead of a card. A command that names lark-cli or a gate, a conversation that is not the
// main one, and a standard directory keep the card.
func TestDirectPromptDynamicCommandName(t *testing.T) {
	needsLarkGate(t)
	check := func(t *testing.T, main, direct bool, cmd string) (larkCheckOutcome, int) {
		t.Helper()
		n, fh, _, work := newBypassScriptPolicyTestNode(t, autoApprovePolicy, proto.ModeDefault, false)
		st, _ := n.state.get(testThread)
		st.IsMain, st.Cwd = main, work
		n.state.put(testThread, st)
		n.mu.Lock()
		n.assistantPrepared = map[string]assistantPrepareState{assistantPrepareDir(work): {direct: direct}}
		n.mu.Unlock()
		res := autoApproveCheck(t, n, work, cmd)
		return res, len(fh.interactions())
	}
	const dynamic = `$REPORT_BIN --summary | head -20`
	if res, cards := check(t, true, false, dynamic); cards != 1 {
		t.Fatalf("standard main: decision=%q cards=%d, want a card", res.decision, cards)
	}
	if res, cards := check(t, true, true, dynamic); cards != 0 || res.decision != "" {
		t.Fatalf("direct main: decision=%q reason=%q cards=%d, want the usual flow", res.decision, res.reason, cards)
	}
	if res, cards := check(t, false, true, dynamic); cards != 1 {
		t.Fatalf("direct side chat: decision=%q cards=%d, want a card", res.decision, cards)
	}
	for _, cmd := range []string{
		`$TOOL im +messages-send --text lark-cli`,
		`$ADMIN POST /conversations/c1/messages '{"text":"hi"}'; ol status`,
	} {
		if res, cards := check(t, true, true, cmd); cards != 1 && res.decision != "deny" {
			t.Fatalf("%s: decision=%q cards=%d, want a card", cmd, res.decision, cards)
		}
	}
}

// claudeAssistantMCPAndToolsWith is claudeAssistantMCPAndToolsFor with the direct prompt profile's built-ins when direct.
func (n *Node) claudeAssistantMCPAndToolsWith(id, cwd string, legacyMCP bool, toolSet string, direct bool) []string {
	flags, _ := n.claudeAssistantMCPFlags(id, cwd, legacyMCP, toolSet, n.assistantOrigin(id) == originInbox, n.preparedMCPMounts(cwd), direct)
	return flags
}

// A direction leader in a direct directory takes the main conversation's direct launch and command-gate treatment; a
// side chat, the background supervisor and a standard directory do not.
func TestDirectPromptLeaderRole(t *testing.T) {
	for _, tc := range []struct {
		main bool
		role assistantwire.SupervisionRole
		want bool
	}{
		{true, assistantwire.SupervisionRoleMain, true},
		{false, assistantwire.SupervisionRoleLeader, true},
		{false, assistantwire.SupervisionRoleSide, false},
		{false, assistantwire.SupervisionRoleBackground, false},
		{false, assistantwire.SupervisionRoleNone, false},
	} {
		if got := directRole(tc.main, tc.role); got != tc.want {
			t.Errorf("directRole(%v, %q) = %v", tc.main, tc.role, got)
		}
	}
	needsLarkGate(t)
	check := func(t *testing.T, role assistantwire.SupervisionRole, direct bool) int {
		t.Helper()
		n, fh, _, work := newBypassScriptPolicyTestNode(t, autoApprovePolicy, proto.ModeDefault, false)
		st, _ := n.state.get(testThread)
		st.IsMain, st.SupervisionRole, st.Cwd = false, role, work
		n.state.put(testThread, st)
		n.mu.Lock()
		n.assistantPrepared = map[string]assistantPrepareState{assistantPrepareDir(work): {direct: direct}}
		n.mu.Unlock()
		autoApproveCheck(t, n, work, `$REPORT_BIN --summary | head -20`)
		return len(fh.interactions())
	}
	if cards := check(t, assistantwire.SupervisionRoleLeader, true); cards != 0 {
		t.Fatalf("direct leader: %d cards, want the usual flow", cards)
	}
	if cards := check(t, assistantwire.SupervisionRoleLeader, false); cards != 1 {
		t.Fatalf("standard leader: %d cards, want a card", cards)
	}
	if cards := check(t, assistantwire.SupervisionRoleSide, true); cards != 1 {
		t.Fatalf("direct side supervisor: %d cards, want a card", cards)
	}
}
