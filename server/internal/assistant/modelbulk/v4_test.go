package modelbulk_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/kernel/seam"
	"github.com/nwverse/persona/server/internal/assistant/modelbulk"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

type memSettingsStore struct {
	mu   sync.Mutex
	data map[string][]byte
}

func (m *memSettingsStore) Setting(_ context.Context, key string, out any) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	raw, ok := m.data[key]
	if !ok {
		return false, nil
	}
	return true, json.Unmarshal(raw, out)
}

func (m *memSettingsStore) PutSetting(_ context.Context, key string, v any) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.data == nil {
		m.data = map[string][]byte{}
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	m.data[key] = raw
	return nil
}

type fakeV4Host struct {
	*fakeHost

	sourcesSnap modelbulk.SwitchSourcesInput
	leads       []modelbulk.DirectionLeadInfo
	residents   []modelbulk.ResidentConversationInfo
	pinStore    memSettingsStore
	pinBook     modelbulk.DirectionPinBook

	notLoggedIn       map[assistantwire.ModelProviderID]bool
	directAPICallable map[assistantwire.ModelProviderID]bool
	backgroundOnlyAPI map[assistantwire.ModelProviderID]bool

	lastApplyV4 modelbulk.BulkApplyOptions
	applyV4Cnt  int
	createdPID  assistantwire.ModelProfileID

	handoffFn   func(machine wireids.MachineID, session wireids.SessionID, launcher, model, effort string) (assistantwire.ModelSwitchOperationID, bool, bool, error)
	opStateFn   func(machine wireids.MachineID, session wireids.SessionID, opID assistantwire.ModelSwitchOperationID) (assistantwire.ModelSwitchBatchItemState, string)
	pinHandoffs []string
}

func newFakeV4Host() *fakeV4Host {
	return &fakeV4Host{
		fakeHost:          newFakeHost(),
		notLoggedIn:       map[assistantwire.ModelProviderID]bool{},
		directAPICallable: map[assistantwire.ModelProviderID]bool{},
		backgroundOnlyAPI: map[assistantwire.ModelProviderID]bool{},
	}
}

func (h *fakeV4Host) SwitchSourcesSnapshot(_ context.Context) (modelbulk.SwitchSourcesInput, error) {
	return h.sourcesSnap, nil
}

func (h *fakeV4Host) ListDirectionLeadInfos(_ context.Context) ([]modelbulk.DirectionLeadInfo, error) {
	return slices.Clone(h.leads), nil
}

func (h *fakeV4Host) ReadDirectionPins(ctx context.Context) (map[string]assistantwire.DirectionModelPin, error) {
	return h.pinBook.All(ctx, &h.pinStore)
}

func (h *fakeV4Host) SaveDirectionPin(ctx context.Context, pin assistantwire.DirectionModelPin) error {
	return h.pinBook.Set(ctx, &h.pinStore, pin)
}

func (h *fakeV4Host) DeleteDirectionPin(ctx context.Context, dirID wireids.ConversationID) error {
	_, err := h.pinBook.Delete(ctx, &h.pinStore, string(dirID))
	return err
}

func (h *fakeV4Host) ValidateDirectionPinTarget(_ context.Context, provider assistantwire.ModelProviderID, _, _ string) error {
	if h.notLoggedIn[provider] {
		return i18n.Err("assistant-model_bulk.err_source_not_logged_in")
	}
	if h.backgroundOnlyAPI[provider] {
		return i18n.Err("assistant-model_bulk.err_pin_background_only")
	}
	if _, ok := h.providers[provider]; !ok {
		return i18n.Err("assistant-model_bulk.err_provider_missing")
	}
	return nil
}

func (h *fakeV4Host) HandoffDirectionPin(_ context.Context, dirID wireids.ConversationID, _ wireids.MachineID, pin *assistantwire.DirectionModelPin) (assistantwire.DirectionPinHandoffState, assistantwire.ModelSwitchOperationID, error) {
	tag := string(dirID) + ":clear"
	if pin != nil {
		tag = string(dirID) + ":" + string(pin.Provider)
	}
	h.pinHandoffs = append(h.pinHandoffs, tag)
	return assistantwire.DirectionPinHandoffNone, "", nil
}

func (h *fakeV4Host) ListResidentConversations(_ context.Context) ([]modelbulk.ResidentConversationInfo, error) {
	return slices.Clone(h.residents), nil
}

