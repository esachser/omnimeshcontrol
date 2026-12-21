// SPDX-License-Identifier: GPL-3.0-or-later

package route

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/esachser/omnimeshcontrol/internal/application/telemetry"
	"github.com/esachser/omnimeshcontrol/internal/domain/model"
	"github.com/esachser/omnimeshcontrol/internal/domain/service"
	"github.com/esachser/omnimeshcontrol/internal/port/inbound"
	"github.com/esachser/omnimeshcontrol/internal/port/outbound"
)

// RouteAppService implements the RouteManager inbound port. It stores routes; the
// RouteDistributor watches the store and announces the changes to agents.
type RouteAppService struct {
	state   outbound.StateStore
	tracker service.NodeTracker
	logger  *slog.Logger
	metrics outbound.MetricsRecorder
	tracer  outbound.TraceExporter
}

// NewRouteAppService creates a new RouteAppService.
func NewRouteAppService(state outbound.StateStore, logger *slog.Logger) *RouteAppService {
	if logger == nil {
		logger = slog.Default()
	}
	return &RouteAppService{
		state:   state,
		logger:  logger,
		metrics: telemetry.NoopMetricsRecorder{},
		tracer:  telemetry.NoopTraceExporter{},
	}
}

// SetTelemetry injects optional metrics and tracing ports.
func (s *RouteAppService) SetTelemetry(metrics outbound.MetricsRecorder, tracer outbound.TraceExporter) {
	s.metrics = telemetry.EnsureMetrics(metrics)
	s.tracer = telemetry.EnsureTracer(tracer)
}

// SetNodeTracker sets the node tracker.
func (s *RouteAppService) SetNodeTracker(t service.NodeTracker) {
	s.tracker = t
}

// Apply creates or updates a target route.
func (s *RouteAppService) Apply(ctx context.Context, route *model.TargetRoute) error {
	ctx, span := s.tracer.StartSpan(ctx, "RouteAppService.Apply", map[string]string{
		"omnimesh.namespace":           route.Namespace,
		"omnimesh.node":                route.NodeID,
		"omnimesh.destination.service": route.TargetService,
	})
	defer span.End()

	if route.Name == "" || route.Namespace == "" || route.NodeID == "" || route.TargetService == "" {
		err := fmt.Errorf("route apply: name, namespace, nodeID and targetService are required")
		span.SetError(err)
		return err
	}

	var leaseID int64
	if s.tracker != nil {
		leaseID = s.tracker.LeaseID(route.NodeID)
	}

	if err := s.state.PersistTargetRoute(ctx, route, leaseID); err != nil {
		err = fmt.Errorf("route apply: %w", err)
		span.SetError(err)
		return err
	}

	s.metrics.IncrCounter(ctx, model.MetricCPRoutesAnnouncementsTotal, map[string]string{
		"transport": "grpc",
	})

	s.logger.Info("target route applied", "namespace", route.Namespace, "name", route.Name, "targetService", route.TargetService)

	return nil
}

// Get retrieves a target route by namespace and name.
func (s *RouteAppService) Get(ctx context.Context, namespace, name, serviceName, nodeId string) (*model.TargetRoute, error) {
	return s.state.GetTargetRoute(ctx, namespace, nodeId, serviceName, name)
}

// List returns all target routes, optionally filtered by namespace.
func (s *RouteAppService) List(ctx context.Context, namespace string) ([]*model.TargetRoute, error) {
	return s.state.ListTargetRoutes(ctx, namespace)
}

// ListByNode returns the target routes of a node.
func (s *RouteAppService) ListByNode(ctx context.Context, nodeId string) ([]*model.TargetRoute, error) {
	routes, err := s.state.ListTargetRoutesByNode(ctx, nodeId)
	if err != nil {
		return nil, fmt.Errorf("route list by node: %w", err)
	}
	return routes, nil
}

// Delete removes a target route.
func (s *RouteAppService) Delete(ctx context.Context, namespace, name, serviceName, nodeId string) error {
	ctx, span := s.tracer.StartSpan(ctx, "RouteAppService.Delete", map[string]string{
		"omnimesh.namespace":           namespace,
		"omnimesh.node":                nodeId,
		"omnimesh.destination.service": serviceName,
	})
	defer span.End()

	err := s.state.DeleteTargetRoute(ctx, namespace, nodeId, serviceName, name)
	if err != nil {
		err = fmt.Errorf("route delete: %w", err)
		span.SetError(err)
		return err
	}

	s.metrics.IncrCounter(ctx, model.MetricCPRoutesWithdrawalsTotal, map[string]string{
		"transport": "grpc",
	})

	s.logger.Info("target route deleted", "namespace", namespace, "name", name)

	return nil
}

func (s *RouteAppService) ClearRoutes(ctx context.Context) error {
	err := s.state.ClearTargetRoutes(ctx)
	if err != nil {
		return fmt.Errorf("route clear: %w", err)
	}

	s.logger.Info("target routes cleared")
	return nil
}

// Compile-time interface check.
var _ inbound.RouteManager = (*RouteAppService)(nil)
