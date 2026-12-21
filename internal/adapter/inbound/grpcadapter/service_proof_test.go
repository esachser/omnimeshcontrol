// SPDX-License-Identifier: GPL-3.0-or-later

package grpcadapter

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"slices"
	"testing"

	omnimeshv1 "github.com/esachser/omnimeshcontrol/api/gen/omnimesh/v1"
	"github.com/esachser/omnimeshcontrol/internal/application/apptest"
	"github.com/esachser/omnimeshcontrol/internal/domain/model"
	"github.com/esachser/omnimeshcontrol/internal/port/outbound"
)

// proof is what a fake token states. Signatures and expiry are checked by the real
// verifier, which package spire tests.
type proof struct{ id, audience string }

type fakeProofs map[string]proof

func (f fakeProofs) VerifyServiceProof(_ context.Context, token, audience string) (string, error) {
	p, ok := f[token]
	if !ok {
		return "", errors.New("invalid signature")
	}
	if p.audience != audience {
		return "", errors.New("unexpected audience")
	}
	return p.id, nil
}

const (
	audienceNodeA = "omnimesh:announce:spiffe://omnimesh.local/omnimesh/node/node-a"
	audienceNodeB = "omnimesh:announce:spiffe://omnimesh.local/omnimesh/node/node-b"
)

var proofs = fakeProofs{
	"payments@a": {"spiffe://omnimesh.local/ns/prod/sa/payments", audienceNodeA},
	"payments@b": {"spiffe://omnimesh.local/ns/prod/sa/payments", audienceNodeB},
	"orders@a":   {"spiffe://omnimesh.local/ns/prod/sa/orders", audienceNodeA},
	"dev-pay@a":  {"spiffe://omnimesh.local/ns/dev/sa/payments", audienceNodeA},
}

func announced(name, token string) *omnimeshv1.NodeServiceInfo {
	return &omnimeshv1.NodeServiceInfo{Namespace: "prod", Name: name, Id: name + "-1", IdentityToken: token}
}

type recordingRegistrar struct {
	fakeNodeRegistrar
	added []model.ServiceID
}

func (r *recordingRegistrar) UpdateNodeServices(_ context.Context, _ string, added, _ []model.ServiceID) error {
	r.added = append(r.added, added...)
	return nil
}

