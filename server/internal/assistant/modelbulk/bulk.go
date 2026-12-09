package modelbulk

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/kernel/seam"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/domainkit/defect"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/wireids"
)

const (
	maxBulkRequestBytes = 32 << 10
	maxBulkValueBytes   = 200
)

// Host is the minimal surface modelbulk needs from the assistant service.
type Host interface {
	LockModels() func()
	RequestCtxLang(ctx context.Context) i18n.Lang

	ModelProviderInfo(ctx context.Context, id assistantwire.ModelProviderID) (name string, isLauncher bool, defaultModel string, ok bool)
	CategoryPurposeIDs() []assistantwire.ModelPurposeID
	SubPurposeIDs() []assistantwire.ModelPurposeID
	PurposeSnapshot(ctx context.Context, id assistantwire.ModelPurposeID) (
		name string,
		parent assistantwire.ModelPurposeID,
		editable bool,
		hasOverride bool,
		effective assistantwire.ModelBindingSummary,
		override assistantwire.ModelBindingSummary,
		err error,
	)
	ValidatePurposeTarget(ctx context.Context, id assistantwire.ModelPurposeID, provider assistantwire.ModelProviderID, model, effort string) (assistantwire.ModelBulkSkipCode, string, error)

	ActiveProfileTiers(ctx context.Context) (profileID assistantwire.ModelProfileID, profileName string, tiers []assistantwire.ModelBulkTierSnapshot, hasActive bool, err error)
	ValidateTierTarget(ctx context.Context, tier assistantwire.ModelTierName, launcher, model, effort string) (assistantwire.ModelBulkSkipCode, string, error)

	ListConversationPicks(ctx context.Context) ([]assistantwire.ModelConversationPickOverride, error)
	// ConversationEngine is the kind of agent conversation session on machine runs ("claude", "codex", …), "" when
	// it can't be told.
	ConversationEngine(ctx context.Context, machine, session string) string
	// ProviderEngine is the kind of agent provider runs as a conversation's launcher, "" when it can't be told.
	ProviderEngine(ctx context.Context, provider assistantwire.ModelProviderID) string
	ListRoutineOverrides(ctx context.Context) ([]assistantwire.ModelRoutineOverride, error)

	ApplyBulkChanges(
		ctx context.Context,
		actorKind, actorName string,
		purposes []assistantwire.ModelBulkPurposeWrite,
		profileID assistantwire.ModelProfileID,
		tiers []assistantwire.ModelBulkTierWrite,
	) (assistantwire.ModelRollbackID, error)
	ClearConversationPicks(ctx context.Context, picks []assistantwire.ModelConversationPickOverride) error
	ClearRoutineOverrides(ctx context.Context, routines []assistantwire.ModelRoutineOverride) error
	NotifyModelConfigChanged(ctx context.Context, publishSnapshot bool)
}

// Component owns bulk model switching, source aggregation, direction pinning, batch tracking, and override reset HTTP orchestration.
type Component struct {
	host    Host
	kernel  *seam.Kernel
	batches BatchTracker
}

// New builds a bulk model switch Component backed by h. A nil h is a defect.
func New(h Host) *Component {
	if h == nil {
		defect.Raise("modelbulk.New", "host is nil")
	}
	return &Component{host: h}
}

// WaitBatch blocks until all workers of immediate batch id have finished initiating handoffs (for deterministic tests).
func (c *Component) WaitBatch(id assistantwire.ModelSwitchBatchID) {
	c.batches.Wait(id)
}

func (c *Component) routes() {
	full := func(fn http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if !c.full(r) {
				apierr.Write(w, http.StatusForbidden, i18n.Err("assistant-model_bulk.err_role"))
				return
			}
			fn(w, r)
		}
	}
	c.route("GET /api/v1/model-config/overrides", full(c.handleOverrides))
	c.route("POST /api/v1/model-config/switch-all", full(c.handleSwitchAll))
	c.route("POST /api/v1/model-config/reset-overrides", full(c.handleResetOverrides))
	if sh, ok := c.host.(SwitchSourcesHost); ok {
		c.registerSwitchSourcesRoute(sh)
	}
	if dh, ok := c.host.(DirectionPinsHost); ok {
		c.registerDirectionPinRoutes(dh)
	}
	if bh, ok := c.host.(BatchHost); ok {
		c.registerBatchRoutes(bh)
	}
	if ph, ok := c.host.(ProfileRoutesHost); ok {
		c.registerProfileRoutes(ph)
	}
	if ch, ok := c.host.(ConfigRoutesHost); ok {
		c.registerConfigRoutes(ch)
	}
}

func (c *Component) handleOverrides(w http.ResponseWriter, r *http.Request) {
	res, err := c.Overrides(r.Context())
	if err != nil {
		apierr.Write(w, http.StatusInternalServerError, err)
		return
	}
	apierr.WriteJSON(w, res)
}

func (c *Component) handleSwitchAll(w http.ResponseWriter, r *http.Request) {
	var in assistantwire.ModelSwitchAllRequest
	if err := DecodeSingleJSONObject(w, r, &in, maxBulkRequestBytes, false, CheckForbiddenObjectKeys); err != nil {
		c.bodyError(w, err, err)
		return
	}
	actorKind, actorName := RequestActor(r)
	res, status, err := c.SwitchAll(r.Context(), in, actorKind, actorName)
	if err != nil {
		apierr.Write(w, status, err)
		return
	}
	apierr.WriteJSON(w, res)
}

func (c *Component) handleResetOverrides(w http.ResponseWriter, r *http.Request) {
	var in assistantwire.ModelResetOverridesRequest
	if err := DecodeSingleJSONObject(w, r, &in, maxBulkRequestBytes, false, CheckForbiddenObjectKeys); err != nil {
		c.bodyError(w, err, err)
		return
	}
	res, err := c.ResetOverrides(r.Context(), in)
	if err != nil {
		apierr.Write(w, http.StatusInternalServerError, err)
		return
	}
	apierr.WriteJSON(w, res)
}

const (
	sharedPurpose    assistantwire.ModelPurposeID = "assistant"
	mainChatPurpose  assistantwire.ModelPurposeID = "assistant.main"
	supervisePurpose assistantwire.ModelPurposeID = "assistant.supervise"
)

