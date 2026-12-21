// SPDX-License-Identifier: GPL-3.0-or-later

package grpcadapter

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"time"

	omnimeshv1 "github.com/esachser/omnimeshcontrol/api/gen/omnimesh/v1"
	"github.com/esachser/omnimeshcontrol/internal/application/telemetry"
	"github.com/esachser/omnimeshcontrol/internal/domain/model"
	"github.com/esachser/omnimeshcontrol/internal/port/inbound"
	"github.com/esachser/omnimeshcontrol/internal/port/outbound"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"
)

// AgentServer implements the AgentService gRPC server.
// It handles the persistent bidirectional stream for agent communication.
type AgentServer struct {
	omnimeshv1.UnimplementedAgentServiceServer
	nodeRegistrar  inbound.NodeRegistrar
	healthReporter inbound.ServiceHealthReporter
	scopeManager   inbound.AgentScopeManager
	routeManager   inbound.RouteManager
	logger         *slog.Logger
	metrics        outbound.MetricsRecorder
	tracer         outbound.TraceExporter
	// nodeIdentity, when set, requires each agent's SPIFFE ID to name its node.
	nodeIdentity *model.NodeIdentity
	// serviceProofs checks the services agents announce. It is used with nodeIdentity.
	serviceProofs outbound.ServiceProofVerifier

	mu                  sync.RWMutex
	activeStreams       map[string]omnimeshv1.AgentService_AgentStreamServer
	activeNodePlatforms map[string]string
}

// NewAgentServer creates a new AgentServer.
func NewAgentServer(
	nodeRegistrar inbound.NodeRegistrar,
	healthReporter inbound.ServiceHealthReporter,
	scopeManager inbound.AgentScopeManager,
	routeManager inbound.RouteManager,
	logger *slog.Logger,
) *AgentServer {
	if logger == nil {
		logger = slog.Default()
	}
	return &AgentServer{
		nodeRegistrar:       nodeRegistrar,
		healthReporter:      healthReporter,
		scopeManager:        scopeManager,
		routeManager:        routeManager,
		logger:              logger,
		metrics:             telemetry.NoopMetricsRecorder{},
		tracer:              telemetry.NoopTraceExporter{},
		activeStreams:       make(map[string]omnimeshv1.AgentService_AgentStreamServer),
		activeNodePlatforms: make(map[string]string),
	}
}

// RequireNodeIdentity makes every agent stream present the SPIFFE ID of the node
// it registers as, as defined by ids, and prove each service it announces with a
// JWT-SVID that proofs accepts. Call it before serving, when agents connect over
// mTLS. Without it, neither nodes nor services are checked. With nil proofs, every
// announced service is refused.
func (s *AgentServer) RequireNodeIdentity(ids model.NodeIdentity, proofs outbound.ServiceProofVerifier) {
	s.nodeIdentity = &ids
	s.serviceProofs = proofs
}

// peerSPIFFEID returns the SPIFFE ID of the leaf certificate the peer presented
// over mTLS, or "" when there is none.
func peerSPIFFEID(ctx context.Context) string {
	p, ok := peer.FromContext(ctx)
	if !ok {
		return ""
	}
	tlsInfo, ok := p.AuthInfo.(credentials.TLSInfo)
	if !ok || len(tlsInfo.State.PeerCertificates) == 0 {
		return ""
	}
	for _, uri := range tlsInfo.State.PeerCertificates[0].URIs {
		if uri.Scheme == "spiffe" {
			return uri.String()
		}
	}
	return ""
}

// SetTelemetry injects optional metrics and tracing ports into the server.
func (s *AgentServer) SetTelemetry(metrics outbound.MetricsRecorder, tracer outbound.TraceExporter) {
	s.metrics = telemetry.EnsureMetrics(metrics)
	s.tracer = telemetry.EnsureTracer(tracer)
}

