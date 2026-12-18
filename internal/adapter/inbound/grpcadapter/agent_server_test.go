// SPDX-License-Identifier: GPL-3.0-or-later

package grpcadapter

import (
	"net/netip"
	"testing"
	"time"

	omnimeshv1 "github.com/esachser/omnimeshcontrol/api/gen/omnimesh/v1"
	"github.com/esachser/omnimeshcontrol/internal/application/mapper"
	"github.com/esachser/omnimeshcontrol/internal/domain/model"
)

func TestScopeToProto_IncludesTrafficPolicies(t *testing.T) {
	policy := model.TrafficPolicy{
		Name:          "api-policy",
		Namespace:     "default",
		TargetService: model.ServiceID{Namespace: "default", Name: "api"},
		Retry: &model.RetryPolicy{
			MaxRetries:  2,
			RetryOn:     []string{"5xx"},
			BackoffBase: 100 * time.Millisecond,
			BackoffMax:  1 * time.Second,
		},
	}

	scope := &model.AgentScope{TrafficPolicies: []model.TrafficPolicy{policy}}
	snapshot := scopeToProto(scope)

	if len(snapshot.TrafficPolicies) != 1 {
		t.Fatalf("expected 1 traffic policy, got %d", len(snapshot.TrafficPolicies))
	}

	info := snapshot.TrafficPolicies[0]

	if info.Name != policy.Name {
		t.Errorf("Name = %q, want %q", info.Name, policy.Name)
	}
	if info.Namespace != policy.Namespace {
		t.Errorf("Namespace = %q, want %q", info.Namespace, policy.Namespace)
	}
	if info.TargetServiceNamespace != policy.TargetService.Namespace {
		t.Errorf("TargetServiceNamespace = %q, want %q", info.TargetServiceNamespace, policy.TargetService.Namespace)
	}
	if info.TargetServiceName != policy.TargetService.Name {
		t.Errorf("TargetServiceName = %q, want %q", info.TargetServiceName, policy.TargetService.Name)
	}

	// Retry sub-message
	if info.Retry == nil {
		t.Fatal("Retry is nil, want non-nil")
	}
	if info.Retry.MaxRetries != int32(policy.Retry.MaxRetries) {
		t.Errorf("Retry.MaxRetries = %d, want %d", info.Retry.MaxRetries, policy.Retry.MaxRetries)
	}
	if len(info.Retry.RetryOn) != 1 || info.Retry.RetryOn[0] != "5xx" {
		t.Errorf("Retry.RetryOn = %v, want [5xx]", info.Retry.RetryOn)
	}
	if info.Retry.BackoffBaseMs != policy.Retry.BackoffBase.Milliseconds() {
		t.Errorf("Retry.BackoffBaseMs = %d, want %d", info.Retry.BackoffBaseMs, policy.Retry.BackoffBase.Milliseconds())
	}
	if info.Retry.BackoffMaxMs != policy.Retry.BackoffMax.Milliseconds() {
		t.Errorf("Retry.BackoffMaxMs = %d, want %d", info.Retry.BackoffMaxMs, policy.Retry.BackoffMax.Milliseconds())
	}

	// Optional sub-messages not set on the policy should be nil.
	if info.CircuitBreaker != nil {
		t.Errorf("CircuitBreaker should be nil, got %+v", info.CircuitBreaker)
	}
	if info.RateLimiter != nil {
		t.Errorf("RateLimiter should be nil, got %+v", info.RateLimiter)
	}
	if info.LoadBalancer != nil {
		t.Errorf("LoadBalancer should be nil, got %+v", info.LoadBalancer)
	}
	if info.OutlierDetection != nil {
		t.Errorf("OutlierDetection should be nil, got %+v", info.OutlierDetection)
	}
}

