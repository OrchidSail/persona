package modelbulk

import (
	"context"
	"crypto/rand"
	"encoding/hex"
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

const (
	// ImmediateBatchConcurrency bounds concurrent cross-engine handoffs during mode="immediate".
	ImmediateBatchConcurrency = 2
	maxTrackedSwitchBatches   = 64
)

// BatchHost performs individual safe immediate conversation handoffs and reports operation progress.
type BatchHost interface {
	TriggerImmediateHandoff(
		ctx context.Context,
		machine wireids.MachineID,
		session wireids.SessionID,
		launcher, model, effort string,
	) (opID assistantwire.ModelSwitchOperationID, done bool, busy bool, err error)
	SwitchOperationState(
		ctx context.Context,
		machine wireids.MachineID,
		session wireids.SessionID,
		opID assistantwire.ModelSwitchOperationID,
	) (state assistantwire.ModelSwitchBatchItemState, errText string)
}

type trackedSwitchBatch struct {
	status assistantwire.ModelSwitchBatchStatus
	done   chan struct{}
}

// BatchTracker manages bounded immediate-handoff batches in memory.
type BatchTracker struct {
	mu      sync.Mutex
	batches map[assistantwire.ModelSwitchBatchID]*trackedSwitchBatch
	order   []assistantwire.ModelSwitchBatchID
}

func newBatchID() assistantwire.ModelSwitchBatchID {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return assistantwire.ModelSwitchBatchID("swb_" + hex.EncodeToString(b[:]))
}

func recomputeBatchSummary(st *assistantwire.ModelSwitchBatchStatus, now time.Time) {
	st.Total = len(st.Items)
	st.Done, st.Deferred, st.Failed = 0, 0, 0
	running := 0
	for _, it := range st.Items {
		switch it.State {
		case assistantwire.ModelSwitchBatchHandedOff, assistantwire.ModelSwitchBatchSkipped:
			st.Done++
		case assistantwire.ModelSwitchBatchDeferredBusy:
			st.Deferred++
		case assistantwire.ModelSwitchBatchFailed:
			st.Failed++
		default:
			running++
		}
	}
	st.UpdatedAt = now
	switch {
	case running > 0:
		st.State = assistantwire.ModelSwitchBatchStateRunning
	case st.Total > 0 && st.Failed == st.Total:
		st.State = assistantwire.ModelSwitchBatchStateFailed
		if st.CompletedAt.IsZero() {
			st.CompletedAt = now
		}
	case st.Deferred > 0 || st.Failed > 0:
		st.State = assistantwire.ModelSwitchBatchStatePartial
		if st.CompletedAt.IsZero() {
			st.CompletedAt = now
		}
	default:
		st.State = assistantwire.ModelSwitchBatchStateCompleted
		if st.CompletedAt.IsZero() {
			st.CompletedAt = now
		}
	}
}

func cloneBatchStatus(st assistantwire.ModelSwitchBatchStatus) assistantwire.ModelSwitchBatchStatus {
	st.Items = slices.Clone(st.Items)
	return st
}

// Start creates a tracked batch and launches concurrency-throttled handoffs for targets (main + unpinned leads/background).
func (t *BatchTracker) Start(
	ctx context.Context,
	h BatchHost,
	mode assistantwire.ModelSwitchMode,
	target assistantwire.ModelBindingSummary,
	launcher, model, effort string,
	targets []assistantwire.ModelSwitchAutoHandoffItem,
) assistantwire.ModelSwitchBatchStatus {
	now := time.Now().UTC()
	id := newBatchID()
	items := make([]assistantwire.ModelSwitchBatchItem, len(targets))
	for i, tgt := range targets {
		items[i] = assistantwire.ModelSwitchBatchItem{
			SessionID: tgt.SessionID,
			MachineID: tgt.MachineID,
			Title:     tgt.Title,
			Role:      tgt.Role,
			State:     assistantwire.ModelSwitchBatchPending,
			UpdatedAt: now,
		}
	}
	entry := &trackedSwitchBatch{
		status: assistantwire.ModelSwitchBatchStatus{
			BatchID:   id,
			Mode:      mode,
			State:     assistantwire.ModelSwitchBatchStateRunning,
			Target:    target,
			Total:     len(items),
			Items:     items,
			CreatedAt: now,
			UpdatedAt: now,
		},
		done: make(chan struct{}),
	}
	recomputeBatchSummary(&entry.status, now)

	t.mu.Lock()
	if t.batches == nil {
		t.batches = map[assistantwire.ModelSwitchBatchID]*trackedSwitchBatch{}
	}
	t.batches[id] = entry
	t.order = append(t.order, id)
	for len(t.order) > maxTrackedSwitchBatches {
		oldest := t.order[0]
		t.order = t.order[1:]
		delete(t.batches, oldest)
	}
	initial := cloneBatchStatus(entry.status)
	t.mu.Unlock()

	if len(targets) == 0 {
		close(entry.done)
		return initial
	}

	runCtx := context.WithoutCancel(ctx)
	go func() {
		defer close(entry.done)
		sem := make(chan struct{}, ImmediateBatchConcurrency)
		var wg sync.WaitGroup
		for i, tgt := range targets {
			wg.Add(1)
			go func(idx int, item assistantwire.ModelSwitchAutoHandoffItem) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()

				t.mu.Lock()
				entry.status.Items[idx].State = assistantwire.ModelSwitchBatchRunning
				entry.status.Items[idx].UpdatedAt = time.Now().UTC()
				recomputeBatchSummary(&entry.status, time.Now().UTC())
				t.mu.Unlock()

				opID, done, busy, err := h.TriggerImmediateHandoff(runCtx, item.MachineID, item.SessionID, launcher, model, effort)
				at := time.Now().UTC()

				t.mu.Lock()
				it := &entry.status.Items[idx]
				it.UpdatedAt = at
				switch {
				case busy:
					it.State = assistantwire.ModelSwitchBatchDeferredBusy
					it.Fallback = "follow_defaults_next_turn"
				case err != nil:
					it.State = assistantwire.ModelSwitchBatchFailed
					it.Error = assistantwire.LauncherErrorText(err.Error())
					it.Fallback = "follow_defaults_next_turn"
				case done:
					it.State = assistantwire.ModelSwitchBatchHandedOff
					it.OperationID = opID
				default:
					it.State = assistantwire.ModelSwitchBatchRunning
					it.OperationID = opID
				}
				recomputeBatchSummary(&entry.status, at)
				t.mu.Unlock()
			}(i, tgt)
		}
		wg.Wait()
	}()

	return initial
}