func (h *fakeV4Host) ApplyBulkChangesV4(ctx context.Context, _ string, _ string, opts modelbulk.BulkApplyOptions) (modelbulk.BulkApplyResult, error) {
	h.applyV4Cnt++
	h.lastApplyV4 = opts
	h.lastPurposeWrites = append([]assistantwire.ModelBulkPurposeWrite(nil), opts.Purposes...)
	h.lastTierWrites = append([]assistantwire.ModelBulkTierWrite(nil), opts.Tiers...)
	if opts.UpdateDirectionPins {
		if err := h.pinStore.PutSetting(ctx, modelbulk.DirectionPinsKey, opts.DirectionPins); err != nil {
			return modelbulk.BulkApplyResult{}, err
		}
		h.pinBook.SyncMemory(opts.DirectionPins)
	}
	res := modelbulk.BulkApplyResult{
		RollbackID:      "rb-v4-1",
		ActiveProfileID: opts.ProfileID,
	}
	if opts.CreateProfile {
		pid := h.createdPID
		if pid == "" {
			pid = "balanced"
		}
		res.CreatedProfileID = pid
		res.ActiveProfileID = pid
	}
	return res, nil
}

func (h *fakeV4Host) IsDirectAPIFallbackCallable(_ context.Context, provider assistantwire.ModelProviderID, _, _ string) bool {
	return h.directAPICallable[provider]
}

func (h *fakeV4Host) SourceNotLoggedIn(_ context.Context, provider assistantwire.ModelProviderID) bool {
	return h.notLoggedIn[provider]
}

func (h *fakeV4Host) TriggerImmediateHandoff(
	_ context.Context,
	machine wireids.MachineID,
	session wireids.SessionID,
	launcher, model, effort string,
) (assistantwire.ModelSwitchOperationID, bool, bool, error) {
	if h.handoffFn != nil {
		return h.handoffFn(machine, session, launcher, model, effort)
	}
	return "op-default", true, false, nil
}

func (h *fakeV4Host) SwitchOperationState(
	_ context.Context,
	machine wireids.MachineID,
	session wireids.SessionID,
	opID assistantwire.ModelSwitchOperationID,
) (assistantwire.ModelSwitchBatchItemState, string) {
	if h.opStateFn != nil {
		return h.opStateFn(machine, session, opID)
	}
	return assistantwire.ModelSwitchBatchHandedOff, ""
}