func newProofServer(t *testing.T, spire bool, verifier outbound.ServiceProofVerifier) (*AgentServer, *apptest.MockRouteManager, *recordingRegistrar) {
	t.Helper()
	routes, registrar := apptest.NewMockRouteManager(), &recordingRegistrar{}
	srv := NewAgentServer(registrar, nil, emptyScope{}, routes, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if spire {
		ids, err := model.NewNodeIdentity("", "omnimesh.local")
		if err != nil {
			t.Fatal(err)
		}
		srv.RequireNodeIdentity(ids, verifier)
	}
	return srv, routes, registrar
}

func routedServices(t *testing.T, routes *apptest.MockRouteManager, nodeID string) []string {
	t.Helper()
	list, err := routes.ListByNode(context.Background(), nodeID)
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, r := range list {
		names = append(names, r.Namespace+"/"+r.TargetService)
	}
	slices.Sort(names)
	return names
}

// E06-2: only a service proven with its own JWT-SVID, meant for this node, is given a
// route. A refused service does not affect the others.
func TestUpdateNodeServices_OnlyProvenServicesAreRouted(t *testing.T) {
	tests := []struct {
		name     string
		spireOff bool
		verifier outbound.ServiceProofVerifier
		added    []*omnimeshv1.NodeServiceInfo
		want     []string
	}{
		{"valid token", false, proofs, []*omnimeshv1.NodeServiceInfo{announced("payments", "payments@a")}, []string{"prod/payments"}},
		{"no token", false, proofs, []*omnimeshv1.NodeServiceInfo{announced("payments", "")}, []string{}},
		{"token that does not verify", false, proofs, []*omnimeshv1.NodeServiceInfo{announced("payments", "forged")}, []string{}},
		{"token of another service", false, proofs, []*omnimeshv1.NodeServiceInfo{announced("payments", "orders@a")}, []string{}},
		{"token of the same name in another namespace", false, proofs, []*omnimeshv1.NodeServiceInfo{announced("payments", "dev-pay@a")}, []string{}},
		{"token made for another node", false, proofs, []*omnimeshv1.NodeServiceInfo{announced("payments", "payments@b")}, []string{}},
		{"one good and one bad", false, proofs, []*omnimeshv1.NodeServiceInfo{announced("payments", ""), announced("orders", "orders@a")}, []string{"prod/orders"}},
		{"no verifier configured", false, nil, []*omnimeshv1.NodeServiceInfo{announced("payments", "payments@a")}, []string{}},
		{"SPIRE off", true, nil, []*omnimeshv1.NodeServiceInfo{announced("payments", "")}, []string{"prod/payments"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, routes, registrar := newProofServer(t, !tt.spireOff, tt.verifier)
			srv.handleUpdateNodeServices(context.Background(), &omnimeshv1.UpdateNodeServicesRequest{AddedServices: tt.added}, "node-a")
			if got := routedServices(t, routes, "node-a"); !slices.Equal(got, tt.want) {
				t.Errorf("routes = %v, want %v", got, tt.want)
			}
			if len(registrar.added) != len(tt.want) {
				t.Errorf("node services = %v, want %v", registrar.added, tt.want)
			}
		})
	}
}

// A service is removed without a token: the node only gives up its own route.
func TestUpdateNodeServices_RemovalNeedsNoToken(t *testing.T) {
	srv, routes, _ := newProofServer(t, true, proofs)
	srv.handleUpdateNodeServices(context.Background(), &omnimeshv1.UpdateNodeServicesRequest{
		AddedServices: []*omnimeshv1.NodeServiceInfo{announced("payments", "payments@a")},
	}, "node-a")
	srv.handleUpdateNodeServices(context.Background(), &omnimeshv1.UpdateNodeServicesRequest{
		RemovedServices: []*omnimeshv1.NodeServiceInfo{announced("payments", "")},
	}, "node-a")
	if got := routedServices(t, routes, "node-a"); len(got) != 0 {
		t.Errorf("routes = %v, want none", got)
	}
}

// registerStream answers one registration and then ends the stream.
type registerStream struct {
	omnimeshv1.AgentService_AgentStreamServer
	ctx context.Context
	reg *omnimeshv1.RegisterNodeRequest
}

func (s *registerStream) Context() context.Context                   { return s.ctx }
func (s *registerStream) Send(*omnimeshv1.AgentStreamResponse) error { return nil }
func (s *registerStream) Recv() (*omnimeshv1.AgentStreamRequest, error) {
	if s.reg == nil {
		return nil, io.EOF
	}
	msg := &omnimeshv1.AgentStreamRequest{Payload: &omnimeshv1.AgentStreamRequest_RegisterNode{RegisterNode: s.reg}}
	s.reg = nil
	return msg, nil
}

// When a node connects again, routes from its earlier stream stay only if it proves
// their services now. Routes of other nodes are not touched.
func TestAgentStream_RegistrationDropsUnprovenRoutes(t *testing.T) {
	tests := []struct {
		name     string
		spireOff bool
		services []*omnimeshv1.NodeServiceInfo
		want     []string
	}{
		{"both proven again", false, []*omnimeshv1.NodeServiceInfo{announced("payments", "payments@a"), announced("orders", "orders@a")}, []string{"prod/orders", "prod/payments"}},
		{"one no longer proven", false, []*omnimeshv1.NodeServiceInfo{announced("payments", "expired"), announced("orders", "orders@a")}, []string{"prod/orders"}},
		{"none announced yet", false, nil, []string{}},
		{"SPIRE off keeps them", true, nil, []string{"prod/orders", "prod/payments"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, routes, _ := newProofServer(t, !tt.spireOff, proofs)
			for _, node := range []string{"node-a", "node-b"} {
				for _, name := range []string{"payments", "orders"} {
					if err := routes.Apply(context.Background(), &model.TargetRoute{Name: name + "-1", Namespace: "prod", TargetService: name, NodeID: node}); err != nil {
						t.Fatal(err)
					}
				}
			}
			ctx := context.Background()
			if !tt.spireOff {
				ctx = peerContext(t, "spiffe://omnimesh.local/omnimesh/node/node-a")
			}
			if err := srv.AgentStream(&registerStream{ctx: ctx, reg: &omnimeshv1.RegisterNodeRequest{NodeId: "node-a", Services: tt.services}}); err != nil {
				t.Fatalf("AgentStream() error = %v", err)
			}
			if got := routedServices(t, routes, "node-a"); !slices.Equal(got, tt.want) {
				t.Errorf("routes of node-a = %v, want %v", got, tt.want)
			}
			if got := routedServices(t, routes, "node-b"); len(got) != 2 {
				t.Errorf("routes of node-b = %v, want both", got)
			}
		})
	}
}

// failingRoutes cannot delete, as when etcd is unavailable.
type failingRoutes struct{ *apptest.MockRouteManager }

func (failingRoutes) Delete(context.Context, string, string, string, string) error {
	return errors.New("etcd unavailable")
}

// A stale route that cannot be removed fails the registration, so the agent retries,
// rather than leaving the route in place.
func TestAgentStream_FailsWhenStaleRoutesStay(t *testing.T) {
	srv, routes, _ := newProofServer(t, true, proofs)
	if err := routes.Apply(context.Background(), &model.TargetRoute{Name: "payments-1", Namespace: "prod", TargetService: "payments", NodeID: "node-a"}); err != nil {
		t.Fatal(err)
	}
	srv.routeManager = failingRoutes{routes}
	ctx := peerContext(t, "spiffe://omnimesh.local/omnimesh/node/node-a")
	if err := srv.AgentStream(&registerStream{ctx: ctx, reg: &omnimeshv1.RegisterNodeRequest{NodeId: "node-a"}}); err == nil {
		t.Error("AgentStream() succeeded with a stale route left in place")
	}
}
