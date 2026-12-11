package integration_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/knowledge"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/workspaceboard"
)

// The store and service the integration tests share (they came with the retired model_led bundle's test): a durable
// batch store with a workspace board, and a service whose hub reports a knowledge base.

type bundleIntegrationStore struct {
	*durableBatchMemStore
	board workspaceboard.State
}

func newBundleIntegrationStore(cards ...workspaceboard.Card) *bundleIntegrationStore {
	return &bundleIntegrationStore{
		durableBatchMemStore: newDurableBatchMemStore(),
		board:                workspaceboard.State{Cards: cards},
	}
}

func (st *bundleIntegrationStore) WorkspaceBoard(context.Context) (workspaceboard.State, error) {
	return st.board, nil
}
func (st *bundleIntegrationStore) SaveWorkspaceBoard(_ context.Context, _ int64, state workspaceboard.State) (workspaceboard.State, error) {
	st.board = state
	return state, nil
}
func (st *bundleIntegrationStore) ListWorkspaceSnapshots(context.Context) ([]db.WorkspaceSnapshotRow, error) {
	return nil, nil
}
func (st *bundleIntegrationStore) SaveWorkspaceSnapshot(context.Context, string, json.RawMessage) error {
	return nil
}

type bundleKBHub struct {
	*batchTestHub
}

func (h *bundleKBHub) Hello(ctx context.Context) (assistant.Hello, error) {
	hello, err := h.batchTestHub.Hello(ctx)
	hello.KB = &assistant.KBSettings{}
	return hello, err
}

func newBundleIntegrationService(t *testing.T, hub *batchTestHub, store assistant.Store, kbDir string) *assistant.Service {
	t.Helper()
	opts := assistant.Options{
		Hub:     &bundleKBHub{batchTestHub: hub},
		Store:   func() assistant.Store { return store },
		Modules: []modapi.Module{},
		Logf:    t.Logf,
	}
	if kbDir != "" {
		opts.KB = &knowledge.Options{Dir: kbDir}
	}
	return assistant.New(opts)
}