func (c *Component) following(
	ctx context.Context,
	changed map[assistantwire.ModelPurposeID]assistantwire.ModelBindingSummary,
) func(assistantwire.ModelConversationRole) assistantwire.ModelBindingSummary {
	shared, main, bg := assistantwire.ModelBindingSummary{}, assistantwire.ModelBindingSummary{}, assistantwire.ModelBindingSummary{}
	if b, ok := changed[sharedPurpose]; ok {
		shared = b
	} else if _, _, _, _, effective, _, err := c.host.PurposeSnapshot(ctx, sharedPurpose); err == nil {
		shared = effective
	}
	if b, ok := changed[mainChatPurpose]; ok {
		main = b
	} else if _, _, _, own, effective, _, err := c.host.PurposeSnapshot(ctx, mainChatPurpose); err == nil {
		if !own {
			if b, ok := changed[sharedPurpose]; ok {
				main = b
			} else {
				main = effective
			}
		} else {
			main = effective
		}
	} else {
		main = shared
	}
	if b, ok := changed[supervisePurpose]; ok {
		bg = b
	} else if _, _, _, own, effective, _, err := c.host.PurposeSnapshot(ctx, supervisePurpose); err == nil {
		if !own {
			if b, ok := changed[sharedPurpose]; ok {
				bg = b
			} else {
				bg = effective
			}
		} else {
			bg = effective
		}
	} else {
		bg = shared
	}
	return func(role assistantwire.ModelConversationRole) assistantwire.ModelBindingSummary {
		switch role {
		case assistantwire.ModelConversationMain:
			return main
		case assistantwire.ModelConversationBackground:
			return bg
		default:
			return shared
		}
	}
}

func (c *Component) markFollowing(
	ctx context.Context,
	picks []assistantwire.ModelConversationPickOverride,
	after func(assistantwire.ModelConversationRole) assistantwire.ModelBindingSummary,
) []assistantwire.ModelConversationPickOverride {
	for i := range picks {
		p, a := &picks[i], after(picks[i].Role)
		p.LauncherChange, p.OtherEngine = false, false
		if p.Current.Provider == "" || a.Provider == "" || p.Current.Provider == a.Provider {
			continue
		}
		own, next := c.host.ConversationEngine(ctx, string(p.MachineID), string(p.SessionID)), c.host.ProviderEngine(ctx, a.Provider)
		if own != "" && next != "" && own != next {
			p.OtherEngine = true
		} else {
			p.LauncherChange = true
		}
	}
	return picks
}

func filterPinnedPicks(picks []assistantwire.ModelConversationPickOverride, pins map[string]assistantwire.DirectionModelPin) []assistantwire.ModelConversationPickOverride {
	if len(pins) == 0 || len(picks) == 0 {
		return picks
	}
	out := make([]assistantwire.ModelConversationPickOverride, 0, len(picks))
	for _, p := range picks {
		if pin, ok := pins[string(p.SessionID)]; ok && pin.Provider != "" {
			continue
		}
		out = append(out, p)
	}
	return out
}

func (c *Component) readCurrentPins(ctx context.Context) (map[string]assistantwire.DirectionModelPin, error) {
	if dh, ok := c.host.(DirectionPinsHost); ok {
		return dh.ReadDirectionPins(ctx)
	}
	return map[string]assistantwire.DirectionModelPin{}, nil
}

// Overrides lists current non-pinned conversation-level model picks and scheduled task model overrides.
func (c *Component) Overrides(ctx context.Context) (assistantwire.ModelOverridesSummary, error) {
	picks, err := c.host.ListConversationPicks(ctx)
	if err != nil {
		return assistantwire.ModelOverridesSummary{}, err
	}
	pins, err := c.readCurrentPins(ctx)
	if err != nil {
		return assistantwire.ModelOverridesSummary{}, err
	}
	picks = filterPinnedPicks(picks, pins)
	unlock := c.host.LockModels()
	routines, err := c.host.ListRoutineOverrides(ctx)
	unlock()
	if err != nil {
		return assistantwire.ModelOverridesSummary{}, err
	}
	if picks == nil {
		picks = []assistantwire.ModelConversationPickOverride{}
	}
	if routines == nil {
		routines = []assistantwire.ModelRoutineOverride{}
	}
	return assistantwire.ModelOverridesSummary{
		ConversationPicks: c.markFollowing(ctx, sortPicks(picks), c.following(ctx, nil)),
		RoutineOverrides:  sortRoutines(routines),
	}, nil
}

// ResetOverrides previews or clears non-pinned conversation model picks and/or scheduled routine overrides.
// Direction lead pinned models are independent and are never cleared here.
func (c *Component) ResetOverrides(ctx context.Context, req assistantwire.ModelResetOverridesRequest) (assistantwire.ModelResetOverridesResponse, error) {
	res := assistantwire.ModelResetOverridesResponse{
		DryRun:            req.DryRun,
		ConversationPicks: []assistantwire.ModelConversationPickOverride{},
		RoutineOverrides:  []assistantwire.ModelRoutineOverride{},
	}
	if req.ClearConversationPicks {
		picks, err := c.host.ListConversationPicks(ctx)
		if err != nil {
			return res, err
		}
		pins, err := c.readCurrentPins(ctx)
		if err != nil {
			return res, err
		}
		picks = filterPinnedPicks(picks, pins)
		if picks != nil {
			res.ConversationPicks = c.markFollowing(ctx, sortPicks(picks), c.following(ctx, nil))
		}
	}
	unlock := c.host.LockModels()
	if req.ClearRoutineOverrides {
		routines, err := c.host.ListRoutineOverrides(ctx)
		if err != nil {
			unlock()
			return res, err
		}
		if routines != nil {
			res.RoutineOverrides = sortRoutines(routines)
		}
		if !req.DryRun && len(res.RoutineOverrides) > 0 {
			if err := c.host.ClearRoutineOverrides(ctx, res.RoutineOverrides); err != nil {
				unlock()
				return res, err
			}
		}
	}
	unlock()
	if req.DryRun {
		return res, nil
	}
	if req.ClearConversationPicks && len(res.ConversationPicks) > 0 {
		if err := c.host.ClearConversationPicks(ctx, res.ConversationPicks); err != nil {
			return res, err
		}
	}
	res.Applied = len(res.ConversationPicks) > 0 || len(res.RoutineOverrides) > 0
	if res.Applied {
		c.host.NotifyModelConfigChanged(ctx, true)
	}
	return res, nil
}