func TestBuildSwitchSourcesThreeGroupsHealthQuotaAndCapabilities(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	reset5h := now.Add(2 * time.Hour)
	reset7d := now.Add(48 * time.Hour)
	limitReset := now.Add(90 * time.Minute)

	snap := modelbulk.SwitchSourcesInput{
		CurrentAssistantProvider: "launcher.claude",
		ActiveProfileID:          "balanced",
		ActiveProfileName:        "平衡使用",
		ActiveTiers: []assistantwire.ModelBulkTierSnapshot{{
			Tier:     "core",
			Balanced: true,
			Candidates: []assistantwire.ModelBindingSummary{
				{Provider: "launcher.claude"},
				{Provider: "launcher.codex"},
			},
		}},
		Machines: []modelbulk.SourceMachineInput{
			{ID: "m1", Name: "Mac Studio", Online: true},
			{ID: "m2", Name: "Linux Box", Online: true},
		},
		Channels: []modelbulk.SourceChannelInput{{
			Name:          "team-gw",
			DisplayName:   "Team Gateway",
			QuotaSource:   "gw-pool",
			QuotaProvider: "claude",
			ExtensionSync: &assistantwire.ModelSwitchExtensionSync{
				ExtensionID:  "ext.gw",
				Mode:         proto.ChannelExtensionLive,
				HealthState:  proto.ChannelExtensionHealthLive,
				LastSyncedAt: now.Add(-5 * time.Minute),
			},
			Entries: []modelbulk.SourceChannelEntryInput{
				{ProviderID: "launcher.team-gw-claude", Runtime: "claude", Protocol: proto.ProtocolAnthropicMessages, DefaultModel: "claude-sonnet-4-6"},
				{ProviderID: "launcher.team-gw-codex", Runtime: "codex", Protocol: proto.ProtocolOpenAIResponses, DefaultModel: "gpt-5.4"},
				{ProviderID: "launcher.team-gw-api-chat", API: "chat", Protocol: proto.ProtocolOpenAIChat, DefaultModel: "gpt-4.1"},
			},
		}},
		Providers: []modelbulk.SourceProviderInput{
			{ID: "launcher.claude", Name: "Claude Code", Kind: "launcher", Source: "builtin", Agent: "claude", Model: "claude-sonnet-4-6", Machines: []wireids.MachineID{"m1"}},
			{ID: "launcher.codex", Name: "Codex", Kind: "launcher", Source: "zshrc", Agent: "codex", Model: "gpt-5.4", Machines: []wireids.MachineID{"m1"}},
			{ID: "launcher.agy", Name: "Antigravity", Kind: "launcher", Source: "agy", Agent: "agy", Model: "gemini-3-pro", Machines: []wireids.MachineID{"m2"}},
			{ID: "launcher.team-gw-claude", Name: "team-gw-claude", Kind: "launcher", Source: "persona", Agent: "claude", ChannelAlias: "team-gw"},
			{ID: "launcher.team-gw-codex", Name: "team-gw-codex", Kind: "launcher", Source: "persona", Agent: "codex", ChannelAlias: "team-gw"},
			{ID: "launcher.team-gw-api-chat", Name: "team-gw-api-chat", Kind: "api", Source: "persona", API: "chat", ChannelAlias: "team-gw"},
			{ID: "launcher.anthropic-direct", Name: "Anthropic Direct", Kind: "api", Source: "persona", API: "messages", Model: "claude-sonnet-4-6"},
			{ID: "launcher.openai-resp", Name: "OpenAI Responses", Kind: "api", Source: "persona", API: "responses", Model: "gpt-5-mini"},
			{ID: "plugin.voice", Name: "Voice Plugin", Kind: "plugin", Model: "whisper-1"},
		},
		Health: []modelbulk.SourceHealthInput{
			{Machine: "m1", Launcher: "claude", Channel: "native:claude", ChannelKind: proto.ChannelNative, State: assistantwire.LauncherHealthOK, CheckedAt: now.Add(-10 * time.Minute)},
			{Machine: "m1", Launcher: "codex", Channel: "native:codex", ChannelKind: proto.ChannelNative, State: assistantwire.LauncherHealthFailing, Kind: assistantwire.LauncherErrorUsageLimit, ResetsAt: limitReset, CheckedAt: now.Add(-5 * time.Minute)},
			{Machine: "m2", Launcher: "agy", Channel: "native:agy", ChannelKind: proto.ChannelNative, State: assistantwire.LauncherHealthNotLoggedIn, Kind: assistantwire.LauncherErrorNotLoggedIn, CheckedAt: now.Add(-15 * time.Minute)},
			{Machine: "m1", Launcher: "team-gw-claude", Channel: "team-gw", ChannelKind: proto.ChannelManaged, State: assistantwire.LauncherHealthOK, CheckedAt: now.Add(-2 * time.Minute)},
		},
		UsageAccounts: []proto.UsageAccount{
			{
				ID: "local-claude", Provider: "claude", Local: true, SampledAt: now,
				Windows: []proto.UsageWindow{
					{Label: "5h", WindowMinutes: 300, UsedPercent: 25, ResetsAt: &reset5h},
					{Label: "7d", WindowMinutes: 10080, UsedPercent: 40, ResetsAt: &reset7d},
				},
			},
			{
				ID: "gw-claude", Ref: "gw-pool:acct1", Provider: "claude", SampledAt: now,
				Windows: []proto.UsageWindow{
					{Label: "5h", WindowMinutes: 300, UsedPercent: 10, ResetsAt: &reset5h},
				},
			},
		},
	}

	res := modelbulk.BuildSwitchSources(i18n.ZhHans, snap, nil, now)
	if len(res.Groups) != 3 {
		t.Fatalf("groups = %d, want 3", len(res.Groups))
	}
	if !res.BalancedActive || len(res.BalancedSources) != 2 {
		t.Fatalf("expected balanced active with 2 sources, got %+v", res)
	}

	native := res.Groups[0]
	if native.Kind != assistantwire.ModelSwitchGroupNative || len(native.Sources) != 3 {
		t.Fatalf("native group = %+v", native)
	}
	byID := map[assistantwire.ModelProviderID]assistantwire.ModelSwitchSource{}
	for _, g := range res.Groups {
		for _, s := range g.Sources {
			byID[s.ProviderID] = s
			if s.ProviderID == "plugin.voice" {
				t.Fatalf("voice plugin must be excluded")
			}
		}
	}

	claude := byID["launcher.claude"]
	if claude.Health.State != assistantwire.LauncherHealthOK || !claude.Selectable || !claude.HasWindowQuota || len(claude.QuotaWindows) != 2 {
		t.Fatalf("claude source = %+v", claude)
	}
	if claude.QuotaWindows[0].Label != "5h" || claude.QuotaWindows[0].RemainingPercent != 75 {
		t.Fatalf("claude 5h quota = %+v", claude.QuotaWindows[0])
	}

	codex := byID["launcher.codex"]
	if codex.Health.Kind != assistantwire.LauncherErrorUsageLimit || codex.Health.ResetsAt.IsZero() || !codex.Selectable {
		t.Fatalf("codex usage_limit source = %+v", codex)
	}

	agy := byID["launcher.agy"]
	if agy.Health.State != assistantwire.LauncherHealthNotLoggedIn || agy.Selectable || agy.SupportsPin {
		t.Fatalf("not_logged_in agy must be neutral and disabled: %+v", agy)
	}

	// Managed group collapses 3 aliases into 1 channel card with 3 runtime entries.
	managed := res.Groups[1]
	if managed.Kind != assistantwire.ModelSwitchGroupManaged || len(managed.Sources) != 1 {
		t.Fatalf("managed group should collapse channel aliases into 1 source, got %d: %+v", len(managed.Sources), managed.Sources)
	}
	gw := managed.Sources[0]
	if len(gw.Entries) != 3 || gw.ExtensionSync == nil || gw.ExtensionSync.HealthState != proto.ChannelExtensionHealthLive || !gw.HasWindowQuota {
		t.Fatalf("managed gateway source = %+v", gw)
	}

	// Direct group: Messages is full-purpose + pinnable; Responses is background-only + not pinnable.
	direct := res.Groups[2]
	if direct.Kind != assistantwire.ModelSwitchGroupDirect || len(direct.Sources) != 2 {
		t.Fatalf("direct group = %+v", direct)
	}
	msgAPI := byID["launcher.anthropic-direct"]
	if msgAPI.Capability != assistantwire.ModelSwitchCapAllPurposes || !msgAPI.SupportsPin || msgAPI.HasWindowQuota {
		t.Fatalf("messages API = %+v", msgAPI)
	}
	respAPI := byID["launcher.openai-resp"]
	if respAPI.Capability != assistantwire.ModelSwitchCapBackgroundAPI || respAPI.SupportsPin {
		t.Fatalf("responses API must be background_only and not pinnable: %+v", respAPI)
	}
}