// AgentStream handles the persistent bidirectional gRPC stream.
// The first message MUST be a RegisterNodeRequest.
// Stream liveness == agent liveness (no heartbeat RPC).
func (s *AgentServer) AgentStream(stream omnimeshv1.AgentService_AgentStreamServer) error {
	ctx := stream.Context()

	// Read the first message — must be registration.
	firstMsg, err := stream.Recv()
	if err != nil {
		return status.Errorf(codes.InvalidArgument, "failed to receive registration: %v", err)
	}

	reg := firstMsg.GetRegisterNode()
	if reg == nil {
		return status.Error(codes.InvalidArgument, "first message must be RegisterNodeRequest")
	}

	nodeID := reg.NodeId
	if err := model.ValidateNodeID(nodeID); err != nil {
		return status.Errorf(codes.InvalidArgument, "register node: %v", err)
	}

	spiffeID := peerSPIFFEID(ctx)
	if s.nodeIdentity != nil {
		if err := s.nodeIdentity.Verify(nodeID, spiffeID); err != nil {
			s.logger.Warn("agent stream refused: SPIFFE ID does not name the node",
				"nodeID", nodeID, "addr", reg.Addr, "spiffeID", spiffeID, "error", err)
			return status.Errorf(codes.PermissionDenied, "register node: %v", err)
		}
		s.logger.Info("agent stream opened with a verified node identity", "nodeID", nodeID, "addr", reg.Addr, "spiffeID", spiffeID)
	} else {
		s.logger.Warn("agent stream opened without node identity check (SPIRE disabled)", "nodeID", nodeID, "addr", reg.Addr)
	}

	platform := platformFromString(reg.Platform)
	platformStr := platform.String()

	regCtx, regSpan := s.tracer.StartSpan(ctx, "AgentService.Register", map[string]string{
		"omnimesh.node":     nodeID,
		"omnimesh.platform": platformStr,
	})

	// Build node model.
	node := &model.Node{
		ID:       nodeID,
		Platform: platform,
		Target:   reg.Target,
		Addr:     reg.Addr,
		Labels:   reg.Labels,
	}

	// Register the node.
	if err := s.nodeRegistrar.RegisterNode(regCtx, node); err != nil {
		regSpan.SetError(err)
		regSpan.End()
		return status.Errorf(codes.Internal, "register node: %v", err)
	}

	// Persist TargetRoutes for the node's initial services, and drop the routes of an
	// earlier stream that the node cannot prove now.
	services := s.provenServices(regCtx, nodeID, reg.Services)
	if err := s.removeUnprovenRoutes(regCtx, nodeID, services); err != nil {
		regSpan.SetError(err)
		regSpan.End()
		return status.Errorf(codes.Internal, "register node: remove unproven routes: %v", err)
	}
	for _, svcInfo := range services {
		s.applyTargetRoute(regCtx, svcInfo, nodeID)
	}
	regSpan.End()

	s.mu.Lock()
	s.activeStreams[nodeID] = stream
	s.activeNodePlatforms[nodeID] = platformStr
	connectedCount := s.countPlatformLocked(platformStr)
	s.mu.Unlock()
	s.metrics.SetGauge(ctx, model.MetricCPNodesConnected, float64(connectedCount), map[string]string{
		"platform": platformStr,
	})

	// On stream close (normal or error), handle disconnect.
	defer func() {
		s.mu.Lock()
		delete(s.activeStreams, nodeID)
		delete(s.activeNodePlatforms, nodeID)
		remaining := s.countPlatformLocked(platformStr)
		s.mu.Unlock()
		s.metrics.SetGauge(context.Background(), model.MetricCPNodesConnected, float64(remaining), map[string]string{
			"platform": platformStr,
		})

		s.nodeRegistrar.OnStreamDisconnect(ctx, nodeID)
		s.logger.Info("agent stream closed", "nodeID", nodeID)
	}()

	// Send initial scope snapshot.
	snapCtx, snapSpan := s.tracer.StartSpan(ctx, "AgentService.SendScopeSnapshot", map[string]string{
		"omnimesh.node": nodeID,
	})
	scope, err := s.scopeManager.GetAgentScope(snapCtx, nodeID)
	if err != nil {
		snapSpan.SetError(err)
		snapSpan.End()
		s.logger.Warn("failed to get agent scope", "nodeID", nodeID, "error", err)
	} else {
		snapshot := scopeToProto(scope)
		s.setServiceSPIFFEIDs(snapshot.Services)
		if err := stream.Send(&omnimeshv1.AgentStreamResponse{
			Payload: &omnimeshv1.AgentStreamResponse_ScopeSnapshot{ScopeSnapshot: snapshot},
		}); err != nil {
			snapSpan.SetError(err)
			snapSpan.End()
			return status.Errorf(codes.Internal, "send scope snapshot: %v", err)
		}
		snapSpan.End()
		s.metrics.IncrCounter(snapCtx, model.MetricCPScopeSnapshotsTotal, map[string]string{
			"node_id": nodeID,
		})
	}

	// Process incoming messages.
messagereceiver:
	for {
		msg, err := stream.Recv()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}

		switch payload := msg.Payload.(type) {
		case *omnimeshv1.AgentStreamRequest_HealthReport:
			s.handleHealthReport(ctx, payload.HealthReport, nodeID)
		case *omnimeshv1.AgentStreamRequest_UpdateNodeServices:
			s.handleUpdateNodeServices(ctx, payload.UpdateNodeServices, nodeID)
		case *omnimeshv1.AgentStreamRequest_DrainNode:
			s.handleDrainNode(ctx, payload.DrainNode, nodeID)
			break messagereceiver
		default:
			s.logger.Warn("unknown agent message type", "nodeID", nodeID)
		}
	}
	return nil
}