func validBulkText(v string) bool {
	return len(v) <= maxBulkValueBytes && !strings.ContainsAny(v, "\r\n\t\x00")
}

func matchesEffective(effective assistantwire.ModelBindingSummary, provider assistantwire.ModelProviderID, reqModel, defaultModel, reqEffort string) bool {
	if effective.Provider != provider || effective.Effort != reqEffort {
		return false
	}
	wantModel := cmp.Or(reqModel, defaultModel)
	return effective.Model == wantModel
}

type resolvedSwitchTarget struct {
	req          assistantwire.ModelSwitchTarget
	summary      assistantwire.ModelBindingSummary
	isLauncher   bool
	launcherName string
	defaultModel string
}

func matchesBalancedTier(tier assistantwire.ModelBulkTierSnapshot, want []assistantwire.ModelBulkTierCandidateWrite) bool {
	if !tier.Balanced || tier.CandidatePolicy == assistantwire.CandidatePolicyOrdered || len(tier.Candidates) != len(want) {
		return false
	}
	for i, w := range want {
		cur := tier.Candidates[i]
		if cur.Provider != assistantwire.ModelProviderID("launcher."+w.Launcher) || cur.Model != w.Model || cur.Effort != w.Effort {
			return false
		}
	}
	return true
}

func normalizeSwitchMode(raw assistantwire.ModelSwitchMode) (assistantwire.ModelSwitchMode, bool) {
	switch assistantwire.ModelSwitchMode(strings.TrimSpace(string(raw))) {
	case "", assistantwire.ModelSwitchModeSmooth:
		return assistantwire.ModelSwitchModeSmooth, true
	case assistantwire.ModelSwitchModeImmediate:
		return assistantwire.ModelSwitchModeImmediate, true
	case assistantwire.ModelSwitchModeBalanced:
		return assistantwire.ModelSwitchModeBalanced, true
	default:
		return "", false
	}
}

