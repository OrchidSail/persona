package turnrecovery

import (
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

const (
	desyncText  = "agent executor error: expected pending tool step at index 667, got status CORTEX_STEP_STATUS_CANCELED"
	doneText    = "agent executor error: expected pending tool step at index 293, got status CORTEX_STEP_STATUS_DONE"
	plannerText = "agent executor error: expected tool step at index 781, got CORTEX_STEP_TYPE_PLANNER_RESPONSE"
	bare400     = "INVALID_ARGUMENT (code 400): Request contains an invalid argument."
)

func TestDesyncWords(t *testing.T) {
	withTools := desyncText + " (not run: mcp_github_search, run_command)"
	for _, text := range []string{desyncText, withTools, strings.Replace(desyncText, "CANCELED", "CANCELLED", 1), doneText, plannerText} {
		if !DesyncWords(text) {
			t.Errorf("%q: not read as a desync", text)
		}
	}
	// Words that only look like a desync are never read as one.
	for _, text := range []string{
		"agent executor error: expected pending model step at index 4, got status CORTEX_STEP_STATUS_DONE",
		"agent executor error: expected tool step at index N, got CORTEX_STEP_TYPE_PLANNER_RESPONSE",
		"agent executor error: expected pending tool step at index 4, got status cortex_step_status_done",
		"expected pending tool step at index 4, got status CORTEX_STEP_STATUS_DONE",
	} {
		if DesyncWords(text) || DesyncCollision(text) {
			t.Errorf("%q: read as a runtime step desync", text)
		}
	}
	if got := DesyncTools(withTools); strings.Join(got, "|") != "mcp_github_search|run_command" {
		t.Fatalf("DesyncTools = %v", got)
	}
	if DesyncCollision(desyncText) || DesyncCollision(withTools) || !DesyncCollision(doneText) || !DesyncCollision(plannerText) ||
		DesyncCollision("Request was canceled") {
		t.Fatal("DesyncCollision does not tell the cancelled variant from a collision")
	}
	for _, text := range []string{desyncText, desyncText + " (not run: a b)", desyncText + " (not run: {\"q\":1})",
		doneText + " (not run: run_command)", plannerText + " (not run: run_command)"} {
		if got := DesyncTools(text); got != nil {
			t.Fatalf("DesyncTools(%q) = %v, want none", text, got)
		}
	}
}

func TestUpstreamInvalidArgumentOnlyTheBareWordsWithTheCode(t *testing.T) {
	code, kind := proto.TurnErrorUpstreamInvalidArgument, proto.TurnErrorTransient
	for _, text := range []string{bare400, "Request contains an invalid argument.", " " + bare400 + "\n",
		bare400 + " (not run: run_command, mcp_github_search)"} {
		if !UpstreamInvalidArgument(code, kind, text) {
			t.Errorf("%q: not read as a bare 400", text)
		}
	}
	for name, tc := range map[string][3]string{
		"no code":          {"", kind, bare400},
		"another code":     {proto.TurnErrorModelRoute, kind, bare400},
		"user kind":        {code, proto.TurnErrorUser, bare400},
		"unrecoverable":    {code, proto.TurnErrorUnrecoverable, bare400},
		"no kind":          {code, "", bare400},
		"a named reason":   {code, kind, bare400 + " (INVALID_MEDIA)"},
		"context words":    {code, kind, bare400 + " The input token count exceeds the maximum number of tokens allowed."},
		"image words":      {code, kind, "INVALID_ARGUMENT (code 400): Unable to process input image."},
		"another status":   {code, kind, "FAILED_PRECONDITION (code 400): Request contains an invalid argument."},
		"another code 403": {code, kind, "INVALID_ARGUMENT (code 403): Request contains an invalid argument."},
		"tools with args":  {code, kind, bare400 + " (not run: run_command {\"cmd\":\"rm\"})"},
		"text before it":   {code, kind, "API Error: " + bare400 + " Please retry."},
	} {
		if UpstreamInvalidArgument(tc[0], tc[1], tc[2]) {
			t.Errorf("%s: %q read as a bare 400", name, tc[2])
		}
	}
	if got := InvalidArgumentTools(bare400 + " (not run: run_command, mcp_github_search)"); strings.Join(got, "|") != "run_command|mcp_github_search" {
		t.Fatalf("InvalidArgumentTools = %v", got)
	}
	if got := InvalidArgumentTools(bare400); got != nil {
		t.Fatalf("InvalidArgumentTools without tools = %v", got)
	}
	if got := InvalidArgumentTools(desyncText + " (not run: run_command)"); got != nil {
		t.Fatalf("InvalidArgumentTools of a desync = %v", got)
	}
}

// One failed turn gets at most one continue on the same model and one on another, and only under autonomous.
func TestInvalidArgumentContinueIsBoundedAndAutonomousOnly(t *testing.T) {
	for _, tc := range []struct {
		autonomous, other bool
		sent              int
		goOn, otherModel  bool
	}{
		{false, true, 0, false, false}, // guided and model_led: never by itself
		{false, true, 1, false, false},
		{true, true, 0, true, false},
		{true, false, 0, true, false},
		{true, true, 1, true, true},
		{true, false, 1, false, false}, // a fixed model is never switched
		{true, true, 2, false, false},  // the hard bound: 1 + 1
		{true, true, 7, false, false},
		{true, true, -1, true, false},
	} {
		if goOn, other := InvalidArgumentContinue(tc.autonomous, tc.sent, tc.other); goOn != tc.goOn || other != tc.otherModel {
			t.Errorf("autonomous=%v sent=%d other=%v: %v %v, want %v %v", tc.autonomous, tc.sent, tc.other, goOn, other, tc.goOn, tc.otherModel)
		}
	}
	if MaxInvalidArgumentContinues != 2 {
		t.Fatalf("MaxInvalidArgumentContinues = %d", MaxInvalidArgumentContinues)
	}
}

func TestOtherModelPicksAHealthyDifferentModel(t *testing.T) {
	rows := []proto.AgentModel{
		{ID: "gemini-pro-high", Aliases: []string{"gemini-pro"}},
		{ID: "gemini-flash", Default: true},
		{ID: "claude-sonnet"},
		{ID: "typed-in", Custom: true},
	}
	none := func(string) bool { return false }
	for _, tc := range []struct {
		current string
		cooling []string
		want    string
	}{
		{"gemini-pro-high", nil, "gemini-flash"}, // the launcher's default first
		{"GEMINI-PRO", nil, "gemini-flash"},      // an alias is the same model
		{"gemini-flash", nil, "gemini-pro-high"},
		{"", nil, "gemini-pro-high"}, // no model named: it runs the default
		{"gemini-pro-high", []string{"gemini-flash"}, "claude-sonnet"},
		{"gemini-pro-high", []string{"gemini-flash", "claude-sonnet"}, ""}, // never a typed-in row
	} {
		unusable := none
		if tc.cooling != nil {
			unusable = func(id string) bool { return strings.Contains(strings.Join(tc.cooling, " "), id) }
		}
		if got := PickOtherModel(tc.current, rows, unusable); got != tc.want {
			t.Errorf("current %q cooling %v: %q, want %q", tc.current, tc.cooling, got, tc.want)
		}
	}
	if got := PickOtherModel("gemini-flash", rows[1:2], nil); got != "" {
		t.Fatalf("a launcher with one model: %q", got)
	}
	if got := PickOtherModel("gemini-flash", nil, nil); got != "" {
		t.Fatalf("no rows: %q", got)
	}
}

// What a "Continue" can fix (#3208), and what the user must (moved from the root package with the words).
func TestTransientWords(t *testing.T) {
	for text, want := range map[string]bool{
		"API Error: 503 no eligible upstream account":                                             true,
		"API Error: 529 {\"type\":\"overloaded_error\"}":                                          true,
		"API Error: Connection error.":                                                            true,
		"API Error: Request timed out.":                                                           true,
		"API Error: 429 rate limit exceeded":                                                      true,
		"API Error: Can't reach the API server — check your internet or DNS (ENOTFOUND)":          true,
		"API Error: Can't reach the API server — check your internet or DNS (EAI_AGAIN)":          true,
		"API Error: Can't reach the API server — check your internet or DNS (FailedToOpenSocket)": true,
		"API Error: The API is temporarily unavailable":                                           true,
		"API Error: No response from API (waited 5m)":                                             true,
		"API Error: Unable to connect to API (ECONNREFUSED)":                                      true,
		"API Error: Unable to connect to API: SSL certificate verification failed. See https://docs.claude.com/en/docs/claude-code/network-config": false,
		"Failed to authenticate. API Error: 401 invalid x-api-key":                                                                                 false,
		"OAuth token has expired. Please obtain a new token":                                                                                       false,
		"Invalid API key · Please run /login":                                                                                                      false,
		"There's an issue with the selected model (x). It may not exist":                                                                           false,
		// #3208: what a "Continue" can fix, and what it cannot.
		"API Error: Connection lost mid-response": true,
		"API Error: 502 Bad Gateway":              true,
		"API Error: 504 Gateway Timeout":          true,
		"API Error: 500 {\"type\":\"error\",\"error\":{\"type\":\"api_error\",\"message\":\"Internal server error\"}}": true,
		"API Error: read ECONNRESET":                         true,
		"API Error: connect ECONNREFUSED 127.0.0.1:443":      true,
		"API Error: upstream request timed out after 4000ms": true,
		"API Error: 400 {\"type\":\"error\",\"error\":{\"type\":\"invalid_request_error\",\"message\":\"bad\"}}": false,
		"API Error: 400 upstream rejected the request":                                                           false,
		"Prompt is too long": false,
		"API Error: input exceeds the context window of this model": false,
		"API Error: 403 {\"error\":\"forbidden\"} from upstream":    false,
		"API Error: Request was aborted.":                           false,
	} {
		if got := TransientWords(text); got != want {
			t.Errorf("TransientWords(%q) = %v, want %v", text, got, want)
		}
	}
}