func (s *AgentServer) handleHealthReport(ctx context.Context, report *omnimeshv1.HealthReport, nodeID string) {
	ctx, span := s.tracer.StartSpan(ctx, "AgentService.HandleHealthReport", map[string]string{
		"omnimesh.node":                nodeID,
		"omnimesh.destination.service": report.ServiceName,
	})
	defer span.End()

	health := &model.EndpointHealth{
		ServiceID: model.ServiceID{
			Namespace: report.Namespace,
			Name:      report.ServiceName,
		},
		RouteName: report.RouteName,
		Status:    healthStatusFromProto(report.Status),
		ProbeType: probeTypeFromString(report.ProbeType),
		NodeID:    nodeID,
	}
	if err := s.healthReporter.ReportEndpointHealth(ctx, health); err != nil {
		span.SetError(err)
		s.logger.Warn("failed to process health report", "nodeID", nodeID, "error", err)
	}
}

func (s *AgentServer) handleUpdateNodeServices(ctx context.Context, req *omnimeshv1.UpdateNodeServicesRequest, nodeID string) {
	ctx, span := s.tracer.StartSpan(ctx, "AgentService.HandleUpdateNodeServices", map[string]string{
		"omnimesh.node": nodeID,
	})
	defer span.End()

	var added, removed []model.ServiceID

	for _, raw := range s.provenServices(ctx, nodeID, req.AddedServices) {
		svcID := model.ServiceID{
			Namespace: raw.Namespace,
			Name:      raw.Name,
		}
		added = append(added, svcID)
		s.applyTargetRoute(ctx, raw, nodeID)
	}

	for _, raw := range req.RemovedServices {
		svcID := model.ServiceID{
			Namespace: raw.Namespace,
			Name:      raw.Name,
		}
		removed = append(removed, svcID)
		if err := s.routeManager.Delete(ctx, raw.Namespace, raw.Id, raw.Name, nodeID); err != nil {
			s.logger.Warn("failed to delete target route", "nodeID", nodeID, "route", raw.Id, "error", err)
		}
	}

	if err := s.nodeRegistrar.UpdateNodeServices(ctx, nodeID, added, removed); err != nil {
		span.SetError(err)
		s.logger.Warn("failed to process update node services", "nodeID", nodeID, "error", err)
	}
}

func (s *AgentServer) handleDrainNode(ctx context.Context, drain *omnimeshv1.DrainNodeRequest, nodeID string) {
	ctx, span := s.tracer.StartSpan(ctx, "AgentService.HandleDrainNode", map[string]string{
		"omnimesh.node": nodeID,
	})
	defer span.End()

	if err := s.nodeRegistrar.DrainNode(ctx, nodeID); err != nil {
		span.SetError(err)
		s.logger.Warn("failed to process drain node", "nodeID", nodeID, "error", err)
	}
}

