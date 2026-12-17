// SPDX-License-Identifier: GPL-3.0-or-later

package etcdstore

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/esachser/omnimeshcontrol/internal/application/route"
	"github.com/esachser/omnimeshcontrol/internal/domain/model"
	"github.com/esachser/omnimeshcontrol/internal/port/outbound"
)

// --- Mock ScopeDistributor ---

type mockScopeDistributor struct {
	mu         sync.Mutex
	broadcasts []model.ScopeUpdate
	pushes     map[string][]model.ScopeUpdate
}

func newMockScopeDistributor() *mockScopeDistributor {
	return &mockScopeDistributor{pushes: make(map[string][]model.ScopeUpdate)}
}

func (m *mockScopeDistributor) BroadcastUpdate(_ context.Context, update model.ScopeUpdate) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.broadcasts = append(m.broadcasts, update)
	return nil
}

func (m *mockScopeDistributor) PushUpdate(_ context.Context, nodeID string, update model.ScopeUpdate) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pushes[nodeID] = append(m.pushes[nodeID], update)
	return nil
}

func TestEtcdRouteDistributor_AnnounceAndAllRoutes(t *testing.T) {
	client, cleanup := testEtcdClient(t)
	defer cleanup()

	stateStore, _ := NewEtcdStateStore(client)
	resourceStore := NewEtcdResourceStore(client)
	targetApp := route.NewTargetAppService(resourceStore, nil)
	dist := NewEtcdRouteDistributor(stateStore, targetApp, nil)
	dist.SetScopeDistributor(newMockScopeDistributor())

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Start Run in background.
	runDone := make(chan error, 1)
	go func() { runDone <- dist.Run(ctx) }()

	time.Sleep(200 * time.Millisecond) // Give watch time to start

	route := model.TargetRoute{
		Name:          "route-1",
		Namespace:     "production",
		TargetService: "order-service",
		NodeID:        "node-abc",
		Labels:        map[string]string{"env": "prod"},
	}

	if err := dist.AnnounceRoute(ctx, route); err != nil {
		t.Fatalf("AnnounceRoute() error = %v", err)
	}

	// Wait for watcher to update cache.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		all := dist.AllRoutes()
		if len(all) == 1 && all[0].Name == "route-1" && all[0].NodeID == "node-abc" {
			return // success
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Errorf("AllRoutes() did not contain announced route within deadline; got %v", dist.AllRoutes())
}

func TestEtcdRouteDistributor_WithdrawRoute(t *testing.T) {
	client, cleanup := testEtcdClient(t)
	defer cleanup()

	stateStore, _ := NewEtcdStateStore(client)
	resourceStore := NewEtcdResourceStore(client)
	targetApp := route.NewTargetAppService(resourceStore, nil)
	dist := NewEtcdRouteDistributor(stateStore, targetApp, nil)
	dist.SetScopeDistributor(newMockScopeDistributor())

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	go dist.Run(ctx) //nolint:errcheck

	route := model.TargetRoute{
		Name:          "route-x",
		Namespace:     "default",
		TargetService: "svc",
		NodeID:        "node-1",
	}

	if err := dist.AnnounceRoute(ctx, route); err != nil {
		t.Fatalf("AnnounceRoute() error = %v", err)
	}

	// Wait for announce to land.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if len(dist.AllRoutes()) == 1 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	if err := dist.WithdrawRoute(ctx, route); err != nil {
		t.Fatalf("WithdrawRoute() error = %v", err)
	}

	// Wait for withdraw to land.
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if len(dist.AllRoutes()) == 0 {
			return // success
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Errorf("AllRoutes() still has %d routes after withdraw", len(dist.AllRoutes()))
}

// withdrawAfterList is a state store that removes a route right after the first
// list, which is the moment between the initial load and the first watch event.
type withdrawAfterList struct {
	outbound.StateStore
	route model.TargetRoute
	once  sync.Once
}

func (s *withdrawAfterList) ListTargetRoutes(ctx context.Context, namespace string) ([]*model.TargetRoute, error) {
	routes, err := s.StateStore.ListTargetRoutes(ctx, namespace)
	if err != nil {
		return nil, err
	}
	s.once.Do(func() {
		err = s.DeleteTargetRoute(ctx, s.route.Namespace, s.route.NodeID, s.route.TargetService, s.route.Name)
	})
	return routes, err
}

func TestEtcdRouteDistributor_WithdrawDuringInitialLoad(t *testing.T) {
	client, cleanup := testEtcdClient(t)
	defer cleanup()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	stateStore, _ := NewEtcdStateStore(client)
	gone := model.TargetRoute{Name: "gone", Namespace: "default", TargetService: "svc", NodeID: "node-1"}
	kept := model.TargetRoute{Name: "kept", Namespace: "default", TargetService: "svc", NodeID: "node-1"}
	for _, r := range []model.TargetRoute{gone, kept} {
		if err := stateStore.PersistTargetRoute(ctx, &r, 0); err != nil {
			t.Fatalf("PersistTargetRoute(%q) error = %v", r.Name, err)
		}
	}

	targetApp := route.NewTargetAppService(NewEtcdResourceStore(client), nil)
	dist := NewEtcdRouteDistributor(&withdrawAfterList{StateStore: stateStore, route: gone}, targetApp, nil)
	dist.SetScopeDistributor(newMockScopeDistributor())
	go dist.Run(ctx) //nolint:errcheck

	var all []model.TargetRoute
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		all = dist.AllRoutes()
		if len(all) == 1 && all[0].Name == "kept" {
			return
		}
	}
	t.Errorf("AllRoutes() = %v, want only the route that was not withdrawn", all)
}

func TestEtcdRouteDistributor_SeedFromExistingEtcdData(t *testing.T) {
	client, cleanup := testEtcdClient(t)
	defer cleanup()

	stateStore, _ := NewEtcdStateStore(client)
	ctx := context.Background()

	// Write a route BEFORE Run is called (simulates a restart with existing data).
	pre := model.TargetRoute{
		Name:          "pre-existing",
		Namespace:     "ns",
		TargetService: "svc",
		NodeID:        "node-z",
	}
	if err := stateStore.PersistTargetRoute(ctx, &pre, 0); err != nil {
		t.Fatalf("pre-seed Put() error = %v", err)
	}

	resourceStore := NewEtcdResourceStore(client)
	targetApp := route.NewTargetAppService(resourceStore, nil)
	dist := NewEtcdRouteDistributor(stateStore, targetApp, nil)
	dist.SetScopeDistributor(newMockScopeDistributor())

	runCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	// loadAll is synchronous before the watch loop begins.
	go dist.Run(runCtx)                //nolint:errcheck
	time.Sleep(200 * time.Millisecond) // give Run time to seed

	all := dist.AllRoutes()
	if len(all) != 1 || all[0].Name != "pre-existing" {
		t.Errorf("AllRoutes() after seed = %v, want 1 pre-existing route", all)
	}
}
