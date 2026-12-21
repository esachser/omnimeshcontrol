// SPDX-License-Identifier: GPL-3.0-or-later

package etcdstore

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/esachser/omnimeshcontrol/internal/domain/model"
	"github.com/esachser/omnimeshcontrol/internal/port/inbound"
	"github.com/esachser/omnimeshcontrol/internal/port/outbound"
)

// EtcdRouteDistributor implements the RouteDistributor outbound port backed by etcd.
//
// It persists TargetRoute registrations using the shared StateStore,
// maintaining an in-memory cache that is seeded at startup and kept current via a
// background watch goroutine. This means:
//   - AnnounceRoute / WithdrawRoute are durable — routes survive restarts.
//   - AllRoutes is always a fast, lock-free in-memory read.
//   - Run is the only place that announces route changes to agents, so agents get
//     them in one order. It also watches nodes, because the routes of a draining node
//     are hidden from agents while they are still stored.
type EtcdRouteDistributor struct {
	stateStore  outbound.StateStore
	distributor outbound.ScopeDistributor // set via SetScopeDistributor; may be nil
	logger      *slog.Logger
	targets     inbound.TargetManager
	metrics     outbound.MetricsRecorder
	tracer      outbound.TraceExporter

	mu     sync.RWMutex
	routes map[string]model.TargetRoute // keyed by full etcd key

	// hidden has the nodes whose routes agents were told to remove because the node
	// drains. Only Run's goroutine uses it.
	hidden map[string]hiddenNode
}

// hiddenNode is a node whose routes are stored but not announced.
type hiddenNode struct {
	// deleted means that the node is no longer stored. Its last routes may still
	// have to be deleted, or it registered again and that event is still to come.
	deleted bool
}

// NewEtcdRouteDistributor creates a new EtcdRouteDistributor.
// Call Run(ctx) in a goroutine to seed and watch for changes.
func NewEtcdRouteDistributor(stateStore outbound.StateStore, targets inbound.TargetManager, logger *slog.Logger) *EtcdRouteDistributor {
	if logger == nil {
		logger = slog.Default()
	}
	return &EtcdRouteDistributor{
		stateStore: stateStore,
		targets:    targets,
		logger:     logger,
		metrics:    noopMetrics{},
		tracer:     noopTracer{},
		routes:     make(map[string]model.TargetRoute),
		hidden:     make(map[string]hiddenNode),
	}
}

// SetTelemetry configures optional metrics and tracing recorders.
func (d *EtcdRouteDistributor) SetTelemetry(metrics outbound.MetricsRecorder, tracer outbound.TraceExporter) {
	d.metrics = ensureMetrics(metrics)
	d.tracer = ensureTracer(tracer)
}

// SetScopeDistributor sets the distributor used to announce route changes to
// agents. Must be called before Run() to take effect. Set to nil to disable it.
func (d *EtcdRouteDistributor) SetScopeDistributor(dist outbound.ScopeDistributor) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.distributor = dist
}

// AnnounceRoute persists a TargetRoute to etcd.
// The in-memory cache is updated by the watch goroutine.
func (d *EtcdRouteDistributor) AnnounceRoute(ctx context.Context, route model.TargetRoute) error {
	ctx, span := d.tracer.StartSpan(ctx, "RouteDistributor.AnnounceRoute", map[string]string{
		"omnimesh.namespace":           route.Namespace,
		"omnimesh.node":                route.NodeID,
		"omnimesh.destination.service": route.TargetService,
	})
	defer span.End()

	// Pass leaseID=0: the distributor announces routes from a global perspective,
	// not tied to a single node's connection lease.
	if err := d.stateStore.PersistTargetRoute(ctx, &route, 0); err != nil {
		span.SetError(err)
		return fmt.Errorf("etcd route distributor: announce %q: %w", route.Name, err)
	}
	d.metrics.IncrCounter(ctx, model.MetricCPRoutesAnnouncementsTotal, map[string]string{
		"transport": "grpc",
	})
	d.logger.Info("target route announced",
		"namespace", route.Namespace,
		"nodeID", route.NodeID,
		"targetService", route.TargetService,
		"name", route.Name,
	)
	return nil
}