func TestScopeUpdateToProto_IncludesTrafficPolicies(t *testing.T) {
	policy := model.TrafficPolicy{
		Name:          "api-policy",
		Namespace:     "default",
		TargetService: model.ServiceID{Namespace: "default", Name: "api"},
		CircuitBreaker: &model.CircuitBreakerPolicy{
			FailureThreshold: 5,
			FailureWindow:    30 * time.Second,
			HalfOpenAfter:    10 * time.Second,
		},
	}

	update := model.ScopeUpdate{
		Type:            model.ScopeUpdateModify,
		TrafficPolicies: []model.TrafficPolicy{policy},
	}

	protoUpdate := scopeUpdateToProto(update)
	if len(protoUpdate.TrafficPolicies) != 1 {
		t.Fatalf("expected 1 traffic policy, got %d", len(protoUpdate.TrafficPolicies))
	}

	cb := protoUpdate.TrafficPolicies[0].CircuitBreaker
	if cb == nil {
		t.Fatal("CircuitBreaker is nil, want non-nil")
	}
	if cb.FailureThreshold != int32(policy.CircuitBreaker.FailureThreshold) {
		t.Errorf("FailureThreshold = %d, want %d", cb.FailureThreshold, policy.CircuitBreaker.FailureThreshold)
	}
	if cb.FailureWindowMs != policy.CircuitBreaker.FailureWindow.Milliseconds() {
		t.Errorf("FailureWindowMs = %d, want %d", cb.FailureWindowMs, policy.CircuitBreaker.FailureWindow.Milliseconds())
	}
	if cb.HalfOpenAfterMs != policy.CircuitBreaker.HalfOpenAfter.Milliseconds() {
		t.Errorf("HalfOpenAfterMs = %d, want %d", cb.HalfOpenAfterMs, policy.CircuitBreaker.HalfOpenAfter.Milliseconds())
	}
}

func TestTrafficRoutesToProto(t *testing.T) {
	routes := []model.TrafficRoute{
		{
			Destination: model.TrafficRouteDestination{
				Target: "us-east",
				Labels: map[string]string{"env": "prod"},
			},
			Weight: 80,
		},
		{
			Destination: model.TrafficRouteDestination{
				Target: "us-west",
				Labels: map[string]string{"env": "canary"},
			},
			Weight: 20,
		},
	}

	out := trafficRoutesToProto(routes)
	if len(out) != 2 {
		t.Fatalf("expected 2 routes, got %d", len(out))
	}

	assertRoute := func(idx int, r *omnimeshv1.TrafficRouteInfo, src model.TrafficRoute) {
		t.Helper()
		if r.Weight != int32(src.Weight) {
			t.Errorf("route[%d].Weight = %d, want %d", idx, r.Weight, src.Weight)
		}
		if r.Destination == nil {
			t.Fatalf("route[%d].Destination is nil", idx)
		}
		if r.Destination.Target != src.Destination.Target {
			t.Errorf("route[%d].Destination.Target = %q, want %q", idx, r.Destination.Target, src.Destination.Target)
		}
		for k, v := range src.Destination.Labels {
			if r.Destination.Labels[k] != v {
				t.Errorf("route[%d].Labels[%q] = %q, want %q", idx, k, r.Destination.Labels[k], v)
			}
		}
	}

	assertRoute(0, out[0], routes[0])
	assertRoute(1, out[1], routes[1])
}

func TestRateLimitPolicyToProto(t *testing.T) {
	p := &model.RateLimitPolicy{
		RequestsPerSecond:     500,
		BurstSize:             50,
		MaxConcurrentRequests: 100,
		LimitExceededAction:   model.RateLimitActionQueue,
	}

	info := rateLimitPolicyToProto(p)
	if info == nil {
		t.Fatal("expected non-nil proto, got nil")
	}
	if info.RequestsPerSecond != 500 {
		t.Errorf("RequestsPerSecond = %d, want 500", info.RequestsPerSecond)
	}
	if info.LimitExceededAction != omnimeshv1.RateLimitAction_RATE_LIMIT_ACTION_QUEUE {
		t.Errorf("LimitExceededAction = %v, want QUEUE", info.LimitExceededAction)
	}

	// nil input → nil output
	if rateLimitPolicyToProto(nil) != nil {
		t.Error("expected nil for nil input")
	}
}

