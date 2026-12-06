package modelbulk

import (
	"cmp"
	"context"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/wireids"
)

// DirectionPinsKey is the independent settings key storing direction lead pinned models.
// It is completely separate from assistant.model_picks and is never cleared by DropModelPicks.
const DirectionPinsKey = "assistant.direction_model_pins"

// SettingsStore is the minimal durable key-value setting store used by DirectionPinBook.
type SettingsStore interface {
	Setting(ctx context.Context, key string, out any) (bool, error)
	PutSetting(ctx context.Context, key string, v any) error
}

// DirectionPinBook caches independent direction lead model pins in memory while persisting to DirectionPinsKey.
// The zero value is ready for use and loads lazily on first access.
type DirectionPinBook struct {
	mu     sync.Mutex
	write  sync.Mutex
	loaded bool
	m      map[string]assistantwire.DirectionModelPin
}

func (b *DirectionPinBook) loadLocked(ctx context.Context, st SettingsStore) (map[string]assistantwire.DirectionModelPin, error) {
	if b.loaded {
		return b.m, nil
	}
	m := map[string]assistantwire.DirectionModelPin{}
	if st != nil {
		if _, err := st.Setting(ctx, DirectionPinsKey, &m); err != nil {
			return nil, err
		}
	}
	if m == nil {
		m = map[string]assistantwire.DirectionModelPin{}
	}
	b.m, b.loaded = m, true
	return m, nil
}

// Get returns the pinned model for dirID when pinned.
func (b *DirectionPinBook) Get(ctx context.Context, st SettingsStore, dirID string) (assistantwire.DirectionModelPin, bool, error) {
	dirID = strings.TrimSpace(dirID)
	if dirID == "" {
		return assistantwire.DirectionModelPin{}, false, nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	m, err := b.loadLocked(ctx, st)
	if err != nil {
		return assistantwire.DirectionModelPin{}, false, err
	}
	p, ok := m[dirID]
	return p, ok && p.Provider != "", nil
}

// All returns a cloned snapshot of all direction lead pinned models.
func (b *DirectionPinBook) All(ctx context.Context, st SettingsStore) (map[string]assistantwire.DirectionModelPin, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	m, err := b.loadLocked(ctx, st)
	if err != nil {
		return nil, err
	}
	return maps.Clone(m), nil
}

// Set persists a single direction lead pin.
func (b *DirectionPinBook) Set(ctx context.Context, st SettingsStore, pin assistantwire.DirectionModelPin) error {
	if st == nil {
		return i18n.Err("assistant-models.err_no_database")
	}
	id := strings.TrimSpace(string(pin.DirectionID))
	if id == "" || pin.Provider == "" {
		return i18n.Err("assistant-model_bulk.err_invalid_input")
	}
	pin.DirectionID = wireids.ConversationID(id)
	b.write.Lock()
	defer b.write.Unlock()
	b.mu.Lock()
	cur, err := b.loadLocked(ctx, st)
	if err != nil {
		b.mu.Unlock()
		return err
	}
	next := maps.Clone(cur)
	b.mu.Unlock()
	next[id] = pin
	if err := st.PutSetting(ctx, DirectionPinsKey, next); err != nil {
		return err
	}
	b.mu.Lock()
	b.m, b.loaded = next, true
	b.mu.Unlock()
	return nil
}

// Delete removes one direction lead pin so that direction follows global defaults again.
func (b *DirectionPinBook) Delete(ctx context.Context, st SettingsStore, dirID string) (bool, error) {
	if st == nil {
		return false, i18n.Err("assistant-models.err_no_database")
	}
	id := strings.TrimSpace(dirID)
	if id == "" {
		return false, nil
	}
	b.write.Lock()
	defer b.write.Unlock()
	b.mu.Lock()
	cur, err := b.loadLocked(ctx, st)
	if err != nil {
		b.mu.Unlock()
		return false, err
	}
	if _, had := cur[id]; !had {
		b.mu.Unlock()
		return false, nil
	}
	next := maps.Clone(cur)
	b.mu.Unlock()
	delete(next, id)
	if err := st.PutSetting(ctx, DirectionPinsKey, next); err != nil {
		return false, err
	}
	b.mu.Lock()
	b.m, b.loaded = next, true
	b.mu.Unlock()
	return true, nil
}

// SyncMemory updates the in-memory cache after an atomic multi-setting transaction (e.g. rollback or bulk switch).
func (b *DirectionPinBook) SyncMemory(next map[string]assistantwire.DirectionModelPin) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if next == nil {
		b.m = map[string]assistantwire.DirectionModelPin{}
	} else {
		b.m = maps.Clone(next)
	}
	b.loaded = true
}

// DirectionLeadInfo describes one active resident direction lead as read from the assistant service.
type DirectionLeadInfo = assistantwire.ModelDirectionLeadInfo