// applyTargetRoute persists a TargetRoute for a service reported by an agent.
func (s *AgentServer) applyTargetRoute(ctx context.Context, svcInfo *omnimeshv1.NodeServiceInfo, nodeID string) {
	route := &model.TargetRoute{
		NodeID:        nodeID,
		Name:          svcInfo.Id,
		Namespace:     svcInfo.Namespace,
		TargetService: svcInfo.Name,
		Labels:        svcInfo.Labels,
	}
	if err := s.routeManager.Apply(ctx, route); err != nil {
		s.logger.Warn("failed to apply target route", "nodeID", nodeID, "route", svcInfo.Id, "error", err)
	}
}

// --- Helper functions ---

func platformFromString(s string) model.NodePlatform {
	switch s {
	case "linux":
		return model.NodePlatformLinux
	case "windows":
		return model.NodePlatformWindows
	case "darwin":
		return model.NodePlatformDarwin
	default:
		return model.NodePlatformLinux
	}
}

func healthStatusFromProto(s omnimeshv1.EndpointHealthStatus) model.EndpointHealthStatus {
	switch s {
	case omnimeshv1.EndpointHealthStatus_ENDPOINT_HEALTH_STATUS_HEALTHY:
		return model.EndpointHealthHealthy
	case omnimeshv1.EndpointHealthStatus_ENDPOINT_HEALTH_STATUS_UNHEALTHY:
		return model.EndpointHealthUnhealthy
	case omnimeshv1.EndpointHealthStatus_ENDPOINT_HEALTH_STATUS_DRAINING:
		return model.EndpointHealthDraining
	default:
		return model.EndpointHealthUnknown
	}
}

func probeTypeFromString(s string) model.HealthProbeType {
	switch s {
	case "HTTP":
		return model.HealthProbeHTTP
	case "gRPC":
		return model.HealthProbeGRPC
	default:
		return model.HealthProbeTCP
	}
}

func scopeToProto(scope *model.AgentScope) *omnimeshv1.ScopeSnapshot {
	snapshot := &omnimeshv1.ScopeSnapshot{}

	for _, svc := range scope.Services {
		snapshot.Services = append(snapshot.Services, serviceToAgentProto(svc))
	}

	for _, route := range scope.Routes {
		ri := &omnimeshv1.RouteInfo{
			Namespace:   route.Namespace,
			ServiceName: route.TargetService,
			TargetNodes: []*omnimeshv1.NodeEndpointInfo{
				{
					NodeId:        route.NodeID,
					Labels:        route.Labels,
					Addr:          route.Address,
					RouteName:     route.Name,
					Target:        route.Target,
					TargetAddress: route.TargetAddress,
					Id:            route.Name,
				},
			},
		}
		snapshot.Routes = append(snapshot.Routes, ri)
	}

	for _, policy := range scope.TrafficPolicies {
		snapshot.TrafficPolicies = append(snapshot.TrafficPolicies, trafficPolicyToProto(policy))
	}

	for _, health := range scope.EndpointHealth {
		snapshot.EndpointHealth = append(snapshot.EndpointHealth, endpointHealthToProto(health))
	}

	for _, policy := range scope.AuthzPolicies {
		snapshot.AuthzPolicies = append(snapshot.AuthzPolicies, authzPolicyToAgentProto(policy))
	}

	for _, ns := range scope.Namespaces {
		snapshot.Namespaces = append(snapshot.Namespaces, namespaceToAgentProto(ns))
	}

	return snapshot
}

// PushUpdate pushes a differential scope update to a specific agent node.
func (s *AgentServer) PushUpdate(ctx context.Context, nodeID string, update model.ScopeUpdate) error {
	updateType := scopeUpdateTypeString(update.Type)
	ctx, span := s.tracer.StartSpan(ctx, "AgentService.PushUpdate", map[string]string{
		"omnimesh.node":        nodeID,
		"omnimesh.update.type": updateType,
	})
	defer span.End()

	s.mu.RLock()
	stream, ok := s.activeStreams[nodeID]
	s.mu.RUnlock()

	if !ok {
		err := fmt.Errorf("active stream not found for node %q", nodeID)
		span.SetError(err)
		return err
	}

	protoUpdate := scopeUpdateToProto(update)
	s.setServiceSPIFFEIDs(protoUpdate.Services)

	if err := stream.Send(&omnimeshv1.AgentStreamResponse{
		Payload: &omnimeshv1.AgentStreamResponse_ScopeUpdate{ScopeUpdate: protoUpdate},
	}); err != nil {
		span.SetError(err)
		return fmt.Errorf("send scope update: %w", err)
	}

	s.metrics.IncrCounter(ctx, model.MetricCPScopeUpdatesTotal, map[string]string{
		"node_id":     nodeID,
		"update_type": updateType,
	})
	return nil
}