// WithdrawRoute removes a TargetRoute from etcd.
// The in-memory cache is updated by the watch goroutine.
func (d *EtcdRouteDistributor) WithdrawRoute(ctx context.Context, route model.TargetRoute) error {
	ctx, span := d.tracer.StartSpan(ctx, "RouteDistributor.WithdrawRoute", map[string]string{
		"omnimesh.namespace":           route.Namespace,
		"omnimesh.node":                route.NodeID,
		"omnimesh.destination.service": route.TargetService,
	})
	defer span.End()

	if err := d.stateStore.DeleteTargetRoute(ctx, route.Namespace, route.NodeID, route.TargetService, route.Name); err != nil {
		span.SetError(err)
		return fmt.Errorf("etcd route distributor: withdraw %q: %w", route.Name, err)
	}
	d.metrics.IncrCounter(ctx, model.MetricCPRoutesWithdrawalsTotal, map[string]string{
		"transport": "grpc",
	})
	d.logger.Info("target route withdrawn",
		"namespace", route.Namespace,
		"nodeID", route.NodeID,
		"name", route.Name,
	)
	return nil
}

// AllRoutes returns all currently cached TargetRoutes.
func (d *EtcdRouteDistributor) AllRoutes() []model.TargetRoute {
	d.mu.RLock()
	defer d.mu.RUnlock()

	result := make([]model.TargetRoute, 0, len(d.routes))
	for _, r := range d.routes {
		result = append(result, r)
	}
	return result
}

// Run watches for changes, seeds the in-memory cache from etcd, and then applies them.
// It blocks until ctx is cancelled. Call as a goroutine.
func (d *EtcdRouteDistributor) Run(ctx context.Context) error {
	// Stop the watch if the initial load fails.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	// Open the watch before listing. A change made while the list is read is then
	// delivered as an event; listing first would lose it, and a withdrawn route
	// would stay in the cache. Events older than the list are applied in order, so
	// the cache still ends at the current state.
	eventCh, err := d.stateStore.WatchTargetRoutes(ctx)
	if err != nil {
		return fmt.Errorf("etcd route distributor: watch: %w", err)
	}

	nodeCh, err := d.stateStore.WatchNodes(ctx)
	if err != nil {
		return fmt.Errorf("etcd route distributor: watch nodes: %w", err)
	}

	if err := d.loadAll(ctx); err != nil {
		return fmt.Errorf("etcd route distributor: initial load: %w", err)
	}

	for {
		select {
		case event, ok := <-eventCh:
			if !ok {
				return nil // channel closed — context cancelled
			}
			d.handleRouteEvent(ctx, event)
		case event, ok := <-nodeCh:
			if !ok {
				return nil // channel closed — context cancelled
			}
			d.handleNodeEvent(ctx, event)
		case <-ctx.Done():
			return nil
		}
	}
}