// DirectionPinsHost is the optional host surface for reading and writing direction lead pinned models.
type DirectionPinsHost interface {
	ListDirectionLeadInfos(ctx context.Context) ([]DirectionLeadInfo, error)
	ReadDirectionPins(ctx context.Context) (map[string]assistantwire.DirectionModelPin, error)
	SaveDirectionPin(ctx context.Context, pin assistantwire.DirectionModelPin) error
	DeleteDirectionPin(ctx context.Context, dirID wireids.ConversationID) error
	ValidateDirectionPinTarget(ctx context.Context, provider assistantwire.ModelProviderID, model, effort string) error
	HandoffDirectionPin(ctx context.Context, dirID wireids.ConversationID, machine wireids.MachineID, pin *assistantwire.DirectionModelPin) (assistantwire.DirectionPinHandoffState, assistantwire.ModelSwitchOperationID, error)
}

func (c *Component) directionPinViews(ctx context.Context, h DirectionPinsHost) ([]assistantwire.DirectionModelPinView, error) {
	leads, err := h.ListDirectionLeadInfos(ctx)
	if err != nil {
		return nil, err
	}
	pins, err := h.ReadDirectionPins(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]assistantwire.DirectionModelPinView, 0, len(leads))
	for _, lead := range leads {
		view := assistantwire.DirectionModelPinView{
			DirectionID: lead.DirectionID,
			MachineID:   lead.MachineID,
			Name:        lead.Name,
			Project:     lead.Project,
			Current:     lead.Current,
		}
		if pin, ok := pins[string(lead.DirectionID)]; ok && pin.Provider != "" {
			name, _, defModel, _ := c.host.ModelProviderInfo(ctx, pin.Provider)
			summary := assistantwire.ModelBindingSummary{
				Provider:     pin.Provider,
				ProviderName: cmp.Or(name, strings.TrimPrefix(string(pin.Provider), "launcher.")),
				Model:        cmp.Or(pin.Model, defModel),
				Effort:       pin.Effort,
			}
			view.Pinned = true
			view.Pin = &summary
			view.UpdatedAt = pin.UpdatedAt
		}
		out = append(out, view)
	}
	slices.SortFunc(out, func(a, b assistantwire.DirectionModelPinView) int {
		if a.Pinned != b.Pinned {
			if a.Pinned {
				return -1
			}
			return 1
		}
		if cmpName := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); cmpName != 0 {
			return cmpName
		}
		return strings.Compare(string(a.DirectionID), string(b.DirectionID))
	})
	return out, nil
}

func (c *Component) registerDirectionPinRoutes(h DirectionPinsHost) {
	if h == nil {
		return
	}
	full := func(fn http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if !c.full(r) {
				apierr.Write(w, http.StatusForbidden, i18n.Err("assistant-model_bulk.err_role"))
				return
			}
			fn(w, r)
		}
	}
	c.route("GET /api/v1/model-config/direction-pins", full(func(w http.ResponseWriter, r *http.Request) {
		views, err := c.directionPinViews(r.Context(), h)
		if err != nil {
			apierr.Write(w, http.StatusInternalServerError, err)
			return
		}
		apierr.WriteJSON(w, assistantwire.DirectionModelPinsResponse{Directions: views})
	}))
	c.route("PUT /api/v1/model-config/direction-pins/{id}", full(func(w http.ResponseWriter, r *http.Request) {
		var in assistantwire.DirectionModelPinPutRequest
		if err := DecodeSingleJSONObject(w, r, &in, maxBulkRequestBytes, false, CheckForbiddenObjectKeys); err != nil {
			c.bodyError(w, err, err)
			return
		}
		res, status, err := c.PutDirectionPin(r.Context(), h, wireids.ConversationID(strings.TrimSpace(r.PathValue("id"))), in)
		if err != nil {
			apierr.Write(w, status, err)
			return
		}
		apierr.WriteJSON(w, res)
	}))
	c.route("DELETE /api/v1/model-config/direction-pins/{id}", full(func(w http.ResponseWriter, r *http.Request) {
		res, status, err := c.DeleteDirectionPin(r.Context(), h, wireids.ConversationID(strings.TrimSpace(r.PathValue("id"))))
		if err != nil {
			apierr.Write(w, status, err)
			return
		}
		apierr.WriteJSON(w, res)
	}))
}