func scopeUpdateTypeToProto(t model.ScopeUpdateType) omnimeshv1.ScopeUpdateType {
	switch t {
	case model.ScopeUpdateModify:
		return omnimeshv1.ScopeUpdateType_SCOPE_UPDATE_TYPE_MODIFY
	case model.ScopeUpdateRemove:
		return omnimeshv1.ScopeUpdateType_SCOPE_UPDATE_TYPE_REMOVE
	default:
		return omnimeshv1.ScopeUpdateType_SCOPE_UPDATE_TYPE_ADD
	}
}

func scopeUpdateToProto(update model.ScopeUpdate) *omnimeshv1.ScopeUpdate {
	protoUpdate := &omnimeshv1.ScopeUpdate{
		Type: scopeUpdateTypeToProto(update.Type),
	}

	for _, svc := range update.Services {
		protoUpdate.Services = append(protoUpdate.Services, serviceToAgentProto(svc))
	}

	for _, route := range update.Routes {
		ri := &omnimeshv1.RouteInfo{
			Namespace:   route.Namespace,
			ServiceName: route.TargetService,
			TargetNodes: []*omnimeshv1.NodeEndpointInfo{
				{
					NodeId:        route.NodeID,
					Labels:        route.Labels,
					Addr:          route.Address,
					RouteName:     route.Name,
					Target:        route.Target,
					TargetAddress: route.TargetAddress,
					Id:            route.Name,
				},
			},
		}
		protoUpdate.Routes = append(protoUpdate.Routes, ri)
	}

	for _, policy := range update.TrafficPolicies {
		protoUpdate.TrafficPolicies = append(protoUpdate.TrafficPolicies, trafficPolicyToProto(policy))
	}

	for _, health := range update.EndpointHealth {
		protoUpdate.EndpointHealth = append(protoUpdate.EndpointHealth, endpointHealthToProto(health))
	}

	for _, policy := range update.AuthzPolicies {
		protoUpdate.AuthzPolicies = append(protoUpdate.AuthzPolicies, authzPolicyToAgentProto(policy))
	}

	for _, ns := range update.Namespaces {
		protoUpdate.Namespaces = append(protoUpdate.Namespaces, namespaceToAgentProto(ns))
	}

	return protoUpdate
}

// setServiceSPIFFEIDs fills in each service's SPIFFE ID, which callers require
// from the receiving agent (RFC-0007). It needs the trust domain, which is only
// known when SPIRE is enabled; otherwise the IDs stay empty.
func (s *AgentServer) setServiceSPIFFEIDs(services []*omnimeshv1.ServiceInfo) {
	if s.nodeIdentity == nil {
		return
	}
	td := s.nodeIdentity.TrustDomain()
	for _, info := range services {
		info.SpiffeId = model.ServiceSPIFFEID(td, model.ServiceID{Namespace: info.Namespace, Name: info.Name})
	}
}

func serviceToAgentProto(svc model.Service) *omnimeshv1.ServiceInfo {
	info := &omnimeshv1.ServiceInfo{
		Namespace: svc.ID.Namespace,
		Name:      svc.ID.Name,
		Protocol:  svc.Protocol.AgentProtocol(),
		Port:      int32(svc.Port),
	}
	for _, set := range svc.EffectiveSelectorSets() {
		info.SelectorSets = append(info.SelectorSets, &omnimeshv1.SelectorSet{
			Selectors: set,
		})
	}
	if svc.MeshAddr.IsValid() {
		info.MeshAddr = svc.MeshAddr.String()
	}
	return info
}

