// SPDX-License-Identifier: GPL-3.0-or-later

package scope

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/esachser/omnimeshcontrol/internal/application/mapper"
	"github.com/esachser/omnimeshcontrol/internal/application/telemetry"
	"github.com/esachser/omnimeshcontrol/internal/domain/model"
	"github.com/esachser/omnimeshcontrol/internal/port/inbound"
	"github.com/esachser/omnimeshcontrol/internal/port/outbound"
)

// AgentScopeAppService implements the AgentScopeManager inbound port.
// It calculates the full scope of services, routes, policies, and health
// data that a given agent needs based on its registered services and the
// dependency graph.
type AgentScopeAppService struct {
	resources   outbound.ResourceStore
	state       outbound.StateStore
	policyStore outbound.TrafficPolicyStore
	healthStore outbound.EndpointHealthStore
	depStore    outbound.DependencyStore
	routes      outbound.RouteDistributor
	targets     inbound.TargetManager
	authz       inbound.AuthorizationPolicyManager
	namespaces  inbound.NamespaceManager
	logger      *slog.Logger
	metrics     outbound.MetricsRecorder
	tracer      outbound.TraceExporter
}

// NewAgentScopeAppService creates a new AgentScopeAppService.
func NewAgentScopeAppService(
	resources outbound.ResourceStore,
	state outbound.StateStore,
	policyStore outbound.TrafficPolicyStore,
	healthStore outbound.EndpointHealthStore,
	depStore outbound.DependencyStore,
	routes outbound.RouteDistributor,
	targets inbound.TargetManager,
	authz inbound.AuthorizationPolicyManager,
	namespaces inbound.NamespaceManager,
	logger *slog.Logger,
) *AgentScopeAppService {
	if logger == nil {
		logger = slog.Default()
	}
	return &AgentScopeAppService{
		resources:   resources,
		state:       state,
		policyStore: policyStore,
		healthStore: healthStore,
		depStore:    depStore,
		routes:      routes,
		targets:     targets,
		authz:       authz,
		namespaces:  namespaces,
		logger:      logger,
		metrics:     telemetry.NoopMetricsRecorder{},
		tracer:      telemetry.NoopTraceExporter{},
	}
}

// SetTelemetry injects optional metrics and tracing ports.
func (s *AgentScopeAppService) SetTelemetry(metrics outbound.MetricsRecorder, tracer outbound.TraceExporter) {
	s.metrics = telemetry.EnsureMetrics(metrics)
	s.tracer = telemetry.EnsureTracer(tracer)
}

// GetAgentScope builds the full scope for an agent.
func (s *AgentScopeAppService) GetAgentScope(ctx context.Context, nodeID string) (*model.AgentScope, error) {
	ctx, span := s.tracer.StartSpan(ctx, "AgentScopeAppService.GetAgentScope", map[string]string{
		"omnimesh.node": nodeID,
	})
	defer span.End()

	scope := &model.AgentScope{NodeID: nodeID}

	allResources, err := s.resources.List(ctx, "core.omnimesh.io/v1/Service/")
	if err != nil {
		err = fmt.Errorf("scope: list services: %w", err)
		span.SetError(err)
		return nil, err
	}

	for _, r := range allResources {
		svc, mapErr := mapper.ResourceToService(r)
		if mapErr != nil {
			continue
		}
		addr, addrErr := s.state.GetIPAllocation(ctx, svc.ID)
		if addrErr == nil {
			svc.MeshAddr = addr
		}
		scope.Services = append(scope.Services, *svc)
	}

	for _, svc := range scope.Services {
		policy, pErr := s.policyStore.GetPolicyByService(ctx, svc.ID)
		if pErr == nil && policy != nil {
			scope.TrafficPolicies = append(scope.TrafficPolicies, *policy)
		}
	}

	for _, svc := range scope.Services {
		healthRecords, hErr := s.healthStore.ListEndpointHealth(ctx, svc.ID)
		if hErr == nil {
			for _, h := range healthRecords {
				scope.EndpointHealth = append(scope.EndpointHealth, *h)
			}
		}
	}

	reqNode, err := s.state.GetNode(ctx, nodeID)
	if err != nil {
		s.logger.Warn("failed to get requesting node locality", "nodeID", nodeID, "error", err)
	}
	reqTarget := ""
	if reqNode != nil {
		reqTarget = reqNode.Target
	}

	if s.routes != nil {
		allRoutes := s.routes.AllRoutes()
		for _, tr := range allRoutes {
			routeCopy := model.TargetRoute{
				Name:          tr.Name,
				Namespace:     tr.Namespace,
				TargetService: tr.TargetService,
				NodeID:        tr.NodeID,
				Labels:        tr.Labels,
			}

			destNode, nErr := s.state.GetNode(ctx, tr.NodeID)
			if nErr == nil && destNode != nil {
				// Connected agents were told to remove these routes when the drain
				// began, and are not told again when the routes are deleted.
				if destNode.Status == model.NodeStatusDraining {
					continue
				}
				routeCopy.Address = destNode.Addr
				routeCopy.Target = destNode.Target
				if destNode.Target != reqTarget && destNode.Target != "" {
					netTarget, tErr := s.targets.Get(ctx, destNode.Target)
					if tErr == nil && netTarget != nil && netTarget.GatewayAddress != "" {
						routeCopy.TargetAddress = netTarget.GatewayAddress
					}
				}
			}

			scope.Routes = append(scope.Routes, routeCopy)
		}
	}

	authzPolicies, err := s.authz.List(ctx, "")
	if err != nil {
		return nil, fmt.Errorf("scope: list authorization policies: %w", err)
	}
	scope.AuthzPolicies = make([]model.AuthorizationPolicy, len(authzPolicies))
	for i, ap := range authzPolicies {
		scope.AuthzPolicies[i] = *ap
	}

	if s.namespaces != nil {
		nsList, nsErr := s.namespaces.List(ctx)
		if nsErr != nil {
			return nil, fmt.Errorf("scope: list namespaces: %w", nsErr)
		}
		for _, ns := range nsList {
			scope.Namespaces = append(scope.Namespaces, *ns)
		}
	} else if s.resources != nil {
		nsResources, nsErr := s.resources.List(ctx, "core.omnimesh.io/v1/Namespace/")
		if nsErr != nil {
			return nil, fmt.Errorf("scope: list namespaces: %w", nsErr)
		}
		for _, r := range nsResources {
			ns, mapErr := mapper.ResourceToNamespace(r)
			if mapErr != nil {
				continue
			}
			scope.Namespaces = append(scope.Namespaces, *ns)
		}
	}

	blockedNodes, err := s.resources.List(ctx, mapper.BlockedNodePrefix)
	if err != nil {
		return nil, fmt.Errorf("scope: list blocked nodes: %w", err)
	}
	for _, r := range blockedNodes {
		scope.BlockedNodes = append(scope.BlockedNodes, r.Metadata.Name)
	}

	s.metrics.RecordHistogram(ctx, model.MetricCPScopeServicesPerAgent, float64(len(scope.Services)), nil)

	s.logger.Info("agent scope computed",
		"nodeID", nodeID,
		"services", len(scope.Services),
		"policies", len(scope.TrafficPolicies),
		"healthRecords", len(scope.EndpointHealth),
		"routes", len(scope.Routes),
		"namespaces", len(scope.Namespaces),
	)

	return scope, nil
}

// Compile-time interface check.
var _ inbound.AgentScopeManager = (*AgentScopeAppService)(nil)
