// SPDX-License-Identifier: GPL-3.0-or-later

package node_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/esachser/omnimeshcontrol/internal/application/apptest"
	"github.com/esachser/omnimeshcontrol/internal/application/node"
	"github.com/esachser/omnimeshcontrol/internal/domain"
	"github.com/esachser/omnimeshcontrol/internal/domain/model"
	"github.com/esachser/omnimeshcontrol/internal/port/outbound"
)

func TestNodeBlockAppService(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := context.Background()
		state := apptest.NewMockStateStore()
		if err := state.PersistNode(ctx, "node-7", &model.Node{ID: "node-7"}, 0); err != nil {
			t.Fatal(err)
		}
		blocks := node.NewNodeBlockAppService(apptest.NewMockResourceStore(), state, true, nil)
		block := func(id, reason string) []string {
			t.Helper()
			warnings, err := blocks.Block(ctx, &model.BlockedNode{NodeID: id, Reason: reason})
			if err != nil {
				t.Fatalf("Block(%q) error = %v", id, err)
			}
			return warnings
		}

		since := time.Now().UTC().Truncate(time.Second)
		if warnings := block("node-7", "stolen"); len(warnings) != 0 {
			t.Errorf("Block() of a connected node warns %q", warnings)
		}
		time.Sleep(time.Hour)
		block("node-7", "stolen laptop")
		got, err := blocks.Get(ctx, "node-7")
		if err != nil || *got != (model.BlockedNode{NodeID: "node-7", Reason: "stolen laptop", BlockedAt: since}) {
			t.Errorf("Get() after a new reason = %+v, %v, want it with the first time", got, err)
		}
		if warnings := block("node-1", ""); len(warnings) != 1 || !strings.Contains(warnings[0], "spelling") {
			t.Errorf("Block() of an unknown node warns %q, want one about the spelling", warnings)
		}
		if list, err := blocks.List(ctx); err != nil || len(list) != 2 || list[0].NodeID != "node-1" {
			t.Errorf("List() = %v, %v, want both sorted by id", list, err)
		}

		if err := blocks.Unblock(ctx, "node-7"); err != nil {
			t.Errorf("Unblock() error = %v", err)
		}
		if err := blocks.Unblock(ctx, "node-7"); !errors.Is(err, domain.ErrNodeNotBlocked) {
			t.Errorf("second Unblock() error = %v, want ErrNodeNotBlocked", err)
		}
		if _, err := blocks.Block(ctx, &model.BlockedNode{NodeID: "a/b"}); !errors.Is(err, domain.ErrInvalidNodeID) {
			t.Errorf("Block(a/b) error = %v, want ErrInvalidNodeID", err)
		}
	})
}

func TestNodeBlockAppService_WarnsWithoutSPIRE(t *testing.T) {
	state := apptest.NewMockStateStore()
	if err := state.PersistNode(context.Background(), "node-7", &model.Node{ID: "node-7"}, 0); err != nil {
		t.Fatal(err)
	}
	blocks := node.NewNodeBlockAppService(apptest.NewMockResourceStore(), state, false, nil)
	warnings, err := blocks.Block(context.Background(), &model.BlockedNode{NodeID: "node-7"})
	if err != nil || len(warnings) != 1 || !strings.Contains(warnings[0], "SPIRE") {
		t.Errorf("Block() = %q, %v, want one warning about SPIRE", warnings, err)
	}
}

// watchedStore is a store whose change events the test sends.
type watchedStore struct {
	*apptest.MockResourceStore
	events chan outbound.ResourceEvent

	mu      sync.Mutex
	listErr error
}

func (s *watchedStore) failWith(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.listErr = err
}

func (s *watchedStore) Watch(context.Context, string) (<-chan outbound.ResourceEvent, error) {
	s.events = make(chan outbound.ResourceEvent)
	return s.events, nil
}

func (s *watchedStore) List(ctx context.Context, prefix string) ([]*model.Resource, error) {
	s.mu.Lock()
	err := s.listErr
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return s.MockResourceStore.List(ctx, prefix)
}

// recordedAgents records what NodeBlockUpdateService does to the agents.
type recordedAgents struct {
	mu  sync.Mutex
	log []string
}

func (a *recordedAgents) record(entry string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.log = append(a.log, entry)
}

// take returns what was recorded since the last call.
func (a *recordedAgents) take() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	log := a.log
	a.log = nil
	return log
}

func (a *recordedAgents) DisconnectBlockedNode(nodeID string) {
	a.record("disconnect " + nodeID)
}

func (a *recordedAgents) PushUpdate(context.Context, string, model.ScopeUpdate) error { return nil }

func (a *recordedAgents) BroadcastUpdate(_ context.Context, update model.ScopeUpdate) error {
	word := "block "
	if update.Type == model.ScopeUpdateRemove {
		word = "unblock "
	}
	a.record(word + strings.Join(update.BlockedNodes, ","))
	return nil
}

// Agents learn of changes at once. When the change events of the store are lost, or the
// store fails, they learn of them later.
func TestNodeBlockUpdateService(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		store := &watchedStore{MockResourceStore: apptest.NewMockResourceStore()}
		blocks := node.NewNodeBlockAppService(store, apptest.NewMockStateStore(), true, nil)
		agents := &recordedAgents{}
		done := make(chan struct{})
		go func() {
			defer close(done)
			node.NewNodeBlockUpdateService(store, agents, agents, nil).Run(ctx)
		}()
		synctest.Wait()

		block := func() {
			t.Helper()
			if _, err := blocks.Block(ctx, &model.BlockedNode{NodeID: "node-7"}); err != nil {
				t.Fatal(err)
			}
		}
		unblock := func() {
			t.Helper()
			if err := blocks.Unblock(ctx, "node-7"); err != nil {
				t.Fatal(err)
			}
		}
		want := func(step string, log ...string) {
			t.Helper()
			synctest.Wait()
			if got := agents.take(); !slices.Equal(got, log) {
				t.Errorf("%s: %q, want %q", step, got, log)
			}
		}

		want("start")
		block()
		store.events <- outbound.ResourceEvent{}
		want("block", "disconnect node-7", "block node-7")
		unblock()
		store.events <- outbound.ResourceEvent{}
		want("unblock", "unblock node-7")

		close(store.events)
		synctest.Wait()
		block()
		want("block without events")
		time.Sleep(31 * time.Second)
		want("block, half a minute later", "disconnect node-7", "block node-7")

		store.failWith(errors.New("etcd does not answer"))
		unblock()
		store.events <- outbound.ResourceEvent{} // the watch is back
		want("unblock while the store fails")
		store.failWith(nil)
		time.Sleep(31 * time.Second)
		want("unblock, half a minute later", "unblock node-7")

		cancel()
		<-done
	})
}