func trafficPolicyToProto(policy model.TrafficPolicy) *omnimeshv1.TrafficPolicyInfo {
	return &omnimeshv1.TrafficPolicyInfo{
		Name:                   policy.Name,
		Namespace:              policy.Namespace,
		TargetServiceNamespace: policy.TargetService.Namespace,
		TargetServiceName:      policy.TargetService.Name,
		Retry:                  retryPolicyToProto(policy.Retry),
		CircuitBreaker:         circuitBreakerPolicyToProto(policy.CircuitBreaker),
		RateLimiter:            rateLimitPolicyToProto(policy.RateLimiter),
		LoadBalancer:           loadBalancerPolicyToProto(policy.LoadBalancer),
		OutlierDetection:       outlierDetectionPolicyToProto(policy.OutlierDetection),
		Routes:                 trafficRoutesToProto(policy.Routes),
	}
}

func retryPolicyToProto(p *model.RetryPolicy) *omnimeshv1.RetryPolicyInfo {
	if p == nil {
		return nil
	}
	info := &omnimeshv1.RetryPolicyInfo{
		MaxRetries:    int32(p.MaxRetries),
		RetryOn:       p.RetryOn,
		BackoffBaseMs: p.BackoffBase.Milliseconds(),
		BackoffMaxMs:  p.BackoffMax.Milliseconds(),
	}
	conditions, err := model.ParseRetryConditions(p.RetryOn)
	if err != nil || len(conditions) == 0 {
		// Validation rejects unknown names, so only a policy stored by an older
		// version gets here. Agents then read the original names.
		return info
	}
	info.RetryOn = nil
	for _, condition := range conditions {
		protoCondition, legacyName := retryConditionToProto(condition)
		info.RetryConditions = append(info.RetryConditions, protoCondition)
		info.RetryOn = append(info.RetryOn, legacyName)
	}
	return info
}

// retryConditionToProto returns the protocol value of a condition and the name
// understood by agents that do not know the enum.
func retryConditionToProto(c model.RetryCondition) (omnimeshv1.RetryCondition, string) {
	switch c {
	case model.RetryOnConnectionFailure:
		return omnimeshv1.RetryCondition_RETRY_CONDITION_CONNECTION_FAILURE, "connect-failure"
	case model.RetryOn5xx:
		return omnimeshv1.RetryCondition_RETRY_CONDITION_HTTP_5XX, "5xx"
	default:
		return omnimeshv1.RetryCondition_RETRY_CONDITION_UNSPECIFIED, string(c)
	}
}

func circuitBreakerPolicyToProto(p *model.CircuitBreakerPolicy) *omnimeshv1.CircuitBreakerPolicyInfo {
	if p == nil {
		return nil
	}
	return &omnimeshv1.CircuitBreakerPolicyInfo{
		FailureThreshold: int32(p.FailureThreshold),
		FailureWindowMs:  p.FailureWindow.Milliseconds(),
		HalfOpenAfterMs:  p.HalfOpenAfter.Milliseconds(),
	}
}

func rateLimitPolicyToProto(p *model.RateLimitPolicy) *omnimeshv1.RateLimitPolicyInfo {
	if p == nil {
		return nil
	}
	action := omnimeshv1.RateLimitAction_RATE_LIMIT_ACTION_REJECT
	if p.LimitExceededAction == model.RateLimitActionQueue {
		action = omnimeshv1.RateLimitAction_RATE_LIMIT_ACTION_QUEUE
	}
	return &omnimeshv1.RateLimitPolicyInfo{
		RequestsPerSecond:     int32(p.RequestsPerSecond),
		BurstSize:             int32(p.BurstSize),
		MaxConcurrentRequests: int32(p.MaxConcurrentRequests),
		LimitExceededAction:   action,
	}
}

func loadBalancerPolicyToProto(p *model.LoadBalancerPolicy) *omnimeshv1.LoadBalancerPolicyInfo {
	if p == nil {
		return nil
	}
	var algo omnimeshv1.LoadBalancerAlgorithm
	switch p.Algorithm {
	case model.LoadBalancerLeastConnections:
		algo = omnimeshv1.LoadBalancerAlgorithm_LOAD_BALANCER_ALGORITHM_LEAST_CONNECTIONS
	case model.LoadBalancerRandom:
		algo = omnimeshv1.LoadBalancerAlgorithm_LOAD_BALANCER_ALGORITHM_RANDOM
	default:
		algo = omnimeshv1.LoadBalancerAlgorithm_LOAD_BALANCER_ALGORITHM_WEIGHTED_ROUND_ROBIN
	}
	return &omnimeshv1.LoadBalancerPolicyInfo{Algorithm: algo}
}