func TestLoadBalancerPolicyToProto(t *testing.T) {
	cases := []struct {
		algo     model.LoadBalancerAlgorithm
		expected omnimeshv1.LoadBalancerAlgorithm
	}{
		{model.LoadBalancerWeightedRoundRobin, omnimeshv1.LoadBalancerAlgorithm_LOAD_BALANCER_ALGORITHM_WEIGHTED_ROUND_ROBIN},
		{model.LoadBalancerLeastConnections, omnimeshv1.LoadBalancerAlgorithm_LOAD_BALANCER_ALGORITHM_LEAST_CONNECTIONS},
		{model.LoadBalancerRandom, omnimeshv1.LoadBalancerAlgorithm_LOAD_BALANCER_ALGORITHM_RANDOM},
	}

	for _, tc := range cases {
		info := loadBalancerPolicyToProto(&model.LoadBalancerPolicy{Algorithm: tc.algo})
		if info == nil {
			t.Fatalf("expected non-nil proto for algo %v", tc.algo)
		}
		if info.Algorithm != tc.expected {
			t.Errorf("Algorithm = %v, want %v", info.Algorithm, tc.expected)
		}
	}

	// nil input → nil output
	if loadBalancerPolicyToProto(nil) != nil {
		t.Error("expected nil for nil input")
	}
}

func TestScopeToProto_IncludesServiceSelectors(t *testing.T) {
	svc := model.Service{
		ID:        model.ServiceID{Namespace: "default", Name: "api"},
		Protocol:  model.ServiceProtocolHTTP,
		Port:      8080,
		Selectors: []string{"windows:process-name:api.exe", "unix:uid:1000"},
	}

	scope := &model.AgentScope{Services: []model.Service{svc}}
	snapshot := scopeToProto(scope)

	if len(snapshot.Services) != 1 {
		t.Fatalf("expected 1 service, got %d", len(snapshot.Services))
	}

	info := snapshot.Services[0]
	if info.Name != "api" || info.Namespace != "default" {
		t.Errorf("service identity = %s/%s, want default/api", info.Namespace, info.Name)
	}
	if len(info.SelectorSets) != 1 || len(info.SelectorSets[0].Selectors) != 2 || info.SelectorSets[0].Selectors[0] != "windows:process-name:api.exe" || info.SelectorSets[0].Selectors[1] != "unix:uid:1000" {
		t.Errorf("service selector_sets = %v, want 1 set matching %v", info.SelectorSets, svc.Selectors)
	}
}

func TestScopeToProto_IncludesServiceSelectorSets(t *testing.T) {
	svc := model.Service{
		ID:       model.ServiceID{Namespace: "prod", Name: "orders"},
		Protocol: model.ServiceProtocolGRPC,
		Port:     50051,
		SelectorSets: [][]string{
			{"windows:user_sid:S-1-5-21-1001", "windows:sha256:deadbeef"},
			{"unix:user:orders", "unix:pid:4321"},
		},
	}

	snapshot := scopeToProto(&model.AgentScope{Services: []model.Service{svc}})
	if len(snapshot.Services) != 1 {
		t.Fatalf("expected 1 service, got %d", len(snapshot.Services))
	}

	info := snapshot.Services[0]
	if len(info.SelectorSets) != 2 {
		t.Fatalf("expected 2 selector sets, got %d", len(info.SelectorSets))
	}
	if info.SelectorSets[0].Selectors[0] != "windows:user_sid:S-1-5-21-1001" || info.SelectorSets[0].Selectors[1] != "windows:sha256:deadbeef" {
		t.Errorf("selector_sets[0] = %v, want Windows set", info.SelectorSets[0].Selectors)
	}
	if info.SelectorSets[1].Selectors[0] != "unix:user:orders" || info.SelectorSets[1].Selectors[1] != "unix:pid:4321" {
		t.Errorf("selector_sets[1] = %v, want Linux set", info.SelectorSets[1].Selectors)
	}
}

func TestScopeUpdateToProto_IncludesServiceSelectors(t *testing.T) {
	svc := model.Service{
		ID:        model.ServiceID{Namespace: "prod", Name: "payment"},
		Protocol:  model.ServiceProtocolGRPC,
		Port:      9000,
		Selectors: []string{"windows:path:C:\\apps\\payment.exe"},
	}

	update := model.ScopeUpdate{
		Type:     model.ScopeUpdateModify,
		Services: []model.Service{svc},
	}

	protoUpdate := scopeUpdateToProto(update)
	if len(protoUpdate.Services) != 1 {
		t.Fatalf("expected 1 service in update, got %d", len(protoUpdate.Services))
	}

	info := protoUpdate.Services[0]
	if len(info.SelectorSets) != 1 || len(info.SelectorSets[0].Selectors) != 1 || info.SelectorSets[0].Selectors[0] != "windows:path:C:\\apps\\payment.exe" {
		t.Errorf("update service selector_sets = %v, want 1 set matching %v", info.SelectorSets, svc.Selectors)
	}
}

