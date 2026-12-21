// SPDX-License-Identifier: GPL-3.0-or-later

package etcdstore

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/esachser/omnimeshcontrol/internal/application/apptest"
	"github.com/esachser/omnimeshcontrol/internal/domain/model"
	"github.com/esachser/omnimeshcontrol/internal/port/outbound"
)

// eventStore delivers route and node events in the order that a test chooses. etcd
// gives no order between them, because they are watched separately.
type eventStore struct {
	*apptest.MockStateStore
	routes chan outbound.TargetRouteStateEvent
	nodes  chan outbound.NodeStateEvent
}

func (s *eventStore) WatchTargetRoutes(context.Context) (<-chan outbound.TargetRouteStateEvent, error) {
	return s.routes, nil
}

func (s *eventStore) WatchNodes(context.Context) (<-chan outbound.NodeStateEvent, error) {
	return s.nodes, nil
}

// agentView applies the announced updates as an agent does.
type agentView struct {
	mu     sync.Mutex
	routes map[string]bool
}

func (a *agentView) BroadcastUpdate(_ context.Context, update model.ScopeUpdate) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, r := range update.Routes {
		if update.Type == model.ScopeUpdateRemove {
			delete(a.routes, r.Name)
		} else {
			a.routes[r.Name] = true
		}
	}
	return nil
}

func (a *agentView) PushUpdate(context.Context, string, model.ScopeUpdate) error { return nil }

func (a *agentView) has(name string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.routes[name]
}

// Whatever the order in which route and node events arrive, agents end with the
// route exactly when it is stored and its node does not drain (E06 finding 11).
func TestRouteAnnouncements_AnyEventOrder(t *testing.T) {
	const put, del = outbound.StateEventPut, outbound.StateEventDelete
	const active, draining, gone = model.NodeStatusActive, model.NodeStatusDraining, model.NodeStatusLost // gone: the node's key is deleted
	tests := []struct {
		name   string
		routes []outbound.StateEventType
		nodes  []model.NodeStatus
		want   bool
	}{
		{"drains and registers again", []outbound.StateEventType{put, put}, []model.NodeStatus{active, draining, active}, true},
		{"drains and registers again after its lease ended", []outbound.StateEventType{put, del, put}, []model.NodeStatus{active, draining, gone, active}, true},
		{"drains", []outbound.StateEventType{put}, []model.NodeStatus{active, draining}, false},
		{"drains and ends", []outbound.StateEventType{put, del}, []model.NodeStatus{active, draining, gone}, false},
		{"is lost without a drain", []outbound.StateEventType{put, del}, []model.NodeStatus{active, gone}, false},
		{"withdraws its route", []outbound.StateEventType{put, del}, []model.NodeStatus{active}, false},
		{"drains twice", []outbound.StateEventType{put, put}, []model.NodeStatus{active, draining, active, draining}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, order := range interleavings(len(tt.routes), len(tt.nodes)) {
				agents := &agentView{routes: map[string]bool{}}
				store := &eventStore{MockStateStore: apptest.NewMockStateStore(),
					routes: make(chan outbound.TargetRouteStateEvent), nodes: make(chan outbound.NodeStateEvent)}
				route := model.TargetRoute{Name: "payments-1", Namespace: "prod", TargetService: "payments", NodeID: "node-a", Address: "10.0.0.1:15008"}
				ctx, cancel := context.WithCancel(context.Background())
				wait := runAnnouncers(ctx, store, agents)

				r, n := 0, 0
				for _, isRoute := range order {
					if isRoute {
						event := outbound.TargetRouteStateEvent{Type: tt.routes[r], Key: "r1", Route: &route}
						if event.Type == put {
							_ = store.PersistTargetRoute(ctx, &route, 0)
						}
						store.routes <- event
						r++
					} else {
						status := tt.nodes[n]
						event := outbound.NodeStateEvent{Type: put, Node: &model.Node{ID: "node-a", Status: status}}
						if status == gone {
							event.Type = del
						}
						store.nodes <- event
						n++
					}
					time.Sleep(200 * time.Microsecond) // let a separate goroutine finish the event
				}
				close(store.routes)
				close(store.nodes)
				wait()
				cancel()
				if got := agents.has(route.Name); got != tt.want {
					t.Errorf("order %s: agents have the route = %v, want %v", describe(order), got, tt.want)
				}
			}
		})
	}
}

// interleavings returns every order of routes route events and nodes node events.
func interleavings(routes, nodes int) [][]bool {
	if routes == 0 && nodes == 0 {
		return [][]bool{nil}
	}
	var out [][]bool
	if routes > 0 {
		for _, rest := range interleavings(routes-1, nodes) {
			out = append(out, append([]bool{true}, rest...))
		}
	}
	if nodes > 0 {
		for _, rest := range interleavings(routes, nodes-1) {
			out = append(out, append([]bool{false}, rest...))
		}
	}
	return out
}

func describe(order []bool) string {
	s := ""
	for _, isRoute := range order {
		if isRoute {
			s += "R"
		} else {
			s += "N"
		}
	}
	return fmt.Sprintf("%s (R route event, N node event)", s)
}

func runAnnouncers(ctx context.Context, store *eventStore, agents *agentView) func() {
	d := NewEtcdRouteDistributor(store, nil, nil)
	d.SetScopeDistributor(agents)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = d.Run(ctx)
	}()
	return func() { <-done }
}

// A drain is announced once for all routes of the node, and nothing more is said when
// they are deleted. The node is then forgotten.
func TestRouteAnnouncements_DrainIsAnnouncedOnce(t *testing.T) {
	ctx := context.Background()
	agents := newMockScopeDistributor()
	d := NewEtcdRouteDistributor(apptest.NewMockStateStore(), nil, nil)
	d.SetScopeDistributor(agents)
	node := &model.Node{ID: "node-a", Status: model.NodeStatusActive}
	routes := []*model.TargetRoute{
		{Name: "payments-1", Namespace: "prod", TargetService: "payments", NodeID: "node-a", Address: "10.0.0.1:15008"},
		{Name: "orders-1", Namespace: "prod", TargetService: "orders", NodeID: "node-a", Address: "10.0.0.1:15008"},
	}
	d.handleNodeEvent(ctx, outbound.NodeStateEvent{Type: outbound.StateEventPut, Node: node})
	for _, r := range routes {
		d.handleRouteEvent(ctx, outbound.TargetRouteStateEvent{Type: outbound.StateEventPut, Key: r.Name, Route: r})
	}
	node.Status = model.NodeStatusDraining
	d.handleNodeEvent(ctx, outbound.NodeStateEvent{Type: outbound.StateEventPut, Node: node})
	d.handleNodeEvent(ctx, outbound.NodeStateEvent{Type: outbound.StateEventDelete, Node: node})
	for _, r := range routes {
		d.handleRouteEvent(ctx, outbound.TargetRouteStateEvent{Type: outbound.StateEventDelete, Key: r.Name})
	}

	if len(agents.broadcasts) != 3 {
		t.Fatalf("%d updates were announced, want 3: two added routes and one drain", len(agents.broadcasts))
	}
	if last := agents.broadcasts[2]; last.Type != model.ScopeUpdateRemove || len(last.Routes) != 2 {
		t.Errorf("the drain was announced as %+v, want the removal of both routes", last)
	}
	if len(d.hidden) != 0 {
		t.Errorf("hidden = %v, want none after the node is gone", d.hidden)
	}
}