// PutDirectionPin validates, persists, and applies a dedicated pinned model for one resident direction lead.
func (c *Component) PutDirectionPin(
	ctx context.Context,
	h DirectionPinsHost,
	dirID wireids.ConversationID,
	req assistantwire.DirectionModelPinPutRequest,
) (assistantwire.DirectionModelPinPutResponse, int, error) {
	dirID = wireids.ConversationID(strings.TrimSpace(string(dirID)))
	req.Provider = assistantwire.ModelProviderID(strings.TrimSpace(string(req.Provider)))
	req.Model = strings.TrimSpace(req.Model)
	req.Effort = strings.TrimSpace(req.Effort)
	if dirID == "" || !validBulkText(string(dirID)) {
		return assistantwire.DirectionModelPinPutResponse{}, http.StatusBadRequest, i18n.Err("assistant-model_bulk.err_pin_not_direction")
	}
	if req.Provider == "" {
		return assistantwire.DirectionModelPinPutResponse{}, http.StatusBadRequest, i18n.Err("assistant-model_bulk.err_provider_required")
	}
	if !validBulkText(string(req.Provider)) || !validBulkText(req.Model) || !validBulkText(req.Effort) {
		return assistantwire.DirectionModelPinPutResponse{}, http.StatusBadRequest, i18n.Err("assistant-model_bulk.err_invalid_input")
	}
	leads, err := h.ListDirectionLeadInfos(ctx)
	if err != nil {
		return assistantwire.DirectionModelPinPutResponse{}, http.StatusInternalServerError, err
	}
	idx := slices.IndexFunc(leads, func(l DirectionLeadInfo) bool { return l.DirectionID == dirID })
	if idx < 0 {
		return assistantwire.DirectionModelPinPutResponse{}, http.StatusBadRequest, i18n.Err("assistant-model_bulk.err_pin_not_direction")
	}
	lead := leads[idx]
	if err := h.ValidateDirectionPinTarget(ctx, req.Provider, req.Model, req.Effort); err != nil {
		return assistantwire.DirectionModelPinPutResponse{}, http.StatusBadRequest, err
	}
	pin := assistantwire.DirectionModelPin{
		DirectionID: dirID,
		Provider:    req.Provider,
		Model:       req.Model,
		Effort:      req.Effort,
		UpdatedAt:   time.Now().UTC(),
	}
	if err := h.SaveDirectionPin(ctx, pin); err != nil {
		return assistantwire.DirectionModelPinPutResponse{}, http.StatusInternalServerError, err
	}
	handoffState, opID, herr := h.HandoffDirectionPin(ctx, dirID, lead.MachineID, &pin)
	if herr != nil {
		// Pin is saved; surface safe deferred status without failing the persistence.
		handoffState = assistantwire.DirectionPinHandoffDeferredBusy
	}
	c.host.NotifyModelConfigChanged(ctx, true)
	views, err := c.directionPinViews(ctx, h)
	if err != nil {
		return assistantwire.DirectionModelPinPutResponse{}, http.StatusInternalServerError, err
	}
	var view assistantwire.DirectionModelPinView
	for _, v := range views {
		if v.DirectionID == dirID {
			view = v
			break
		}
	}
	return assistantwire.DirectionModelPinPutResponse{
		Direction:    view,
		HandoffState: cmp.Or(handoffState, assistantwire.DirectionPinHandoffNone),
		OperationID:  opID,
	}, http.StatusOK, nil
}

// DeleteDirectionPin removes one direction lead's pin so both the lead conversation and its coding agents follow global defaults.
func (c *Component) DeleteDirectionPin(
	ctx context.Context,
	h DirectionPinsHost,
	dirID wireids.ConversationID,
) (assistantwire.DirectionModelPinPutResponse, int, error) {
	dirID = wireids.ConversationID(strings.TrimSpace(string(dirID)))
	if dirID == "" || !validBulkText(string(dirID)) {
		return assistantwire.DirectionModelPinPutResponse{}, http.StatusBadRequest, i18n.Err("assistant-model_bulk.err_pin_not_direction")
	}
	leads, err := h.ListDirectionLeadInfos(ctx)
	if err != nil {
		return assistantwire.DirectionModelPinPutResponse{}, http.StatusInternalServerError, err
	}
	idx := slices.IndexFunc(leads, func(l DirectionLeadInfo) bool { return l.DirectionID == dirID })
	if idx < 0 {
		return assistantwire.DirectionModelPinPutResponse{}, http.StatusBadRequest, i18n.Err("assistant-model_bulk.err_pin_not_direction")
	}
	lead := leads[idx]
	if err := h.DeleteDirectionPin(ctx, dirID); err != nil {
		return assistantwire.DirectionModelPinPutResponse{}, http.StatusInternalServerError, err
	}
	handoffState, opID, _ := h.HandoffDirectionPin(ctx, dirID, lead.MachineID, nil)
	c.host.NotifyModelConfigChanged(ctx, true)
	views, err := c.directionPinViews(ctx, h)
	if err != nil {
		return assistantwire.DirectionModelPinPutResponse{}, http.StatusInternalServerError, err
	}
	var view assistantwire.DirectionModelPinView
	for _, v := range views {
		if v.DirectionID == dirID {
			view = v
			break
		}
	}
	return assistantwire.DirectionModelPinPutResponse{
		Direction:    view,
		HandoffState: cmp.Or(handoffState, assistantwire.DirectionPinHandoffNone),
		OperationID:  opID,
	}, http.StatusOK, nil
}