func TestBalancedScoringCrossFamilyFairnessAndWindowlessAntiBlackhole(t *testing.T) {
	known := func(h float64) modelbulk.CandidateHeadroom {
		return modelbulk.CandidateHeadroom{Known: true, H: h, Percent: h * 100}
	}
	none := modelbulk.CandidateStats{}
	isCodex := func(l, a string) bool { return l == "codex" || a == "codex" }
	repPrio := func(l, a string) int {
		switch a {
		case "agy":
			return 0
		case "claude":
			return 1
		case "codex":
			return 3
		default:
			return 2
		}
	}

	// 1. Cross-family fair routing: Codex with 80% headroom beats AGY (10%) and Claude (20%) when BalancedFairPool is active!
	in := []modelbulk.ScoreInput{
		{Index: 0, Launcher: "agy", Agent: "agy", Model: "g3", Usable: true, Headroom: known(0.10), Stats: none},
		{Index: 1, Launcher: "claude", Agent: "claude", Model: "sonnet", Usable: true, Headroom: known(0.20), Stats: none},
		{Index: 2, Launcher: "codex", Agent: "codex", Model: "gpt-5.4", Usable: true, Headroom: known(0.80), Stats: none},
	}
	legacy := modelbulk.ScoreCandidatesWithOptions(in, none, assistantwire.CandidatePolicyPace, modelbulk.NewScoreOptions(
		true, true, false, isCodex, repPrio,
	))
	if legacy.Index != 0 {
		t.Fatalf("legacy order should still pick agy (0), got %d", legacy.Index)
	}
	fair := modelbulk.ScoreCandidatesWithOptions(in, none, assistantwire.CandidatePolicyPace, modelbulk.NewScoreOptions(
		true, true, true, isCodex, repPrio,
	))
	if fair.Index != 2 {
		t.Fatalf("balanced fair pool must pick highest-headroom codex (2), got %d: %+v", fair.Index, fair.Scores)
	}

	// 2. Windowless pay-as-you-go API anti-blackhole: windowed subscription with positive headroom beats windowless API.
	withAPI := []modelbulk.ScoreInput{
		{Index: 0, Launcher: "claude", Agent: "claude", Model: "sonnet", Usable: true, Headroom: known(0.35), Stats: none},
		{Index: 1, Launcher: "direct-api", Agent: "claude", Model: "sonnet", Usable: true, Headroom: modelbulk.CandidateHeadroom{}, Stats: none},
	}
	res := modelbulk.ScoreCandidatesWithOptions(withAPI, none, assistantwire.CandidatePolicyPace, modelbulk.NewScoreOptions(
		false, false, true, nil, nil,
	))
	if res.Index != 0 {
		t.Fatalf("windowless API must not blackhole traffic when subscription has headroom; chose %d: %+v", res.Index, res.Scores)
	}
	if res.Scores[1].Score == nil || math.Abs(*res.Scores[1].Score-75.0) > 0.011 {
		t.Fatalf("windowless API score = %v, want 75.0 (45 + 30 fallback penalty)", res.Scores[1].Score)
	}

	// 3. Once windowed subscription hits H <= 0 (quota exhausted), windowless pay-as-you-go API smoothly catches overflow!
	withAPI[0].Headroom = known(0)
	overflow := modelbulk.ScoreCandidatesWithOptions(withAPI, none, assistantwire.CandidatePolicyPace, modelbulk.NewScoreOptions(
		false, false, true, nil, nil,
	))
	if overflow.Index != 1 || overflow.Reason != modelbulk.DispatchQuota {
		t.Fatalf("exhausted subscription should overflow to windowless API (1, quota), got %d (%s)", overflow.Index, overflow.Reason)
	}
}