func outlierDetectionPolicyToProto(p *model.OutlierDetectionPolicy) *omnimeshv1.OutlierDetectionPolicyInfo {
	if p == nil {
		return nil
	}
	return &omnimeshv1.OutlierDetectionPolicyInfo{
		ErrorRateThreshold: p.ErrorRateThreshold,
		MinReportingAgents: int32(p.MinReportingAgents),
		EjectionDurationMs: p.EjectionDuration.Milliseconds(),
		MaxEjectionPercent: p.MaxEjectionPercent,
	}
}

func trafficRoutesToProto(routes []model.TrafficRoute) []*omnimeshv1.TrafficRouteInfo {
	if len(routes) == 0 {
		return nil
	}
	out := make([]*omnimeshv1.TrafficRouteInfo, 0, len(routes))
	for _, r := range routes {
		out = append(out, &omnimeshv1.TrafficRouteInfo{
			Destination: &omnimeshv1.TrafficRouteDestinationInfo{
				Target: r.Destination.Target,
				Labels: r.Destination.Labels,
			},
			Weight: int32(r.Weight),
		})
	}
	return out
}

// durationFromMs converts a millisecond int64 (as stored in proto) back to time.Duration.
// Kept here for use in any future proto→model conversion.
func durationFromMs(ms int64) time.Duration {
	return time.Duration(ms) * time.Millisecond
}

// endpointHealthToProto converts a domain EndpointHealth to its proto representation.
// Field names are aligned with HealthReport (the agent→CP direction).
func endpointHealthToProto(h model.EndpointHealth) *omnimeshv1.EndpointHealthInfo {
	return &omnimeshv1.EndpointHealthInfo{
		Namespace:   h.ServiceID.Namespace,
		ServiceName: h.ServiceID.Name,
		RouteName:   h.RouteName,
		Status:      healthStatusToProto(h.Status),
		ProbeType:   h.ProbeType.String(),
		NodeId:      h.NodeID,
	}
}

func authzPolicyToAgentProto(policy model.AuthorizationPolicy) *omnimeshv1.AuthzPolicyInfo {
	policy.NormalizeDryRun()
	info := &omnimeshv1.AuthzPolicyInfo{
		Namespace:   policy.Namespace,
		Name:        policy.Name,
		Action:      policy.Action.String(),
		DryRun:      policy.DryRun,
		Source:      selectorToAgentProto(policy.Source),
		Destination: selectorToAgentProto(policy.Destination),
	}

	if len(policy.DestinationPorts) > 0 {
		info.DestinationPorts = make([]int32, len(policy.DestinationPorts))
		for i, port := range policy.DestinationPorts {
			info.DestinationPorts[i] = int32(port)
		}
	}

	if len(policy.Rules) > 0 {
		info.Rules = make([]*omnimeshv1.AuthzRuleInfo, 0, len(policy.Rules))
		for _, rule := range policy.Rules {
			ruleProto := &omnimeshv1.AuthzRuleInfo{}
			if rule.HTTP != nil {
				ruleProto.Http = &omnimeshv1.HttpAuthzRuleInfo{
					Methods:      append([]string(nil), rule.HTTP.Methods...),
					PathPrefixes: append([]string(nil), rule.HTTP.PathPrefixes...),
					PathExact:    append([]string(nil), rule.HTTP.PathExact...),
					Headers:      cloneLabels(rule.HTTP.Headers),
				}
			}
			if rule.GRPC != nil {
				ruleProto.Grpc = &omnimeshv1.GrpcAuthzRuleInfo{
					Services: append([]string(nil), rule.GRPC.Services...),
					Methods:  append([]string(nil), rule.GRPC.Methods...),
				}
			}
			info.Rules = append(info.Rules, ruleProto)
		}
	}

	if policy.ValidFrom != nil {
		info.ValidFrom = policy.ValidFrom.UTC().Format(time.RFC3339Nano)
	}
	if policy.ValidUntil != nil {
		info.ValidUntil = policy.ValidUntil.UTC().Format(time.RFC3339Nano)
	}

	return info
}