// SwitchAll previews (when req.DryRun) or atomically applies smooth, immediate, or balanced model switching while
// obeying FollowsDefault: true (never writing ordinary single-conversation model locks) and automatically skipping
// pinned direction leads.
func (c *Component) SwitchAll(ctx context.Context, req assistantwire.ModelSwitchAllRequest, actorKind, actorName string) (assistantwire.ModelSwitchAllResponse, int, error) {
	mode, okMode := normalizeSwitchMode(req.Mode)
	if !okMode {
		return assistantwire.ModelSwitchAllResponse{}, http.StatusBadRequest, i18n.Err("assistant-model_bulk.err_mode_invalid")
	}
	tiersMode, okTiersMode := normalizeTiersMode(req.TiersMode)
	if !okTiersMode {
		return assistantwire.ModelSwitchAllResponse{}, http.StatusBadRequest, i18n.Err("assistant-model_bulk.err_invalid_input")
	}

	req.Provider = assistantwire.ModelProviderID(strings.TrimSpace(string(req.Provider)))
	req.Model = strings.TrimSpace(req.Model)
	req.Effort = strings.TrimSpace(req.Effort)

	var rawTargets []assistantwire.ModelSwitchTarget
	if mode == assistantwire.ModelSwitchModeBalanced {
		if len(req.Sources) < 2 || len(req.Sources) > 3 {
			return assistantwire.ModelSwitchAllResponse{}, http.StatusBadRequest, i18n.Err("assistant-model_bulk.err_balanced_sources_count")
		}
		rawTargets = make([]assistantwire.ModelSwitchTarget, len(req.Sources))
		seenProv := map[assistantwire.ModelProviderID]bool{}
		for i, src := range req.Sources {
			src.Provider = assistantwire.ModelProviderID(strings.TrimSpace(string(src.Provider)))
			src.Model = strings.TrimSpace(src.Model)
			src.Effort = strings.TrimSpace(src.Effort)
			if src.Provider == "" {
				return assistantwire.ModelSwitchAllResponse{}, http.StatusBadRequest, i18n.Err("assistant-model_bulk.err_provider_required")
			}
			if !validBulkText(string(src.Provider)) || !validBulkText(src.Model) || !validBulkText(src.Effort) {
				return assistantwire.ModelSwitchAllResponse{}, http.StatusBadRequest, i18n.Err("assistant-model_bulk.err_invalid_input")
			}
			if seenProv[src.Provider] {
				return assistantwire.ModelSwitchAllResponse{}, http.StatusBadRequest, i18n.Err("assistant-model_bulk.err_balanced_duplicate")
			}
			seenProv[src.Provider] = true
			rawTargets[i] = src
		}
	} else {
		if req.Provider == "" && len(req.Sources) == 1 {
			req.Provider = assistantwire.ModelProviderID(strings.TrimSpace(string(req.Sources[0].Provider)))
			req.Model = strings.TrimSpace(req.Sources[0].Model)
			req.Effort = strings.TrimSpace(req.Sources[0].Effort)
		}
		if req.Provider == "" {
			return assistantwire.ModelSwitchAllResponse{}, http.StatusBadRequest, i18n.Err("assistant-model_bulk.err_provider_required")
		}
		if !validBulkText(string(req.Provider)) || !validBulkText(req.Model) || !validBulkText(req.Effort) {
			return assistantwire.ModelSwitchAllResponse{}, http.StatusBadRequest, i18n.Err("assistant-model_bulk.err_invalid_input")
		}
		rawTargets = []assistantwire.ModelSwitchTarget{{Provider: req.Provider, Model: req.Model, Effort: req.Effort}}
	}

	lang := c.host.RequestCtxLang(ctx)
	res := assistantwire.ModelSwitchAllResponse{
		Mode:                    mode,
		DryRun:                  req.DryRun,
		Purposes:                []assistantwire.ModelBulkPurposeChange{},
		Tiers:                   []assistantwire.ModelBulkTierChange{},
		Skipped:                 []assistantwire.ModelBulkSkippedItem{},
		ConversationPicks:       []assistantwire.ModelConversationPickOverride{},
		AutoHandoffs:            []assistantwire.ModelSwitchAutoHandoffItem{},
		PinnedDirectionsSkipped: []assistantwire.PinnedDirectionSkipped{},
		RoutineOverrides:        []assistantwire.ModelRoutineOverride{},
	}

	v4, hasV4 := c.host.(SwitchV4Host)
	dh, hasDH := c.host.(DirectionPinsHost)

	unlock := c.host.LockModels()
	unlocked := false
	release := func() {
		if !unlocked {
			unlocked = true
			unlock()
		}
	}
	defer release()

	// Resolve and validate all selected targets.
	targets := make([]resolvedSwitchTarget, 0, len(rawTargets))
	for _, rt := range rawTargets {
		if hasV4 && v4.SourceNotLoggedIn(ctx, rt.Provider) {
			return res, http.StatusBadRequest, i18n.Err("assistant-model_bulk.err_source_not_logged_in")
		}
		providerName, isLauncher, defaultModel, ok := c.host.ModelProviderInfo(ctx, rt.Provider)
		if !ok {
			return res, http.StatusBadRequest, i18n.Err("assistant-model_bulk.err_provider_missing")
		}
		launcherName, hasPrefix := strings.CutPrefix(string(rt.Provider), "launcher.")
		if !isLauncher || !hasPrefix {
			launcherName = ""
		}
		summary := assistantwire.ModelBindingSummary{
			Provider:     rt.Provider,
			ProviderName: cmp.Or(providerName, string(rt.Provider)),
			Model:        cmp.Or(rt.Model, defaultModel),
			Effort:       rt.Effort,
		}
		targets = append(targets, resolvedSwitchTarget{
			req:          rt,
			summary:      summary,
			isLauncher:   isLauncher && launcherName != "",
			launcherName: launcherName,
			defaultModel: defaultModel,
		})
	}
	primary := targets[0]
	res.Target = primary.summary
	if len(targets) > 1 {
		res.Targets = make([]assistantwire.ModelBindingSummary, len(targets))
		for i, t := range targets {
			res.Targets[i] = t.summary
		}
	}

	// Validate optional inline direction pin updates (for symmetric undo when bundled in the same request).
	currentPins := map[string]assistantwire.DirectionModelPin{}
	if hasDH {
		var err error
		currentPins, err = dh.ReadDirectionPins(ctx)
		if err != nil {
			return res, http.StatusInternalServerError, err
		}
	}
	effectivePins := maps.Clone(currentPins)
	updateDirectionPins := false
	leadMachines := map[wireids.ConversationID]wireids.MachineID{}
	if len(req.DirectionPinUpdates) > 0 && hasDH {
		leads, err := dh.ListDirectionLeadInfos(ctx)
		if err != nil {
			return res, http.StatusInternalServerError, err
		}
		leadSet := map[wireids.ConversationID]bool{}
		for _, l := range leads {
			leadSet[l.DirectionID] = true
			leadMachines[l.DirectionID] = l.MachineID
		}
		now := time.Now().UTC()
		for _, upd := range req.DirectionPinUpdates {
			dirID := wireids.ConversationID(strings.TrimSpace(string(upd.DirectionID)))
			if dirID == "" || !leadSet[dirID] {
				return res, http.StatusBadRequest, i18n.Err("assistant-model_bulk.err_pin_not_direction")
			}
			if upd.Clear {
				if _, had := effectivePins[string(dirID)]; had {
					delete(effectivePins, string(dirID))
					updateDirectionPins = true
				}
				continue
			}
			prov := assistantwire.ModelProviderID(strings.TrimSpace(string(upd.Provider)))
			model := strings.TrimSpace(upd.Model)
			effort := strings.TrimSpace(upd.Effort)
			if prov == "" || !validBulkText(string(prov)) || !validBulkText(model) || !validBulkText(effort) {
				return res, http.StatusBadRequest, i18n.Err("assistant-model_bulk.err_invalid_input")
			}
			if err := dh.ValidateDirectionPinTarget(ctx, prov, model, effort); err != nil {
				return res, http.StatusBadRequest, err
			}
			prev, had := effectivePins[string(dirID)]
			nextPin := assistantwire.DirectionModelPin{
				DirectionID: dirID,
				Provider:    prov,
				Model:       model,
				Effort:      effort,
				UpdatedAt:   now,
			}
			if !had || prev.Provider != nextPin.Provider || prev.Model != nextPin.Model || prev.Effort != nextPin.Effort {
				effectivePins[string(dirID)] = nextPin
				updateDirectionPins = true
			}
		}
	}

	// Pick the first compatible target for purpose id (in smooth/immediate there is only 1 target; in balanced mode
	// if source 0 is e.g. background-only or incompatible, fallback to the first compatible selected source).
	pickPurposeTarget := func(id assistantwire.ModelPurposeID) (resolvedSwitchTarget, assistantwire.ModelBulkSkipCode, string, error) {
		var firstCode assistantwire.ModelBulkSkipCode
		var firstReason string
		for _, cand := range targets {
			code, reason, err := c.host.ValidatePurposeTarget(ctx, id, cand.req.Provider, cand.req.Model, cand.req.Effort)
			if err != nil {
				return resolvedSwitchTarget{}, "", "", err
			}
			if code == "" {
				return cand, "", "", nil
			}
			if firstCode == "" {
				firstCode, firstReason = code, reason
			}
		}
		return resolvedSwitchTarget{}, firstCode, firstReason, nil
	}

	parentTarget := map[assistantwire.ModelPurposeID]resolvedSwitchTarget{}
	changedPurposeTargets := map[assistantwire.ModelPurposeID]assistantwire.ModelBindingSummary{}
	var purposeWrites []assistantwire.ModelBulkPurposeWrite
	balancedFallbacks := map[string][]assistantwire.PurposeFallbackBinding{}

	recordBalancedFallbacks := func(id assistantwire.ModelPurposeID, chosen resolvedSwitchTarget) {
		if mode != assistantwire.ModelSwitchModeBalanced || !hasV4 {
			return
		}
		var list []assistantwire.PurposeFallbackBinding
		for _, cand := range targets {
			if cand.req.Provider == chosen.req.Provider {
				continue
			}
			if v4.IsDirectAPIFallbackCallable(ctx, cand.req.Provider, cand.req.Model, cand.req.Effort) {
				list = append(list, assistantwire.PurposeFallbackBinding{
					Provider: string(cand.req.Provider),
					Model:    cand.req.Model,
					Effort:   cand.req.Effort,
				})
			}
		}
		if len(list) > 0 {
			balancedFallbacks[string(id)] = list
		}
	}

	for _, id := range c.host.CategoryPurposeIDs() {
		name, _, editable, _, effective, _, err := c.host.PurposeSnapshot(ctx, id)
		if err != nil {
			return res, http.StatusInternalServerError, err
		}
		if !editable {
			res.Skipped = append(res.Skipped, assistantwire.ModelBulkSkippedItem{
				PurposeID: id,
				Name:      name,
				Code:      assistantwire.ModelBulkSkipReadOnly,
				Reason:    i18n.T(lang, "assistant-model_bulk.skip_read_only"),
			})
			continue
		}
		chosen, skipCode, reason, err := pickPurposeTarget(id)
		if err != nil {
			return res, http.StatusInternalServerError, err
		}
		if skipCode != "" {
			res.Skipped = append(res.Skipped, assistantwire.ModelBulkSkippedItem{
				PurposeID: id,
				Name:      name,
				Code:      skipCode,
				Reason:    reason,
			})
			continue
		}
		parentTarget[id] = chosen
		recordBalancedFallbacks(id, chosen)
		if matchesEffective(effective, chosen.req.Provider, chosen.req.Model, chosen.defaultModel, chosen.req.Effort) {
			res.Skipped = append(res.Skipped, assistantwire.ModelBulkSkippedItem{
				PurposeID: id,
				Name:      name,
				Code:      assistantwire.ModelBulkSkipAlreadyMatches,
				Reason:    i18n.T(lang, "assistant-model_bulk.skip_already_matches"),
			})
			continue
		}
		res.Purposes = append(res.Purposes, assistantwire.ModelBulkPurposeChange{
			PurposeID: id,
			Name:      name,
			Before:    effective,
			After:     chosen.summary,
		})
		changedPurposeTargets[id] = chosen.summary
		purposeWrites = append(purposeWrites, assistantwire.ModelBulkPurposeWrite{
			PurposeID: id,
			Provider:  chosen.req.Provider,
			Model:     chosen.req.Model,
			Effort:    chosen.req.Effort,
		})
	}

	if req.IncludeSubPurposes {
		for _, id := range c.host.SubPurposeIDs() {
			name, parent, editable, hasOverride, effective, _, err := c.host.PurposeSnapshot(ctx, id)
			if err != nil {
				return res, http.StatusInternalServerError, err
			}
			if !editable {
				res.Skipped = append(res.Skipped, assistantwire.ModelBulkSkippedItem{
					PurposeID:  id,
					Name:       name,
					SubPurpose: true,
					Code:       assistantwire.ModelBulkSkipReadOnly,
					Reason:     i18n.T(lang, "assistant-model_bulk.skip_read_only"),
				})
				continue
			}
			chosen, skipCode, reason, err := pickPurposeTarget(id)
			if err != nil {
				return res, http.StatusInternalServerError, err
			}
			if skipCode != "" {
				res.Skipped = append(res.Skipped, assistantwire.ModelBulkSkippedItem{
					PurposeID:  id,
					Name:       name,
					SubPurpose: true,
					Code:       skipCode,
					Reason:     reason,
				})
				continue
			}
			if matchesEffective(effective, chosen.req.Provider, chosen.req.Model, chosen.defaultModel, chosen.req.Effort) {
				if hasOverride {
					res.Skipped = append(res.Skipped, assistantwire.ModelBulkSkippedItem{
						PurposeID:  id,
						Name:       name,
						SubPurpose: true,
						Code:       assistantwire.ModelBulkSkipAlreadyMatches,
						Reason:     i18n.T(lang, "assistant-model_bulk.skip_already_matches"),
					})
				}
				continue
			}
			pt, parentMatched := parentTarget[parent]
			sameAsParent := parentMatched && pt.req.Provider == chosen.req.Provider && pt.req.Model == chosen.req.Model && pt.req.Effort == chosen.req.Effort
			if hasOverride {
				res.Purposes = append(res.Purposes, assistantwire.ModelBulkPurposeChange{
					PurposeID:  id,
					Name:       name,
					SubPurpose: true,
					Before:     effective,
					After:      chosen.summary,
				})
				changedPurposeTargets[id] = chosen.summary
				if sameAsParent {
					purposeWrites = append(purposeWrites, assistantwire.ModelBulkPurposeWrite{
						PurposeID:     id,
						ClearOverride: true,
					})
				} else {
					purposeWrites = append(purposeWrites, assistantwire.ModelBulkPurposeWrite{
						PurposeID: id,
						Provider:  chosen.req.Provider,
						Model:     chosen.req.Model,
						Effort:    chosen.req.Effort,
					})
				}
			} else if !sameAsParent {
				res.Purposes = append(res.Purposes, assistantwire.ModelBulkPurposeChange{
					PurposeID:  id,
					Name:       name,
					SubPurpose: true,
					Before:     effective,
					After:      chosen.summary,
				})
				changedPurposeTargets[id] = chosen.summary
				purposeWrites = append(purposeWrites, assistantwire.ModelBulkPurposeWrite{
					PurposeID: id,
					Provider:  chosen.req.Provider,
					Model:     chosen.req.Model,
					Effort:    chosen.req.Effort,
				})
			}
		}
	}

	// Agent preset tiers (and auto-created "平衡使用" profile in balanced mode when no profile is active).
	var tierWrites []assistantwire.ModelBulkTierWrite
	var activeProfileID assistantwire.ModelProfileID
	willCreateProfile := false
	saveBalanced, activateProfile := false, false
	createProfileName := i18n.T(lang, "assistant-model_bulk.balanced_profile_name")
	createProfileDesc := i18n.T(lang, "assistant-model_bulk.balanced_profile_desc")
	includeTiers := req.IncludeTiers || mode == assistantwire.ModelSwitchModeBalanced

	if includeTiers {
		profileID, profileName, tiers, hasActive, err := c.host.ActiveProfileTiers(ctx)
		if err != nil {
			return res, http.StatusInternalServerError, err
		}
		activeProfileID = profileID
		res.ActiveProfileID = profileID
		res.ActiveProfileName = profileName

		if !hasActive && mode == assistantwire.ModelSwitchModeBalanced {
			willCreateProfile = true
			res.WillCreateProfile = true
			res.ActiveProfileName = createProfileName
			// Preview seeded core & dev tiers that the auto-created profile will carry.
			_, _, _, _, assistantEff, _, _ := c.host.PurposeSnapshot(ctx, sharedPurpose)
			_, _, _, _, agentEff, _, _ := c.host.PurposeSnapshot(ctx, "agent.new")
			tiers = []assistantwire.ModelBulkTierSnapshot{
				{Tier: "core", Current: assistantEff},
				{Tier: "dev", Current: agentEff},
			}
			hasActive = true
		}

		if !hasActive {
			res.Skipped = append(res.Skipped, assistantwire.ModelBulkSkippedItem{
				Name:   i18n.T(lang, "assistant-model_bulk.tiers_label"),
				Code:   assistantwire.ModelBulkSkipNoActiveProfile,
				Reason: i18n.T(lang, "assistant-model_bulk.skip_no_active_profile"),
			})
		} else if len(tiers) > 0 {
			if mode == assistantwire.ModelSwitchModeBalanced {
				for _, tier := range tiers {
					var cands []assistantwire.ModelBulkTierCandidateWrite
					var candSummaries []assistantwire.ModelBindingSummary
					var lastCode assistantwire.ModelBulkSkipCode
					var lastReason string
					for _, t := range targets {
						if !t.isLauncher {
							lastCode = assistantwire.ModelBulkSkipLauncherRequired
							lastReason = i18n.T(lang, "assistant-model_bulk.skip_launcher_required")
							continue
						}
						effort := t.req.Effort
						if effort == "" {
							var err error
							if effort, err = c.tierEffort(ctx, tier.Tier, t.launcherName, t.req.Model, poolCandidateEffort(tier, t.req.Provider)); err != nil {
								return res, http.StatusInternalServerError, err
							}
						}
						skipCode, reason, err := c.host.ValidateTierTarget(ctx, tier.Tier, t.launcherName, t.req.Model, effort)
						if err != nil {
							return res, http.StatusInternalServerError, err
						}
						if skipCode != "" {
							lastCode, lastReason = skipCode, reason
							continue
						}
						cands = append(cands, assistantwire.ModelBulkTierCandidateWrite{
							Launcher: t.launcherName,
							Model:    t.req.Model,
							Effort:   effort,
						})
						after := t.summary
						after.Effort = effort
						candSummaries = append(candSummaries, after)
					}
					if len(cands) == 0 {
						res.Skipped = append(res.Skipped, assistantwire.ModelBulkSkippedItem{
							Tier:   tier.Tier,
							Name:   string(tier.Tier),
							Code:   cmp.Or(lastCode, assistantwire.ModelBulkSkipLauncherRequired),
							Reason: cmp.Or(lastReason, i18n.T(lang, "assistant-model_bulk.skip_launcher_required")),
						})
						continue
					}
					if !willCreateProfile && matchesBalancedTier(tier, cands) {
						res.Skipped = append(res.Skipped, assistantwire.ModelBulkSkippedItem{
							Tier:   tier.Tier,
							Name:   string(tier.Tier),
							Code:   assistantwire.ModelBulkSkipAlreadyMatches,
							Reason: i18n.T(lang, "assistant-model_bulk.skip_already_matches"),
						})
						continue
					}
					res.Tiers = append(res.Tiers, assistantwire.ModelBulkTierChange{
						Tier:            tier.Tier,
						Before:          tier.Current,
						After:           candSummaries[0],
						AfterCandidates: candSummaries,
						CandidatePolicy: assistantwire.CandidatePolicyPace,
						Balanced:        len(cands) > 1,
					})
					tierWrites = append(tierWrites, assistantwire.ModelBulkTierWrite{
						Tier:            tier.Tier,
						Launcher:        cands[0].Launcher,
						Model:           cands[0].Model,
						Effort:          cands[0].Effort,
						Candidates:      cands,
						CandidatePolicy: assistantwire.CandidatePolicyPace,
						Balanced:        len(cands) > 1,
					})
				}
			} else if !primary.isLauncher {
				for _, tier := range tiers {
					res.Skipped = append(res.Skipped, assistantwire.ModelBulkSkippedItem{
						Tier:   tier.Tier,
						Name:   string(tier.Tier),
						Code:   assistantwire.ModelBulkSkipLauncherRequired,
						Reason: i18n.T(lang, "assistant-model_bulk.skip_launcher_required"),
					})
				}
			} else {
				// A single model replacing a balanced pool keeps the pool in the saved balanced plan first. The saved
				// plan itself is never written over: in use, the switch moves to the profile it was switched to from
				// (or, with none left, keeps the pools).
				keepPools := tiersMode == assistantwire.ModelSwitchTiersKeepBalanced
				sp, hasSP := c.host.(SavedBalancedHost)
				var savedPlan assistantwire.ModelSavedBalancedPlan
				if hasSP {
					var err error
					if savedPlan, err = sp.SavedBalancedPlan(ctx); err != nil {
						return res, http.StatusInternalServerError, err
					}
				}
				if profileID == SavedBalancedProfileID {
					if savedPlan.ReturnProfileID != "" && !keepPools && hasV4 {
						activeProfileID, tiers = savedPlan.ReturnProfileID, savedPlan.ReturnTiers
						res.ActiveProfileID, res.ActiveProfileName = savedPlan.ReturnProfileID, savedPlan.ReturnProfileName
						res.LeftSavedBalancedProfile, activateProfile = true, true
					} else {
						tiersMode = assistantwire.ModelSwitchTiersKeepBalanced
					}
					keepPools = true
				}
				res.TiersMode = tiersMode
				replacesPool := false
				for _, tier := range tiers {
					if keepPools && isBalancedPool(tier) {
						res.Skipped = append(res.Skipped, assistantwire.ModelBulkSkippedItem{
							Tier:   tier.Tier,
							Name:   string(tier.Tier),
							Code:   assistantwire.ModelBulkSkipBalancedKept,
							Reason: i18n.T(lang, "assistant-model_bulk.skip_balanced_kept"),
						})
						continue
					}
					effort := primary.req.Effort
					if effort == "" {
						var err error
						if effort, err = c.tierEffort(ctx, tier.Tier, primary.launcherName, primary.req.Model, tier.Current.Effort); err != nil {
							return res, http.StatusInternalServerError, err
						}
					}
					if !tier.MultiCandidate && !tier.Balanced && tier.Launcher == primary.launcherName && tier.Current.Model == primary.req.Model && tier.Current.Effort == effort {
						res.Skipped = append(res.Skipped, assistantwire.ModelBulkSkippedItem{
							Tier:   tier.Tier,
							Name:   string(tier.Tier),
							Code:   assistantwire.ModelBulkSkipAlreadyMatches,
							Reason: i18n.T(lang, "assistant-model_bulk.skip_already_matches"),
						})
						continue
					}
					skipCode, reason, err := c.host.ValidateTierTarget(ctx, tier.Tier, primary.launcherName, primary.req.Model, effort)
					if err != nil {
						return res, http.StatusInternalServerError, err
					}
					if skipCode != "" {
						res.Skipped = append(res.Skipped, assistantwire.ModelBulkSkippedItem{
							Tier:   tier.Tier,
							Name:   string(tier.Tier),
							Code:   skipCode,
							Reason: reason,
						})
						continue
					}
					after := primary.summary
					after.Effort = effort
					res.Tiers = append(res.Tiers, assistantwire.ModelBulkTierChange{
						Tier:   tier.Tier,
						Before: tier.Current,
						After:  after,
					})
					tierWrites = append(tierWrites, assistantwire.ModelBulkTierWrite{
						Tier:     tier.Tier,
						Launcher: primary.launcherName,
						Model:    primary.req.Model,
						Effort:   effort,
					})
					replacesPool = replacesPool || isBalancedPool(tier)
				}
				if replacesPool && hasSP && hasV4 {
					saveBalanced = true
					res.SavedBalancedProfileID = SavedBalancedProfileID
					res.SavedBalancedProfileName = i18n.T(lang, "assistant-model_bulk.saved_balanced_profile_name")
					res.SavedBalancedProfileNew = !savedPlan.Exists
				}
			}
		}
	}

	if req.ClearRoutineOverrides {
		routines, err := c.host.ListRoutineOverrides(ctx)
		if err != nil {
			return res, http.StatusInternalServerError, err
		}
		if routines != nil {
			res.RoutineOverrides = sortRoutines(routines)
		}
	}

	after := c.following(ctx, changedPurposeTargets)
	updateFallbacks := mode == assistantwire.ModelSwitchModeBalanced && len(balancedFallbacks) > 0

	// Build resident conversation auto-handoff preview + pinned direction skipped list.
	collectConversationPlan := func() ([]assistantwire.ModelConversationPickOverride, []assistantwire.ModelSwitchAutoHandoffItem, []assistantwire.PinnedDirectionSkipped, error) {
		var picks []assistantwire.ModelConversationPickOverride
		pickSet := map[string]bool{}
		if req.ClearConversationPicks || hasV4 {
			rawPicks, err := c.host.ListConversationPicks(ctx)
			if err != nil {
				return nil, nil, nil, err
			}
			filtered := filterPinnedPicks(rawPicks, effectivePins)
			if req.ClearConversationPicks {
				picks = c.markFollowing(ctx, sortPicks(filtered), after)
			}
			for _, p := range filtered {
				pickSet[string(p.SessionID)] = true
			}
		}
		var autoHandoffs []assistantwire.ModelSwitchAutoHandoffItem
		var pinnedSkipped []assistantwire.PinnedDirectionSkipped
		if hasV4 {
			residents, err := v4.ListResidentConversations(ctx)
			if err != nil {
				return nil, nil, nil, err
			}
			for _, rc := range residents {
				if rc.DirectionID != "" {
					if pin, pinned := effectivePins[string(rc.DirectionID)]; pinned && pin.Provider != "" {
						name, _, defModel, _ := c.host.ModelProviderInfo(ctx, pin.Provider)
						pinnedSkipped = append(pinnedSkipped, assistantwire.PinnedDirectionSkipped{
							DirectionID: rc.DirectionID,
							Name:        rc.Title,
							Pin: assistantwire.ModelBindingSummary{
								Provider:     pin.Provider,
								ProviderName: cmp.Or(name, strings.TrimPrefix(string(pin.Provider), "launcher.")),
								Model:        cmp.Or(pin.Model, defModel),
								Effort:       pin.Effort,
							},
						})
						continue
					}
				}
				hadLock := pickSet[string(rc.SessionID)]
				if hadLock && !req.ClearConversationPicks {
					continue // keeping its own lock: will not follow defaults
				}
				afterBinding := after(rc.Role)
				if afterBinding.Provider == "" {
					continue
				}
				ownEngine := cmp.Or(rc.Engine, c.host.ConversationEngine(ctx, string(rc.MachineID), string(rc.SessionID)))
				nextEngine := c.host.ProviderEngine(ctx, afterBinding.Provider)
				if ownEngine != "" && nextEngine != "" && ownEngine != nextEngine {
					autoHandoffs = append(autoHandoffs, assistantwire.ModelSwitchAutoHandoffItem{
						SessionID:   rc.SessionID,
						MachineID:   rc.MachineID,
						Title:       rc.Title,
						Role:        rc.Role,
						Current:     rc.Current,
						Target:      afterBinding,
						OtherEngine: true,
						HadLock:     hadLock,
						Immediate:   mode == assistantwire.ModelSwitchModeImmediate,
						Busy:        rc.Busy,
					})
				}
			}
		}
		if picks == nil {
			picks = []assistantwire.ModelConversationPickOverride{}
		}
		if autoHandoffs == nil {
			autoHandoffs = []assistantwire.ModelSwitchAutoHandoffItem{}
		}
		if pinnedSkipped == nil {
			pinnedSkipped = []assistantwire.PinnedDirectionSkipped{}
		}
		return picks, autoHandoffs, pinnedSkipped, nil
	}

	if req.DryRun {
		release()
		picks, autoHandoffs, pinnedSkipped, err := collectConversationPlan()
		if err != nil {
			return res, http.StatusInternalServerError, err
		}
		res.ConversationPicks = picks
		res.AutoHandoffs = autoHandoffs
		res.PinnedDirectionsSkipped = pinnedSkipped
		res.RollbackAvailable = len(purposeWrites) > 0 || len(tierWrites) > 0 || willCreateProfile || updateFallbacks || updateDirectionPins || activateProfile
		return res, http.StatusOK, nil
	}

	changedGlobal := len(purposeWrites) > 0 || len(tierWrites) > 0 || willCreateProfile || updateFallbacks || updateDirectionPins || activateProfile
	if changedGlobal {
		if hasV4 {
			applyRes, err := v4.ApplyBulkChangesV4(ctx, actorKind, actorName, BulkApplyOptions{
				Purposes:                purposeWrites,
				ProfileID:               activeProfileID,
				CreateProfile:           willCreateProfile,
				CreateProfileName:       createProfileName,
				CreateProfileDesc:       createProfileDesc,
				Tiers:                   tierWrites,
				UpdatePurposeFallbacks:  updateFallbacks,
				PurposeFallbacks:        balancedFallbacks,
				UpdateDirectionPins:     updateDirectionPins,
				DirectionPins:           effectivePins,
				SaveBalancedProfile:     saveBalanced,
				SavedBalancedProfileID:  SavedBalancedProfileID,
				SaveBalancedProfileName: i18n.T(lang, "assistant-model_bulk.saved_balanced_profile_name"),
				SaveBalancedProfileDesc: i18n.T(lang, "assistant-model_bulk.saved_balanced_profile_desc"),
				ActivateProfile:         activateProfile,
			})
			if err != nil {
				status := http.StatusInternalServerError
				var m *i18n.Message
				if errors.As(err, &m) && strings.HasPrefix(m.Key, "assistant-model") {
					status = http.StatusBadRequest
				}
				return res, status, err
			}
			res.RollbackAvailable = applyRes.RollbackID != ""
			res.RollbackID = applyRes.RollbackID
			if applyRes.ActiveProfileID != "" {
				res.ActiveProfileID = applyRes.ActiveProfileID
			}
			if applyRes.CreatedProfileID != "" {
				res.CreatedProfileID = applyRes.CreatedProfileID
			}
			if saveBalanced {
				res.SavedBalancedProfileNew = applyRes.SavedBalancedProfileNew
			}
		} else {
			rollbackID, err := c.host.ApplyBulkChanges(ctx, actorKind, actorName, purposeWrites, activeProfileID, tierWrites)
			if err != nil {
				status := http.StatusInternalServerError
				var m *i18n.Message
				if errors.As(err, &m) && strings.HasPrefix(m.Key, "assistant-model") {
					status = http.StatusBadRequest
				}
				return res, status, err
			}
			res.RollbackAvailable = rollbackID != ""
			res.RollbackID = rollbackID
		}
	}
	if req.ClearRoutineOverrides && len(res.RoutineOverrides) > 0 {
		if err := c.host.ClearRoutineOverrides(ctx, res.RoutineOverrides); err != nil {
			return res, http.StatusInternalServerError, err
		}
	}
	release()

	picks, autoHandoffs, pinnedSkipped, err := collectConversationPlan()
	if err != nil {
		return res, http.StatusInternalServerError, err
	}
	res.ConversationPicks = picks
	res.AutoHandoffs = autoHandoffs
	res.PinnedDirectionsSkipped = pinnedSkipped

	if req.ClearConversationPicks && len(res.ConversationPicks) > 0 {
		if err := c.host.ClearConversationPicks(ctx, res.ConversationPicks); err != nil {
			return res, http.StatusInternalServerError, err
		}
	}

	if updateDirectionPins && hasDH {
		for _, upd := range req.DirectionPinUpdates {
			dirID := wireids.ConversationID(strings.TrimSpace(string(upd.DirectionID)))
			if dirID == "" {
				continue
			}
			var pin *assistantwire.DirectionModelPin
			if p, ok := effectivePins[string(dirID)]; ok {
				cp := p
				pin = &cp
			}
			_, _, _ = dh.HandoffDirectionPin(ctx, dirID, leadMachines[dirID], pin)
		}
	}

	// Mode="immediate": launch immediate safe handoffs ONLY for main + unpinned leads/background (never ordinary conversations).
	startedBatch := false
	if mode == assistantwire.ModelSwitchModeImmediate && len(res.AutoHandoffs) > 0 {
		if bh, ok := c.host.(BatchHost); ok && primary.isLauncher {
			var immediateTargets []assistantwire.ModelSwitchAutoHandoffItem
			for _, item := range res.AutoHandoffs {
				if item.Immediate && item.OtherEngine {
					immediateTargets = append(immediateTargets, item)
				}
			}
			if len(immediateTargets) > 0 {
				batchStatus := c.batches.Start(ctx, bh, mode, primary.summary, primary.launcherName, primary.req.Model, primary.req.Effort, immediateTargets)
				res.BatchID = batchStatus.BatchID
				res.Batch = &batchStatus
				startedBatch = true
			}
		}
	}

	changedOverrides := (req.ClearConversationPicks && len(res.ConversationPicks) > 0) ||
		(req.ClearRoutineOverrides && len(res.RoutineOverrides) > 0)
	res.Applied = changedGlobal || changedOverrides || startedBatch
	if res.Applied {
		c.host.NotifyModelConfigChanged(ctx, changedOverrides || updateDirectionPins)
	}
	return res, http.StatusOK, nil
}

func sortPicks(list []assistantwire.ModelConversationPickOverride) []assistantwire.ModelConversationPickOverride {
	if list == nil {
		return []assistantwire.ModelConversationPickOverride{}
	}
	slices.SortFunc(list, func(a, b assistantwire.ModelConversationPickOverride) int {
		return strings.Compare(string(a.SessionID), string(b.SessionID))
	})
	return list
}

func sortRoutines(list []assistantwire.ModelRoutineOverride) []assistantwire.ModelRoutineOverride {
	if list == nil {
		return []assistantwire.ModelRoutineOverride{}
	}
	slices.SortFunc(list, func(a, b assistantwire.ModelRoutineOverride) int {
		return strings.Compare(string(a.TaskID), string(b.TaskID))
	})
	return list
}
