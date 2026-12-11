package turnrecovery

import (
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

const bare400 = "INVALID_ARGUMENT (code 400): Request contains an invalid argument."

func TestInvalidArgumentTools(t *testing.T) {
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