func selectorToAgentProto(sel model.PolicySelector) *omnimeshv1.SelectorInfo {
	return &omnimeshv1.SelectorInfo{
		Namespace:   sel.Namespace,
		Name:        sel.Name,
		Labels:      cloneLabels(sel.Labels),
		SpiffeId:    sel.SpiffeID,
		TrustDomain: sel.TrustDomain,
	}
}

func cloneLabels(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func healthStatusToProto(s model.EndpointHealthStatus) omnimeshv1.EndpointHealthStatus {
	switch s {
	case model.EndpointHealthHealthy:
		return omnimeshv1.EndpointHealthStatus_ENDPOINT_HEALTH_STATUS_HEALTHY
	case model.EndpointHealthUnhealthy:
		return omnimeshv1.EndpointHealthStatus_ENDPOINT_HEALTH_STATUS_UNHEALTHY
	case model.EndpointHealthDraining:
		return omnimeshv1.EndpointHealthStatus_ENDPOINT_HEALTH_STATUS_DRAINING
	default:
		return omnimeshv1.EndpointHealthStatus_ENDPOINT_HEALTH_STATUS_UNSPECIFIED
	}
}

func namespaceToAgentProto(ns model.Namespace) *omnimeshv1.NamespaceInfo {
	info := &omnimeshv1.NamespaceInfo{
		Name:      ns.Name,
		Isolation: ns.Isolation.String(),
		Labels:    ns.Labels,
	}
	if ns.CIDR.IsValid() {
		info.Cidr = ns.CIDR.String()
	}
	for _, sub := range ns.AllSubnets() {
		if sub.IsValid() {
			info.Subnets = append(info.Subnets, sub.String())
		}
	}
	if len(info.Subnets) == 0 && info.Cidr != "" {
		info.Subnets = []string{info.Cidr}
	}
	return info
}

// BroadcastUpdate pushes a differential scope update to all active agents.
func (s *AgentServer) BroadcastUpdate(ctx context.Context, update model.ScopeUpdate) error {
	updateType := scopeUpdateTypeString(update.Type)
	ctx, span := s.tracer.StartSpan(ctx, "AgentService.BroadcastUpdate", map[string]string{
		"omnimesh.update.type": updateType,
	})
	defer span.End()

	s.mu.RLock()
	streams := make(map[string]omnimeshv1.AgentService_AgentStreamServer, len(s.activeStreams))
	for nodeID, stream := range s.activeStreams {
		streams[nodeID] = stream
	}
	s.mu.RUnlock()

	protoUpdate := scopeUpdateToProto(update)
	s.setServiceSPIFFEIDs(protoUpdate.Services)

	var (
		errs []error
		mu   sync.Mutex
		wg   sync.WaitGroup
	)

	for nodeID, stream := range streams {
		wg.Add(1)
		go func(nID string, st omnimeshv1.AgentService_AgentStreamServer) {
			defer wg.Done()
			if err := st.Send(&omnimeshv1.AgentStreamResponse{
				Payload: &omnimeshv1.AgentStreamResponse_ScopeUpdate{ScopeUpdate: protoUpdate},
			}); err != nil {
				mu.Lock()
				errs = append(errs, fmt.Errorf("node %s: %w", nID, err))
				mu.Unlock()
				return
			}
			s.metrics.IncrCounter(ctx, model.MetricCPScopeUpdatesTotal, map[string]string{
				"node_id":     nID,
				"update_type": updateType,
			})
		}(nodeID, stream)
	}

	wg.Wait()

	if len(errs) > 0 {
		err := fmt.Errorf("broadcast scope update: %w", errors.Join(errs...))
		span.SetError(err)
		return err
	}

	return nil
}

func (s *AgentServer) countPlatformLocked(platform string) int {
	count := 0
	for _, p := range s.activeNodePlatforms {
		if p == platform {
			count++
		}
	}
	return count
}

func scopeUpdateTypeString(t model.ScopeUpdateType) string {
	switch t {
	case model.ScopeUpdateModify:
		return "modify"
	case model.ScopeUpdateRemove:
		return "remove"
	default:
		return "add"
	}
}

// Compile-time interface checks.
var _ outbound.ScopeDistributor = (*AgentServer)(nil)