func TestScopeToProto_IncludesNamespacesAndSubnets(t *testing.T) {
	ns := model.Namespace{
		Name:      "prod",
		Isolation: model.NamespaceIsolationStrict,
		Labels:    map[string]string{"env": "production"},
		CIDR:      netip.MustParsePrefix("100.64.10.0/24"),
		Subnets: []netip.Prefix{
			netip.MustParsePrefix("100.64.10.0/24"),
			netip.MustParsePrefix("100.64.20.0/24"),
		},
	}

	scope := &model.AgentScope{
		Namespaces: []model.Namespace{ns},
	}

	snapshot := scopeToProto(scope)
	if len(snapshot.Namespaces) != 1 {
		t.Fatalf("expected 1 namespace, got %d", len(snapshot.Namespaces))
	}

	info := snapshot.Namespaces[0]
	if info.Name != "prod" {
		t.Errorf("Namespace.Name = %q, want prod", info.Name)
	}
	if info.Cidr != "100.64.10.0/24" {
		t.Errorf("Namespace.Cidr = %q, want 100.64.10.0/24", info.Cidr)
	}
	if info.Isolation != "strict" {
		t.Errorf("Namespace.Isolation = %q, want strict", info.Isolation)
	}
	if len(info.Subnets) != 2 {
		t.Fatalf("expected 2 subnets, got %d", len(info.Subnets))
	}
	if info.Subnets[0] != "100.64.10.0/24" || info.Subnets[1] != "100.64.20.0/24" {
		t.Errorf("Namespace.Subnets = %v, want [100.64.10.0/24, 100.64.20.0/24]", info.Subnets)
	}
	if info.Labels["env"] != "production" {
		t.Errorf("Namespace.Labels[env] = %q, want production", info.Labels["env"])
	}
}

func TestScopeUpdateToProto_IncludesNamespacesAndSubnets(t *testing.T) {
	ns := model.Namespace{
		Name:      "dev",
		Isolation: model.NamespaceIsolationOpen,
		CIDR:      netip.MustParsePrefix("100.64.30.0/24"),
	}

	update := model.ScopeUpdate{
		Type:       model.ScopeUpdateAdd,
		Namespaces: []model.Namespace{ns},
	}

	protoUpdate := scopeUpdateToProto(update)
	if len(protoUpdate.Namespaces) != 1 {
		t.Fatalf("expected 1 namespace in update, got %d", len(protoUpdate.Namespaces))
	}

	info := protoUpdate.Namespaces[0]
	if info.Name != "dev" {
		t.Errorf("Namespace.Name = %q, want dev", info.Name)
	}
	if info.Cidr != "100.64.30.0/24" {
		t.Errorf("Namespace.Cidr = %q, want 100.64.30.0/24", info.Cidr)
	}
	if info.Isolation != "open" {
		t.Errorf("Namespace.Isolation = %q, want open", info.Isolation)
	}
	if len(info.Subnets) != 1 || info.Subnets[0] != "100.64.30.0/24" {
		t.Errorf("Namespace.Subnets = %v, want [100.64.30.0/24]", info.Subnets)
	}
}

