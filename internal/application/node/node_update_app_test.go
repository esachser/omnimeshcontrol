// SPDX-License-Identifier: GPL-3.0-or-later

package node

import (
	"context"
	"testing"

	"github.com/esachser/omnimeshcontrol/internal/application/apptest"
	"github.com/esachser/omnimeshcontrol/internal/domain/model"
	"github.com/esachser/omnimeshcontrol/internal/port/outbound"
)

func TestNodeUpdateService_DrainBroadcastsRouteRemoval(t *testing.T) {
	state := apptest.NewMockStateStore()
	dist := apptest.NewMockScopeDistributor()
	svc := NewNodeUpdateService(state, dist, nil)
	ctx := context.Background()

	node := &model.Node{
		ID:       "node-drain-1",
		Platform: model.NodePlatformLinux,
		Status:   model.NodeStatusActive,
	}
	state.PersistNode(ctx, node.ID, node, 0)

	route1 := &model.TargetRoute{
		NodeID:        "node-drain-1",
		Name:          "edp1",
		Namespace:     "production",
		TargetService: "payment-service",
	}
	route2 := &model.TargetRoute{
		NodeID:        "node-drain-1",
		Name:          "edp2",
		Namespace:     "production",
		TargetService: "order-service",
	}
	state.PersistTargetRoute(ctx, route1, 0)
	state.PersistTargetRoute(ctx, route2, 0)

	drainingNode := *node
	drainingNode.Status = model.NodeStatusDraining
	event := outbound.NodeStateEvent{
		Type: outbound.StateEventPut,
		Key:  "/omnimesh/state/nodes/node-drain-1",
		Node: &drainingNode,
	}
	svc.handleEvent(ctx, event)

	broadcasts := dist.GetBroadcasts()

	if len(broadcasts) != 1 {
		t.Fatalf("expected 1 broadcast, got %d", len(broadcasts))
	}

	bc := broadcasts[0]
	if bc.Type != model.ScopeUpdateRemove {
		t.Errorf("expected ScopeUpdateRemove, got %v", bc.Type)
	}
	if len(bc.Routes) != 2 {
		t.Errorf("expected 2 routes in broadcast, got %d", len(bc.Routes))
	}
}

func TestNodeUpdateService_IsNodeDraining(t *testing.T) {
	state := apptest.NewMockStateStore()
	dist := apptest.NewMockScopeDistributor()
	svc := NewNodeUpdateService(state, dist, nil)
	ctx := context.Background()

	if svc.IsNodeDraining("node-x") {
		t.Error("expected node-x to not be draining initially")
	}

	route := &model.TargetRoute{
		NodeID:        "node-x",
		Name:          "edp1",
		Namespace:     "default",
		TargetService: "svc-1",
	}
	state.PersistTargetRoute(ctx, route, 0)

	drainingNode := &model.Node{ID: "node-x", Status: model.NodeStatusDraining}
	svc.handleEvent(ctx, outbound.NodeStateEvent{
		Type: outbound.StateEventPut,
		Node: drainingNode,
	})

	if !svc.IsNodeDraining("node-x") {
		t.Error("expected node-x to be draining after drain event")
	}

	svc.handleEvent(ctx, outbound.NodeStateEvent{
		Type: outbound.StateEventDelete,
		Node: drainingNode,
	})

	if svc.IsNodeDraining("node-x") {
		t.Error("expected node-x to not be draining after delete event")
	}
}

// A node that registers again within its grace period is not deleted first. It no
// longer drains, so the later removal of its routes must be announced again.
func TestNodeUpdateService_RegisteringAgainEndsTheDrain(t *testing.T) {
	svc := NewNodeUpdateService(apptest.NewMockStateStore(), apptest.NewMockScopeDistributor(), nil)
	ctx := context.Background()

	for _, step := range []struct {
		status model.NodeStatus
		want   bool
	}{
		{model.NodeStatusActive, false},
		{model.NodeStatusDraining, true},
		{model.NodeStatusActive, false},
		{model.NodeStatusDraining, true},
	} {
		svc.handleEvent(ctx, outbound.NodeStateEvent{
			Type: outbound.StateEventPut,
			Node: &model.Node{ID: "node-x", Status: step.status},
		})
		if got := svc.IsNodeDraining("node-x"); got != step.want {
			t.Errorf("after status %v: IsNodeDraining() = %v, want %v", step.status, got, step.want)
		}
	}
}

func TestNodeUpdateService_IgnoresNonDrainPuts(t *testing.T) {
	state := apptest.NewMockStateStore()
	dist := apptest.NewMockScopeDistributor()
	svc := NewNodeUpdateService(state, dist, nil)
	ctx := context.Background()

	activeNode := &model.Node{ID: "node-active", Status: model.NodeStatusActive}
	svc.handleEvent(ctx, outbound.NodeStateEvent{
		Type: outbound.StateEventPut,
		Node: activeNode,
	})

	broadcasts := dist.GetBroadcasts()

	if len(broadcasts) != 0 {
		t.Errorf("expected 0 broadcasts for active node PUT, got %d", len(broadcasts))
	}
}

func TestNodeUpdateService_RunContextCancellation(t *testing.T) {
	state := apptest.NewMockStateStore()
	dist := apptest.NewMockScopeDistributor()
	svc := NewNodeUpdateService(state, dist, nil)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := svc.Run(ctx)
	if err != nil {
		t.Errorf("expected nil error on cancelled context, got %v", err)
	}
}

func TestNodeUpdateService_RunNilDeps(t *testing.T) {
	svc := NewNodeUpdateService(nil, nil, nil)

	err := svc.Run(context.Background())
	if err == nil {
		t.Error("expected error with nil state store")
	}

	svc2 := NewNodeUpdateService(apptest.NewMockStateStore(), nil, nil)
	err = svc2.Run(context.Background())
	if err == nil {
		t.Error("expected error with nil distributor")
	}
}