// Wait blocks until all workers of batch id have finished initiating handoffs (useful for deterministic tests).
func (t *BatchTracker) Wait(id assistantwire.ModelSwitchBatchID) {
	t.mu.Lock()
	entry := t.batches[id]
	t.mu.Unlock()
	if entry != nil {
		<-entry.done
	}
}

// Get returns the current status of batch id, refreshing any in-flight conversation switch operations from h.
func (t *BatchTracker) Get(ctx context.Context, h BatchHost, id assistantwire.ModelSwitchBatchID) (assistantwire.ModelSwitchBatchStatus, bool) {
	t.mu.Lock()
	entry := t.batches[id]
	if entry == nil {
		t.mu.Unlock()
		return assistantwire.ModelSwitchBatchStatus{}, false
	}
	snap := cloneBatchStatus(entry.status)
	t.mu.Unlock()

	if h == nil {
		return snap, true
	}
	changed := false
	for i := range snap.Items {
		it := &snap.Items[i]
		if it.State != assistantwire.ModelSwitchBatchRunning || it.OperationID == "" {
			continue
		}
		nextState, errText := h.SwitchOperationState(ctx, it.MachineID, it.SessionID, it.OperationID)
		if nextState == "" || nextState == it.State {
			continue
		}
		it.State = nextState
		if errText != "" {
			it.Error = assistantwire.LauncherErrorText(errText)
		}
		if nextState == assistantwire.ModelSwitchBatchFailed || nextState == assistantwire.ModelSwitchBatchDeferredBusy {
			it.Fallback = "follow_defaults_next_turn"
		}
		it.UpdatedAt = time.Now().UTC()
		changed = true
	}
	if !changed {
		return snap, true
	}
	now := time.Now().UTC()
	t.mu.Lock()
	if cur := t.batches[id]; cur != nil {
		for i := range snap.Items {
			if i < len(cur.status.Items) && cur.status.Items[i].OperationID == snap.Items[i].OperationID {
				cur.status.Items[i] = snap.Items[i]
			}
		}
		recomputeBatchSummary(&cur.status, now)
		snap = cloneBatchStatus(cur.status)
	}
	t.mu.Unlock()
	return snap, true
}

func (c *Component) registerBatchRoutes(h BatchHost) {
	if h == nil {
		return
	}
	c.route("GET /api/v1/model-config/switch-batches/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !c.full(r) {
			apierr.Write(w, http.StatusForbidden, i18n.Err("assistant-model_bulk.err_role"))
			return
		}
		id := assistantwire.ModelSwitchBatchID(strings.TrimSpace(r.PathValue("id")))
		st, ok := c.batches.Get(r.Context(), h, id)
		if !ok {
			apierr.Write(w, http.StatusNotFound, i18n.Err("assistant-model_bulk.err_batch_not_found"))
			return
		}
		apierr.WriteJSON(w, st)
	})
}