func TestScopeToProto_IncludesRouteNodeEndpointInfo(t *testing.T) {
	route := model.TargetRoute{
		Name:          "svc-instance-1",
		Namespace:     "prod",
		TargetService: "orders",
		NodeID:        "node-1",
		Address:       "10.0.0.1:15008",
		Target:        "cluster-a",
		TargetAddress: "198.51.100.1:15008",
		Labels:        map[string]string{"version": "v1"},
	}

	scope := &model.AgentScope{
		Routes: []model.TargetRoute{route},
	}

	snapshot := scopeToProto(scope)
	if len(snapshot.Routes) != 1 {
		t.Fatalf("expected 1 route, got %d", len(snapshot.Routes))
	}

	ri := snapshot.Routes[0]
	if ri.Namespace != "prod" || ri.ServiceName != "orders" {
		t.Errorf("RouteInfo = %s/%s, want prod/orders", ri.Namespace, ri.ServiceName)
	}
	if len(ri.TargetNodes) != 1 {
		t.Fatalf("expected 1 target node, got %d", len(ri.TargetNodes))
	}

	ep := ri.TargetNodes[0]
	if ep.Id != "svc-instance-1" {
		t.Errorf("NodeEndpointInfo.Id = %q, want svc-instance-1", ep.Id)
	}
	if ep.RouteName != "svc-instance-1" {
		t.Errorf("NodeEndpointInfo.RouteName = %q, want svc-instance-1", ep.RouteName)
	}
	if ep.NodeId != "node-1" {
		t.Errorf("NodeEndpointInfo.NodeId = %q, want node-1", ep.NodeId)
	}
	if ep.Addr != "10.0.0.1:15008" {
		t.Errorf("NodeEndpointInfo.Addr = %q, want 10.0.0.1:15008", ep.Addr)
	}
	if ep.Target != "cluster-a" {
		t.Errorf("NodeEndpointInfo.Target = %q, want cluster-a", ep.Target)
	}
	if ep.TargetAddress != "198.51.100.1:15008" {
		t.Errorf("NodeEndpointInfo.TargetAddress = %q, want 198.51.100.1:15008", ep.TargetAddress)
	}
	if ep.Labels["version"] != "v1" {
		t.Errorf("NodeEndpointInfo.Labels[version] = %q, want v1", ep.Labels["version"])
	}
}

func TestScopeUpdateToProto_IncludesRouteNodeEndpointInfo(t *testing.T) {
	route := model.TargetRoute{
		Name:          "svc-instance-2",
		Namespace:     "prod",
		TargetService: "orders",
		NodeID:        "node-2",
		Address:       "10.0.0.2:15008",
		Target:        "cluster-b",
		TargetAddress: "198.51.100.2:15008",
		Labels:        map[string]string{"version": "v2"},
	}

	update := model.ScopeUpdate{
		Type:   model.ScopeUpdateAdd,
		Routes: []model.TargetRoute{route},
	}

	protoUpdate := scopeUpdateToProto(update)
	if len(protoUpdate.Routes) != 1 {
		t.Fatalf("expected 1 route in update, got %d", len(protoUpdate.Routes))
	}

	ri := protoUpdate.Routes[0]
	if len(ri.TargetNodes) != 1 {
		t.Fatalf("expected 1 target node, got %d", len(ri.TargetNodes))
	}

	ep := ri.TargetNodes[0]
	if ep.Id != "svc-instance-2" {
		t.Errorf("NodeEndpointInfo.Id = %q, want svc-instance-2", ep.Id)
	}
	if ep.RouteName != "svc-instance-2" {
		t.Errorf("NodeEndpointInfo.RouteName = %q, want svc-instance-2", ep.RouteName)
	}
	if ep.NodeId != "node-2" {
		t.Errorf("NodeEndpointInfo.NodeId = %q, want node-2", ep.NodeId)
	}
	if ep.Addr != "10.0.0.2:15008" {
		t.Errorf("NodeEndpointInfo.Addr = %q, want 10.0.0.2:15008", ep.Addr)
	}
	if ep.Target != "cluster-b" {
		t.Errorf("NodeEndpointInfo.Target = %q, want cluster-b", ep.Target)
	}
	if ep.TargetAddress != "198.51.100.2:15008" {
		t.Errorf("NodeEndpointInfo.TargetAddress = %q, want 198.51.100.2:15008", ep.TargetAddress)
	}
	if ep.Labels["version"] != "v2" {
		t.Errorf("NodeEndpointInfo.Labels[version] = %q, want v2", ep.Labels["version"])
	}
}

