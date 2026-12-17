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

// NodeDrainChecker reports whether a node is currently draining.
// Used to suppress individual route-deletion broadcasts for draining nodes,
// since agents already received a single drain broadcast.
type NodeDrainChecker interface {
	IsNodeDraining(nodeID string) bool
}

// EtcdRouteDistributor implements the RouteDistributor outbound port backed by etcd.
//
// It persists TargetRoute registrations using the shared StateStore,
// maintaining an in-memory cache that is seeded at startup and kept current via a
// background watch goroutine. This means:
//   - AnnounceRoute / WithdrawRoute are durable — routes survive restarts.
//   - AllRoutes is always a fast, lock-free in-memory read.
//   - DELETE events (including those from lease expiry) are broadcast to agents.
type EtcdRouteDistributor struct {
	stateStore   outbound.StateStore
	distributor  outbound.ScopeDistributor // set via SetScopeDistributor; may be nil
	drainChecker NodeDrainChecker          // set via SetNodeDrainChecker; may be nil
	logger       *slog.Logger
	targets      inbound.TargetManager
	metrics      outbound.MetricsRecorder
	tracer       outbound.TraceExporter

	mu     sync.RWMutex
	routes map[string]model.TargetRoute // keyed by full etcd key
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
	}
}

// SetTelemetry configures optional metrics and tracing recorders.
func (d *EtcdRouteDistributor) SetTelemetry(metrics outbound.MetricsRecorder, tracer outbound.TraceExporter) {
	d.metrics = ensureMetrics(metrics)
	d.tracer = ensureTracer(tracer)
}

// SetScopeDistributor sets the distributor used to broadcast route removal
// events to agents (e.g. when a node's lease expires). Must be called before
// Run() to take effect. Set to nil to disable broadcasting.
func (d *EtcdRouteDistributor) SetScopeDistributor(dist outbound.ScopeDistributor) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.distributor = dist
}

// SetNodeDrainChecker sets the checker used to suppress route-deletion broadcasts
// for draining nodes. Must be called before Run() to take effect.
func (d *EtcdRouteDistributor) SetNodeDrainChecker(checker NodeDrainChecker) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.drainChecker = checker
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

	if err := d.loadAll(ctx); err != nil {
		return fmt.Errorf("etcd route distributor: initial load: %w", err)
	}

	for {
		select {
		case event, ok := <-eventCh:
			if !ok {
				return nil // channel closed — context cancelled
			}
			d.handleEvent(event)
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

func (d *EtcdRouteDistributor) handleEvent(event outbound.TargetRouteStateEvent) {
	d.mu.Lock()

	switch event.Type {
	case outbound.StateEventPut:
		if event.Route != nil {
			d.routes[event.Key] = *event.Route
		}
		dist := d.distributor
		d.mu.Unlock()

		updated := *event.Route
		if updated.Address == "" {
			destNode, err := d.stateStore.GetNode(context.Background(), updated.NodeID)
			if err == nil && destNode != nil {
				updated.Address = destNode.Addr
				updated.Target = destNode.Target
				if destNode.Target != "" {
					netTarget, tErr := d.targets.Get(context.Background(), destNode.Target)
					if tErr == nil && netTarget != nil && netTarget.GatewayAddress != "" {
						updated.TargetAddress = netTarget.GatewayAddress
					}
				}
			}
		}
		update := model.ScopeUpdate{
			Type:   model.ScopeUpdateAdd,
			Routes: []model.TargetRoute{updated},
		}
		distStart := time.Now()
		if err := dist.BroadcastUpdate(context.Background(), update); err != nil {
			d.logger.Warn("route distributor: broadcast add failed",
				"route", updated.Name,
				"nodeID", updated.NodeID,
				"error", err,
			)
		} else {
			d.metrics.RecordHistogram(context.Background(), model.MetricCPRoutesDistributionDurationMs, float64(time.Since(distStart).Microseconds())/1000.0, nil)
		}

	case outbound.StateEventDelete:
		// Capture the route before removing it so we can broadcast.
		deleted, had := d.routes[event.Key]
		delete(d.routes, event.Key)
		dist := d.distributor
		checker := d.drainChecker
		d.mu.Unlock()

		// Suppress broadcast if the route belongs to a draining node —
		// agents already received a single drain broadcast from NodeUpdateService.
		if had && checker != nil && checker.IsNodeDraining(deleted.NodeID) {
			d.logger.Debug("route distributor: suppressing delete broadcast for draining node",
				"route", deleted.Name,
				"nodeID", deleted.NodeID,
			)
			return
		}

		if had && dist != nil {
			update := model.ScopeUpdate{
				Type:   model.ScopeUpdateRemove,
				Routes: []model.TargetRoute{deleted},
			}
			distStart := time.Now()
			if err := dist.BroadcastUpdate(context.Background(), update); err != nil {
				d.logger.Warn("route distributor: broadcast remove failed",
					"route", deleted.Name,
					"nodeID", deleted.NodeID,
					"error", err,
				)
			} else {
				d.metrics.RecordHistogram(context.Background(), model.MetricCPRoutesDistributionDurationMs, float64(time.Since(distStart).Microseconds())/1000.0, nil)
			}
		}
	}
}

// Compile-time interface check.
var _ outbound.RouteDistributor = (*EtcdRouteDistributor)(nil)