func (d *EtcdRouteDistributor) loadAll(ctx context.Context) error {
	routes, err := d.stateStore.ListTargetRoutes(ctx, "")
	if err != nil {
		return err
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	d.routes = make(map[string]model.TargetRoute, len(routes))
	for _, tr := range routes {
		key := formatTargetRouteKey(tr.Namespace, tr.NodeID, tr.TargetService, tr.Name)
		d.routes[key] = *tr
	}

	d.logger.Info("etcd route distributor seeded", "count", len(d.routes))
	return nil
}

// handleRouteEvent updates the cache and announces the change, unless the route's
// node is hidden.
func (d *EtcdRouteDistributor) handleRouteEvent(ctx context.Context, event outbound.TargetRouteStateEvent) {
	switch event.Type {
	case outbound.StateEventPut:
		if event.Route == nil {
			d.logger.Warn("route distributor: event without a route", "key", event.Key)
			return
		}
		d.mu.Lock()
		d.routes[event.Key] = *event.Route
		d.mu.Unlock()
		if _, hidden := d.hidden[event.Route.NodeID]; hidden {
			return // announced when the node registers again
		}
		d.announce(ctx, model.ScopeUpdateAdd, d.withAddress(ctx, *event.Route))

	case outbound.StateEventDelete:
		d.mu.Lock()
		deleted, had := d.routes[event.Key]
		delete(d.routes, event.Key)
		d.mu.Unlock()
		if !had {
			return
		}
		if node, hidden := d.hidden[deleted.NodeID]; hidden {
			if node.deleted && len(d.routesOf(deleted.NodeID)) == 0 {
				delete(d.hidden, deleted.NodeID)
			}
			return // agents removed it when the drain began
		}
		d.announce(ctx, model.ScopeUpdateRemove, deleted)
	}
}

// handleNodeEvent hides the routes of a node that starts to drain, and announces them
// again when the node registers again. Route and node events come from separate
// watches, so either may be late: the result depends only on the last event of each.
func (d *EtcdRouteDistributor) handleNodeEvent(ctx context.Context, event outbound.NodeStateEvent) {
	if event.Node == nil {
		d.logger.Warn("route distributor: node event without a node", "key", event.Key)
		return
	}
	nodeID := event.Node.ID
	_, hidden := d.hidden[nodeID]
	routes := d.routesOf(nodeID)

	switch {
	case event.Type == outbound.StateEventDelete:
		if !hidden {
			return // its routes are deleted and announced one by one
		}
		if len(routes) == 0 {
			delete(d.hidden, nodeID)
			return
		}
		d.hidden[nodeID] = hiddenNode{deleted: true}

	case event.Node.Status == model.NodeStatusDraining:
		d.hidden[nodeID] = hiddenNode{}
		if hidden {
			return
		}
		d.logger.Info("node drains: agents remove its routes", "nodeID", nodeID, "routes", len(routes))
		d.announce(ctx, model.ScopeUpdateRemove, routes...)

	case hidden:
		delete(d.hidden, nodeID)
		d.logger.Info("node registered again after a drain: agents get its routes back", "nodeID", nodeID, "routes", len(routes))
		for i := range routes {
			routes[i] = d.withAddress(ctx, routes[i])
		}
		d.announce(ctx, model.ScopeUpdateAdd, routes...)
	}
}

// routesOf returns the cached routes of a node.
func (d *EtcdRouteDistributor) routesOf(nodeID string) []model.TargetRoute {
	d.mu.RLock()
	defer d.mu.RUnlock()
	var routes []model.TargetRoute
	for _, r := range d.routes {
		if r.NodeID == nodeID {
			routes = append(routes, r)
		}
	}
	return routes
}

// withAddress fills in where agents reach the route's node.
func (d *EtcdRouteDistributor) withAddress(ctx context.Context, route model.TargetRoute) model.TargetRoute {
	if route.Address != "" {
		return route
	}
	destNode, err := d.stateStore.GetNode(ctx, route.NodeID)
	if err != nil || destNode == nil {
		return route
	}
	route.Address = destNode.Addr
	route.Target = destNode.Target
	if destNode.Target != "" {
		netTarget, err := d.targets.Get(ctx, destNode.Target)
		if err == nil && netTarget != nil && netTarget.GatewayAddress != "" {
			route.TargetAddress = netTarget.GatewayAddress
		}
	}
	return route
}

// announce tells the agents about changed routes.
func (d *EtcdRouteDistributor) announce(ctx context.Context, updateType model.ScopeUpdateType, routes ...model.TargetRoute) {
	d.mu.RLock()
	dist := d.distributor
	d.mu.RUnlock()
	if dist == nil || len(routes) == 0 {
		return
	}
	start := time.Now()
	if err := dist.BroadcastUpdate(ctx, model.ScopeUpdate{Type: updateType, Routes: routes}); err != nil {
		d.logger.Warn("route distributor: broadcast failed", "nodeID", routes[0].NodeID, "routes", len(routes), "error", err)
		return
	}
	d.metrics.RecordHistogram(ctx, model.MetricCPRoutesDistributionDurationMs, float64(time.Since(start).Microseconds())/1000.0, nil)
}

// Compile-time interface check.
var _ outbound.RouteDistributor = (*EtcdRouteDistributor)(nil)