func TestSwitchAllSmoothImmediateBalancedAndDirectionPins(t *testing.T) {
	h := newFakeV4Host()
	h.providers["launcher.openai-resp"] = fakeProvider{name: "OpenAI Responses", defaultModel: "gpt-5-mini", isLauncher: false}
	h.backgroundOnlyAPI["launcher.openai-resp"] = true
	h.directAPICallable["launcher.openai-resp"] = true
	h.directAPICallable["launcher.api"] = true
	h.providers["launcher.agy"] = fakeProvider{name: "Antigravity", defaultModel: "gemini-3-pro", isLauncher: true}
	h.notLoggedIn["launcher.agy"] = true

	h.leads = []modelbulk.DirectionLeadInfo{
		{DirectionID: "lead-pinned", MachineID: "m1", Name: "Core Platform", Engine: "claude"},
		{DirectionID: "lead-free", MachineID: "m1", Name: "Docs", Engine: "claude"},
	}
	h.residents = []modelbulk.ResidentConversationInfo{
		{SessionID: "main-1", MachineID: "m1", Title: "Main chat", Role: assistantwire.ModelConversationMain, Engine: "claude"},
		{SessionID: "bg-1", MachineID: "m1", Title: "Background", Role: assistantwire.ModelConversationBackground, Engine: "claude", Busy: true},
		{SessionID: "lead-pinned", MachineID: "m1", Title: "Core Platform", Role: assistantwire.ModelConversationSupervisor, DirectionID: "lead-pinned", Engine: "claude"},
		{SessionID: "lead-free", MachineID: "m1", Title: "Docs", Role: assistantwire.ModelConversationSupervisor, DirectionID: "lead-free", Engine: "claude"},
	}
	h.picks = []assistantwire.ModelConversationPickOverride{
		{SessionID: "ord-1", MachineID: "m1", Title: "Ordinary chat", Current: assistantwire.ModelBindingSummary{Provider: "launcher.claude"}},
		{SessionID: "lead-pinned", MachineID: "m1", Title: "Core Platform", Role: assistantwire.ModelConversationSupervisor, Current: assistantwire.ModelBindingSummary{Provider: "launcher.claude"}},
	}
	h.engines = map[string]string{"ord-1": "claude", "main-1": "claude", "bg-1": "claude", "lead-free": "claude", "lead-pinned": "claude"}
	h.providerEngines = map[assistantwire.ModelProviderID]string{"launcher.claude": "claude", "launcher.codex": "codex"}

	comp := modelbulk.New(h)
	mux := http.NewServeMux()
	reg := seam.NewRegistry(testRoutes{mux}, testAccess{}, testBodies{}, testDefects{t})
	reg.Register(modelbulk.NewModule(comp))
	reg.Seal()

	// 1. Pin direction lead-pinned to claude; verify Responses/Chat API is rejected!
	respRec := httptest.NewRecorder()
	mux.ServeHTTP(respRec, httptest.NewRequest(http.MethodPut, "/api/v1/model-config/direction-pins/lead-pinned",
		bytes.NewBufferString(`{"provider":"launcher.openai-resp"}`)))
	if respRec.Code != http.StatusBadRequest {
		t.Fatalf("background-only API pin status = %d, want 400: %s", respRec.Code, respRec.Body.String())
	}

	okPin := httptest.NewRecorder()
	mux.ServeHTTP(okPin, httptest.NewRequest(http.MethodPut, "/api/v1/model-config/direction-pins/lead-pinned",
		bytes.NewBufferString(`{"provider":"launcher.claude","model":"claude-opus-4-6"}`)))
	if okPin.Code != http.StatusOK {
		t.Fatalf("valid pin status = %d, want 200: %s", okPin.Code, okPin.Body.String())
	}

	// 2. Smooth mode dry-run: must include originally UNLOCKED main-1, bg-1, lead-free in auto_handoffs,
	//    skip lead-pinned into pinned_directions_skipped, and exclude lead-pinned from conversation_picks!
	smoothDry, status, err := comp.SwitchAll(context.Background(), assistantwire.ModelSwitchAllRequest{
		Mode:                   assistantwire.ModelSwitchModeSmooth,
		Provider:               "launcher.codex",
		Model:                  "gpt-5.4",
		IncludeSubPurposes:     true,
		IncludeTiers:           true,
		ClearConversationPicks: true,
		DryRun:                 true,
	}, "device", "Web")
	if err != nil || status != http.StatusOK {
		t.Fatalf("smooth dry-run failed: status=%d err=%v", status, err)
	}
	if len(smoothDry.PinnedDirectionsSkipped) != 1 || smoothDry.PinnedDirectionsSkipped[0].DirectionID != "lead-pinned" {
		t.Fatalf("pinned_directions_skipped = %+v", smoothDry.PinnedDirectionsSkipped)
	}
	for _, p := range smoothDry.ConversationPicks {
		if p.SessionID == "lead-pinned" {
			t.Fatalf("pinned direction must not appear in clearable conversation_picks")
		}
	}
	autoIDs := []string{}
	for _, ah := range smoothDry.AutoHandoffs {
		autoIDs = append(autoIDs, string(ah.SessionID))
		if ah.Immediate {
			t.Fatalf("smooth mode must not mark auto_handoffs as immediate: %+v", ah)
		}
	}
	if !slices.Contains(autoIDs, "main-1") || !slices.Contains(autoIDs, "lead-free") || slices.Contains(autoIDs, "lead-pinned") || slices.Contains(autoIDs, "ord-1") {
		t.Fatalf("smooth auto_handoffs = %v, want unlocked main-1 & lead-free (not lead-pinned or ord-1)", autoIDs)
	}

	// 3. Reject not_logged_in native source.
	if _, st, err := comp.SwitchAll(context.Background(), assistantwire.ModelSwitchAllRequest{
		Provider: "launcher.agy",
		DryRun:   true,
	}, "device", "Web"); err == nil || st != http.StatusBadRequest {
		t.Fatalf("not_logged_in switch expected 400, got %d %v", st, err)
	}

	// 4. Immediate mode: ONLY main + bg + unpinned lead handed off (NEVER ord-1, NEVER lead-pinned!),
	//    with busy -> deferred_busy, failure -> fallback without dropping siblings, and concurrency throttling <= 2!
	var inFlight atomic.Int32
	var maxInFlight atomic.Int32
	var handed []string
	var handMu sync.Mutex
	h.handoffFn = func(_ wireids.MachineID, session wireids.SessionID, _, _, _ string) (assistantwire.ModelSwitchOperationID, bool, bool, error) {
		cur := inFlight.Add(1)
		for {
			prev := maxInFlight.Load()
			if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
				break
			}
		}
		defer inFlight.Add(-1)
		handMu.Lock()
		handed = append(handed, string(session))
		handMu.Unlock()
		switch session {
		case "bg-1":
			return "", false, true, nil // busy -> deferred_busy
		case "lead-free":
			return "", false, false, errors.New("node offline") // failed -> fallback
		default:
			return "op-main", false, false, nil // running -> polled to handed_off
		}
	}
	h.opStateFn = func(_ wireids.MachineID, _ wireids.SessionID, opID assistantwire.ModelSwitchOperationID) (assistantwire.ModelSwitchBatchItemState, string) {
		if opID == "op-main" {
			return assistantwire.ModelSwitchBatchHandedOff, ""
		}
		return assistantwire.ModelSwitchBatchRunning, ""
	}

	immRes, status, err := comp.SwitchAll(context.Background(), assistantwire.ModelSwitchAllRequest{
		Mode:                   assistantwire.ModelSwitchModeImmediate,
		Provider:               "launcher.codex",
		Model:                  "gpt-5.4",
		IncludeSubPurposes:     true,
		IncludeTiers:           true,
		ClearConversationPicks: true,
		DryRun:                 false,
	}, "device", "Web")
	if err != nil || status != http.StatusOK || immRes.BatchID == "" {
		t.Fatalf("immediate apply = status %d err %v batchID %q", status, err, immRes.BatchID)
	}
	comp.WaitBatch(immRes.BatchID)
	if maxInFlight.Load() > modelbulk.ImmediateBatchConcurrency {
		t.Fatalf("max concurrency = %d, want <= %d", maxInFlight.Load(), modelbulk.ImmediateBatchConcurrency)
	}
	if slices.Contains(handed, "ord-1") || slices.Contains(handed, "lead-pinned") {
		t.Fatalf("immediate batch must never touch ordinary or pinned conversations: %v", handed)
	}
	// Query batch status endpoint.
	batchRec := httptest.NewRecorder()
	mux.ServeHTTP(batchRec, httptest.NewRequest(http.MethodGet, "/api/v1/model-config/switch-batches/"+string(immRes.BatchID), nil))
	if batchRec.Code != http.StatusOK {
		t.Fatalf("GET switch-batches status = %d: %s", batchRec.Code, batchRec.Body.String())
	}
	var batchStatus assistantwire.ModelSwitchBatchStatus
	if err := json.Unmarshal(batchRec.Body.Bytes(), &batchStatus); err != nil {
		t.Fatal(err)
	}
	if batchStatus.Done != 1 || batchStatus.Deferred != 1 || batchStatus.Failed != 1 || batchStatus.State != "partial" {
		t.Fatalf("batchStatus = %+v, want done=1 deferred=1 failed=1 partial", batchStatus)
	}

	// 5. Balanced mode with NO active profile -> auto-creates "平衡使用" profile + multi-candidate pace tiers + purpose_fallbacks!
	h.activeProfileID = ""
	h.activeProfile = ""
	balRes, status, err := comp.SwitchAll(context.Background(), assistantwire.ModelSwitchAllRequest{
		Mode: assistantwire.ModelSwitchModeBalanced,
		Sources: []assistantwire.ModelSwitchTarget{
			{Provider: "launcher.claude", Model: "claude-sonnet-4-6"},
			{Provider: "launcher.codex", Model: "gpt-5.4"},
			{Provider: "launcher.openai-resp", Model: "gpt-5-mini"},
		},
		IncludeSubPurposes: true,
		DryRun:             false,
	}, "device", "Web")
	if err != nil || status != http.StatusOK {
		t.Fatalf("balanced apply failed: status=%d err=%v", status, err)
	}
	if !balRes.WillCreateProfile || balRes.CreatedProfileID != "balanced" {
		t.Fatalf("balanced should auto-create profile when none active: %+v", balRes)
	}
	if !h.lastApplyV4.CreateProfile || !h.lastApplyV4.UpdatePurposeFallbacks || len(h.lastApplyV4.PurposeFallbacks) == 0 {
		t.Fatalf("balanced apply options missing auto-create or fallbacks: %+v", h.lastApplyV4)
	}
	if len(h.lastApplyV4.Tiers) == 0 || !h.lastApplyV4.Tiers[0].Balanced || len(h.lastApplyV4.Tiers[0].Candidates) != 2 {
		t.Fatalf("balanced tiers should carry 2 launcher candidates with Balanced=true: %+v", h.lastApplyV4.Tiers)
	}
	// Unmodified direction pins must NOT be touched in rollback snapshot.
	if h.lastApplyV4.UpdateDirectionPins {
		t.Fatalf("unmodified direction pins should not be mutated during switch")
	}

	// 6. ResetOverrides must never clear pinned direction leads.
	resetRes, err := comp.ResetOverrides(context.Background(), assistantwire.ModelResetOverridesRequest{
		ClearConversationPicks: true,
		DryRun:                 true,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range resetRes.ConversationPicks {
		if p.SessionID == "lead-pinned" {
			t.Fatalf("ResetOverrides must skip pinned direction lead")
		}
	}
}

func TestComposeRollbackImagePreservesCreatedProfileFallbacksAndPins(t *testing.T) {
	fbBefore := map[string][]assistantwire.PurposeFallbackBinding{"kb": {{Provider: "launcher.api", Model: "old"}}}
	pinsBefore := map[string]assistantwire.DirectionModelPin{"lead-1": {DirectionID: "lead-1", Provider: "launcher.claude"}}
	stack := []modelbulk.ProfileImage{
		{
			ID:               "1",
			Profile:          "",
			CreatedProfileID: "balanced",
			PurposeFallbacks: &fbBefore,
			DirectionPins:    &pinsBefore,
		},
		{
			ID:      "2",
			Profile: "balanced",
		},
	}
	composed := modelbulk.ComposeRollbackImage(stack, 0)
	if composed.CreatedProfileID != "balanced" || !slices.Contains(composed.CreatedProfileIDs, "balanced") {
		t.Fatalf("composed created profile ids = %q / %v", composed.CreatedProfileID, composed.CreatedProfileIDs)
	}
	if composed.PurposeFallbacks == nil || len((*composed.PurposeFallbacks)["kb"]) != 1 {
		t.Fatalf("composed purpose fallbacks = %+v", composed.PurposeFallbacks)
	}
	if composed.DirectionPins == nil || (*composed.DirectionPins)["lead-1"].Provider != "launcher.claude" {
		t.Fatalf("composed direction pins = %+v", composed.DirectionPins)
	}
}

func TestScoreCandidatesDefaultPaceMatrix(t *testing.T) {
	known := func(h float64) modelbulk.CandidateHeadroom {
		return modelbulk.CandidateHeadroom{Known: true, H: h, Percent: h * 100}
	}
	c := func(i int, usable bool, h modelbulk.CandidateHeadroom, st modelbulk.CandidateStats) modelbulk.ScoreInput {
		return modelbulk.ScoreInput{Index: i, Launcher: "launcher-" + string(rune('a'+i)), Model: "model-x", Usable: usable, Headroom: h, Stats: st}
	}
	none := modelbulk.CandidateStats{}
	pooled := modelbulk.CandidateStats{N: 20, MinutesP50: 20, FirstPass: 0.75}
	cases := []struct {
		name   string
		in     []modelbulk.ScoreInput
		prior  modelbulk.CandidateStats
		index  int
		reason string
		scores []float64
		skips  []string
	}{
		{name: "no data anywhere", in: []modelbulk.ScoreInput{c(0, true, modelbulk.CandidateHeadroom{}, none), c(1, true, modelbulk.CandidateHeadroom{}, none)}, index: 0, reason: modelbulk.DispatchFirst, scores: []float64{45, 45}, skips: []string{"", ""}},
		{name: "measured faster wins", in: []modelbulk.ScoreInput{c(0, true, modelbulk.CandidateHeadroom{}, none), c(1, true, modelbulk.CandidateHeadroom{}, modelbulk.CandidateStats{N: 10, MinutesP50: 10, FirstPass: 1})}, prior: pooled, index: 1, reason: modelbulk.DispatchScore, scores: []float64{25, 16.45}, skips: []string{"", ""}},
		{name: "legacy unknown headroom adds nothing", in: []modelbulk.ScoreInput{c(0, true, known(0.5), none), c(1, true, modelbulk.CandidateHeadroom{}, none)}, index: 1, reason: modelbulk.DispatchScore, scores: []float64{50, 45}, skips: []string{"", ""}},
		{name: "tie prefers earlier", in: []modelbulk.ScoreInput{c(0, true, known(10), none), c(1, true, modelbulk.CandidateHeadroom{}, none)}, index: 0, reason: modelbulk.DispatchFirst, scores: []float64{45.3, 45}, skips: []string{"", ""}},
		{name: "no headroom passed over", in: []modelbulk.ScoreInput{c(0, true, known(0), none), c(1, true, known(1), none)}, index: 1, reason: modelbulk.DispatchQuota, scores: []float64{math.NaN(), 47.73}, skips: []string{modelbulk.DispatchQuota, ""}},
		{name: "unusable passed over", in: []modelbulk.ScoreInput{c(0, false, modelbulk.CandidateHeadroom{}, none), c(1, true, modelbulk.CandidateHeadroom{}, none)}, index: 1, reason: modelbulk.DispatchUnavailable, scores: []float64{math.NaN(), 45}, skips: []string{modelbulk.DispatchUnavailable, ""}},
		{name: "quota over unavailable", in: []modelbulk.ScoreInput{c(0, false, modelbulk.CandidateHeadroom{}, none), c(1, true, known(0), none), c(2, true, modelbulk.CandidateHeadroom{}, none)}, index: 2, reason: modelbulk.DispatchQuota, scores: []float64{math.NaN(), math.NaN(), 45}, skips: []string{modelbulk.DispatchUnavailable, modelbulk.DispatchQuota, ""}},
		{name: "all over pace picks first usable", in: []modelbulk.ScoreInput{c(0, false, modelbulk.CandidateHeadroom{}, none), c(1, true, known(0), none), c(2, true, known(0), none)}, index: 1, reason: modelbulk.DispatchOverPace, scores: []float64{math.NaN(), math.NaN(), math.NaN()}, skips: []string{modelbulk.DispatchUnavailable, modelbulk.DispatchQuota, modelbulk.DispatchQuota}},
		{name: "none usable", in: []modelbulk.ScoreInput{c(0, false, modelbulk.CandidateHeadroom{}, none)}, index: -1, reason: modelbulk.DispatchUnavailable, scores: []float64{math.NaN()}, skips: []string{modelbulk.DispatchUnavailable}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := modelbulk.ScoreCandidates(tc.in, tc.prior, assistantwire.CandidatePolicyPace)
			if got.Index != tc.index || got.Reason != tc.reason {
				t.Fatalf("chose %d (%s), want %d (%s): %+v", got.Index, got.Reason, tc.index, tc.reason, got.Scores)
			}
			for i, line := range got.Scores {
				if line.Skip != tc.skips[i] {
					t.Errorf("candidate %d skip %q, want %q", i, line.Skip, tc.skips[i])
				}
				want := tc.scores[i]
				if math.IsNaN(want) && line.Score != nil {
					t.Errorf("candidate %d scored %v, want none", i, *line.Score)
				} else if !math.IsNaN(want) && (line.Score == nil || math.Abs(*line.Score-want) > 0.011) {
					t.Errorf("candidate %d score %v, want %v", i, line.Score, want)
				}
			}
		})
	}
}