func TestServiceToAgentProto_NormalizesProtocol(t *testing.T) {
	tests := []struct {
		name     string
		protocol model.ServiceProtocol
		want     string
	}{
		{name: "auto", protocol: model.ServiceProtocolAuto, want: "auto"},
		{name: "tcp", protocol: model.ServiceProtocolTCP, want: "tcp"},
		{name: "http", protocol: model.ServiceProtocolHTTP, want: "http"},
		{name: "http1", protocol: model.ServiceProtocolHTTP1, want: "http1"},
		{name: "http2", protocol: model.ServiceProtocolHTTP2, want: "http2"},
		{name: "grpc", protocol: model.ServiceProtocolGRPC, want: "http2"},
		{name: "unknown", protocol: model.ServiceProtocol(99), want: "auto"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			svc := model.Service{
				ID:       model.ServiceID{Namespace: "prod", Name: "svc"},
				Protocol: tc.protocol,
				Port:     8080,
			}

			snapshot := scopeToProto(&model.AgentScope{Services: []model.Service{svc}})
			if len(snapshot.Services) != 1 {
				t.Fatalf("expected 1 service in snapshot, got %d", len(snapshot.Services))
			}
			if got := snapshot.Services[0].Protocol; got != tc.want {
				t.Errorf("snapshot ServiceInfo.Protocol = %q, want %q", got, tc.want)
			}

			update := scopeUpdateToProto(model.ScopeUpdate{
				Type:     model.ScopeUpdateAdd,
				Services: []model.Service{svc},
			})
			if len(update.Services) != 1 {
				t.Fatalf("expected 1 service in update, got %d", len(update.Services))
			}
			if got := update.Services[0].Protocol; got != tc.want {
				t.Errorf("update ServiceInfo.Protocol = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestServiceToAgentProto_FromResourceSpecProtocols(t *testing.T) {
	tests := []struct {
		rawProtocol string
		wantAgent   string
	}{
		{rawProtocol: "", wantAgent: "auto"},
		{rawProtocol: "auto", wantAgent: "auto"},
		{rawProtocol: "  AUTO  ", wantAgent: "auto"},
		{rawProtocol: "tcp", wantAgent: "tcp"},
		{rawProtocol: "TCP", wantAgent: "tcp"},
		{rawProtocol: "http", wantAgent: "http"},
		{rawProtocol: "HTTP", wantAgent: "http"},
		{rawProtocol: "http1", wantAgent: "http1"},
		{rawProtocol: "http/1.0", wantAgent: "http1"},
		{rawProtocol: "http/1.1", wantAgent: "http1"},
		{rawProtocol: "http1.1", wantAgent: "http1"},
		{rawProtocol: "http2", wantAgent: "http2"},
		{rawProtocol: "http/2", wantAgent: "http2"},
		{rawProtocol: "h2c", wantAgent: "http2"},
		{rawProtocol: "grpc", wantAgent: "http2"},
		{rawProtocol: "gRPC", wantAgent: "http2"},
		{rawProtocol: "grpc-web", wantAgent: "http2"},
		{rawProtocol: "custom", wantAgent: "auto"},
	}

	for _, tc := range tests {
		t.Run(tc.rawProtocol, func(t *testing.T) {
			res := &model.Resource{
				Kind: "Service",
				Metadata: model.ResourceMetadata{
					Name:      "orders",
					Namespace: "prod",
				},
				Spec: []byte(`{"protocol":"` + tc.rawProtocol + `","port":8080}`),
			}
			svc, err := mapper.ResourceToService(res)
			if err != nil {
				t.Fatalf("ResourceToService() error = %v", err)
			}

			snapshot := scopeToProto(&model.AgentScope{Services: []model.Service{*svc}})
			if got := snapshot.Services[0].Protocol; got != tc.wantAgent {
				t.Errorf("ServiceInfo.Protocol for %q = %q, want %q", tc.rawProtocol, got, tc.wantAgent)
			}
		})
	}
}

func TestScopeToProto_IncludesFullAuthzPolicies(t *testing.T) {
	validFrom := time.Date(2026, 3, 4, 16, 0, 0, 0, time.UTC)
	validUntil := time.Date(2026, 3, 4, 18, 0, 0, 0, time.UTC)

	policy := model.AuthorizationPolicy{
		Name:      "order-to-payment",
		Namespace: "production",
		Action:    model.PolicyActionDryRun,
		Source: model.PolicySelector{
			Namespace:   "production",
			Name:        "order-service",
			Labels:      map[string]string{"version": "v1"},
			SpiffeID:    "spiffe://omnimesh.local/ns/production/sa/order-service",
			TrustDomain: "omnimesh.local",
		},
		Destination: model.PolicySelector{
			Namespace:   "production",
			Name:        "payment-service",
			Labels:      map[string]string{"pci": "true"},
			SpiffeID:    "spiffe://omnimesh.local/ns/production/sa/payment-service",
			TrustDomain: "omnimesh.local",
		},
		DestinationPorts: []int{8080, 50051},
		Rules: []model.AuthzRule{
			{
				HTTP: &model.HTTPAuthzRule{
					Methods:      []string{"POST"},
					PathPrefixes: []string{"/api/v1/charge"},
					PathExact:    []string{"/healthz"},
					Headers:      map[string]string{"x-api-version": "v1"},
				},
			},
			{
				GRPC: &model.GRPCAuthzRule{
					Services: []string{"payment.v1.PaymentService"},
					Methods:  []string{"Charge"},
				},
			},
		},
		ValidFrom:  &validFrom,
		ValidUntil: &validUntil,
	}

	assertProto := func(t *testing.T, info *omnimeshv1.AuthzPolicyInfo) {
		t.Helper()
		if info.Name != "order-to-payment" || info.Namespace != "production" || info.Action != "DENY" || !info.DryRun {
			t.Fatalf("unexpected header fields: %+v", info)
		}
		if info.Source.SpiffeId != policy.Source.SpiffeID || info.Source.TrustDomain != "omnimesh.local" || info.Source.Labels["version"] != "v1" {
			t.Errorf("unexpected source selector: %+v", info.Source)
		}
		if info.Destination.SpiffeId != policy.Destination.SpiffeID || info.Destination.TrustDomain != "omnimesh.local" || info.Destination.Labels["pci"] != "true" {
			t.Errorf("unexpected destination selector: %+v", info.Destination)
		}
		if len(info.DestinationPorts) != 2 || info.DestinationPorts[0] != 8080 || info.DestinationPorts[1] != 50051 {
			t.Errorf("DestinationPorts = %v, want [8080 50051]", info.DestinationPorts)
		}
		if len(info.Rules) != 2 {
			t.Fatalf("expected 2 rules, got %d", len(info.Rules))
		}
		if info.Rules[0].Http == nil || info.Rules[0].Http.Methods[0] != "POST" || info.Rules[0].Http.PathPrefixes[0] != "/api/v1/charge" || info.Rules[0].Http.PathExact[0] != "/healthz" || info.Rules[0].Http.Headers["x-api-version"] != "v1" {
			t.Errorf("unexpected HTTP rule: %+v", info.Rules[0].Http)
		}
		if info.Rules[1].Grpc == nil || info.Rules[1].Grpc.Services[0] != "payment.v1.PaymentService" || info.Rules[1].Grpc.Methods[0] != "Charge" {
			t.Errorf("unexpected gRPC rule: %+v", info.Rules[1].Grpc)
		}
		if info.ValidFrom != "2026-03-04T16:00:00Z" || info.ValidUntil != "2026-03-04T18:00:00Z" {
			t.Errorf("temporal bounds = (%q, %q), want (2026-03-04T16:00:00Z, 2026-03-04T18:00:00Z)", info.ValidFrom, info.ValidUntil)
		}
	}

	snapshot := scopeToProto(&model.AgentScope{AuthzPolicies: []model.AuthorizationPolicy{policy}})
	if len(snapshot.AuthzPolicies) != 1 {
		t.Fatalf("expected 1 authz policy in snapshot, got %d", len(snapshot.AuthzPolicies))
	}
	assertProto(t, snapshot.AuthzPolicies[0])

	update := scopeUpdateToProto(model.ScopeUpdate{
		Type:          model.ScopeUpdateModify,
		AuthzPolicies: []model.AuthorizationPolicy{policy},
	})
	if len(update.AuthzPolicies) != 1 {
		t.Fatalf("expected 1 authz policy in update, got %d", len(update.AuthzPolicies))
	}
	assertProto(t, update.AuthzPolicies[0])
}
