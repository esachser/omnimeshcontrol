// SPDX-License-Identifier: GPL-3.0-or-later

package grpcadapter

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/spiffe/go-spiffe/v2/bundle/x509bundle"
	"github.com/spiffe/go-spiffe/v2/spiffeid"
	"github.com/spiffe/go-spiffe/v2/spiffetls/tlsconfig"
	"github.com/spiffe/go-spiffe/v2/svid/x509svid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"

	omnimeshv1 "github.com/esachser/omnimeshcontrol/api/gen/omnimesh/v1"
	"github.com/esachser/omnimeshcontrol/internal/application/apptest"
	"github.com/esachser/omnimeshcontrol/internal/domain/model"
	"github.com/esachser/omnimeshcontrol/internal/port/inbound"
)

// fakeNodeRegistrar records the nodes that registered.
type fakeNodeRegistrar struct {
	inbound.NodeRegistrar
	mu    sync.Mutex
	nodes []string
}

func (f *fakeNodeRegistrar) RegisterNode(_ context.Context, node *model.Node) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.nodes = append(f.nodes, node.ID)
	return nil
}

func (f *fakeNodeRegistrar) OnStreamDisconnect(context.Context, string) error { return nil }

func (f *fakeNodeRegistrar) registered() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.nodes...)
}

type emptyScope struct{ inbound.AgentScopeManager }

func (emptyScope) GetAgentScope(context.Context, string) (*model.AgentScope, error) {
	return &model.AgentScope{}, nil
}

type testCA struct {
	cert   *x509.Certificate
	key    *ecdsa.PrivateKey
	bundle *x509bundle.Bundle
}

func newTestCA(t *testing.T, trustDomain string) *testCA {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test CA"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, KeyUsage: x509.KeyUsageCertSign, BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	bundle := x509bundle.New(spiffeid.RequireTrustDomainFromString(trustDomain))
	bundle.AddX509Authority(cert)
	return &testCA{cert: cert, key: key, bundle: bundle}
}

func (ca *testCA) svid(t *testing.T, id string) *x509svid.SVID {
	t.Helper()
	return ca.svidUntil(t, id, time.Now().Add(time.Hour))
}

func (ca *testCA) svidUntil(t *testing.T, id string, notAfter time.Time) *x509svid.SVID {
	t.Helper()
	u, err := url.Parse(id)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()), URIs: []*url.URL{u},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: notAfter,
		KeyUsage:    x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca.cert, &key.PublicKey, ca.key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	svid, err := x509svid.ParseRaw(der, keyDER)
	if err != nil {
		t.Fatal(err)
	}
	return svid
}

// peerContext returns a context as gRPC builds it for a peer that presented id.
func peerContext(t *testing.T, id string) context.Context {
	t.Helper()
	leaf := newTestCA(t, "omnimesh.local").svid(t, id).Certificates[0]
	return peer.NewContext(context.Background(), &peer.Peer{AuthInfo: credentials.TLSInfo{
		State: tls.ConnectionState{PeerCertificates: []*x509.Certificate{leaf}},
	}})
}

// startAgentServer serves the agent API on localhost, with the server's mTLS setup
// when serverCreds is set.
func startAgentServer(t *testing.T, serverCreds credentials.TransportCredentials, ids *model.NodeIdentity) (string, *fakeNodeRegistrar) {
	t.Helper()
	registrar := &fakeNodeRegistrar{}
	srv := NewAgentServer(registrar, nil, emptyScope{}, apptest.NewMockRouteManager(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	if ids != nil {
		srv.RequireNodeIdentity(*ids, nil)
	}
	var opts []grpc.ServerOption
	if serverCreds != nil {
		opts = append(opts, grpc.Creds(serverCreds))
	}
	gs := grpc.NewServer(opts...)
	omnimeshv1.RegisterAgentServiceServer(gs, srv)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = gs.Serve(ln) }()
	t.Cleanup(gs.Stop)
	return ln.Addr().String(), registrar
}

// registerAs opens an agent stream, registers nodeID and returns the status of the
// first answer: OK when the snapshot arrives.
func registerAs(t *testing.T, addr, nodeID string, creds credentials.TransportCredentials) codes.Code {
	t.Helper()
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(creds))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	stream, err := omnimeshv1.NewAgentServiceClient(conn).AgentStream(ctx)
	if err != nil {
		return status.Code(err)
	}
	if err := stream.Send(&omnimeshv1.AgentStreamRequest{Payload: &omnimeshv1.AgentStreamRequest_RegisterNode{
		RegisterNode: &omnimeshv1.RegisterNodeRequest{NodeId: nodeID},
	}}); err != nil && err != io.EOF {
		return status.Code(err)
	}
	_, err = stream.Recv()
	return status.Code(err)
}

// With node identities required, an agent registers only as the node its SVID
// names. Anything else is refused before the node is registered.
func TestAgentStream_RequiresNodeIdentity(t *testing.T) {
	ca := newTestCA(t, "omnimesh.local")
	foreign := newTestCA(t, "evil.local")
	bundles := x509bundle.NewSet(ca.bundle, foreign.bundle)

	serverSVID := ca.svid(t, "spiffe://omnimesh.local/ns/omnimesh-system/sa/omnimeshcontrol")
	serverTLS := tlsconfig.MTLSServerConfig(serverSVID, bundles, tlsconfig.AuthorizeAny())
	ids, err := model.NewNodeIdentity("", "omnimesh.local")
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name     string
		ca       *testCA
		svid     string
		nodeID   string
		wantCode codes.Code
	}{
		{"own node", ca, "spiffe://omnimesh.local/omnimesh/node/node-a", "node-a", codes.OK},
		{"another node's id", ca, "spiffe://omnimesh.local/omnimesh/node/node-a", "node-b", codes.PermissionDenied},
		{"a service identity", ca, "spiffe://omnimesh.local/ns/prod/sa/orders", "node-a", codes.PermissionDenied},
		{"foreign trust domain with the same path", foreign, "spiffe://evil.local/omnimesh/node/node-a", "node-a", codes.PermissionDenied},
		{"node id that changes the path", ca, "spiffe://omnimesh.local/omnimesh/node/node-b", "x/../node-b", codes.InvalidArgument},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			addr, registrar := startAgentServer(t, credentials.NewTLS(serverTLS.Clone()), &ids)
			clientTLS := tlsconfig.MTLSClientConfig(tt.ca.svid(t, tt.svid), ca.bundle, tlsconfig.AuthorizeAny())

			if got := registerAs(t, addr, tt.nodeID, credentials.NewTLS(clientTLS)); got != tt.wantCode {
				t.Fatalf("stream status = %v, want %v", got, tt.wantCode)
			}
			nodes := registrar.registered()
			if tt.wantCode == codes.OK && (len(nodes) != 1 || nodes[0] != tt.nodeID) {
				t.Errorf("registered %v, want [%s]", nodes, tt.nodeID)
			}
			if tt.wantCode != codes.OK && len(nodes) != 0 {
				t.Errorf("registered %v, want none", nodes)
			}
		})
	}
}

// Without the check (SPIRE disabled, development), agents still register, as before.
func TestAgentStream_WithoutNodeIdentityCheck(t *testing.T) {
	addr, registrar := startAgentServer(t, nil, nil)
	if got := registerAs(t, addr, "node-a", insecure.NewCredentials()); got != codes.OK {
		t.Fatalf("stream status = %v, want OK", got)
	}
	if nodes := registrar.registered(); len(nodes) != 1 {
		t.Errorf("registered %v, want [node-a]", nodes)
	}
	if got := registerAs(t, addr, "bad id", insecure.NewCredentials()); got != codes.InvalidArgument {
		t.Errorf("invalid node id: status = %v, want InvalidArgument", got)
	}
}

func TestSetServiceSPIFFEIDs(t *testing.T) {
	ids, err := model.NewNodeIdentity("", "omnimesh.local")
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name   string
		server *AgentServer
		want   string
	}{
		{"SPIRE on", &AgentServer{nodeIdentity: &ids}, "spiffe://omnimesh.local/ns/prod/sa/orders"},
		{"SPIRE off", &AgentServer{}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			snapshot := scopeToProto(&model.AgentScope{Services: []model.Service{
				{ID: model.ServiceID{Namespace: "prod", Name: "orders"}},
			}})
			tt.server.setServiceSPIFFEIDs(snapshot.Services)
			if got := snapshot.Services[0].GetSpiffeId(); got != tt.want {
				t.Errorf("spiffe_id = %q, want %q", got, tt.want)
			}
		})
	}
}

// The stream of an agent ends when its certificate expires, and a new stream on the same
// connection is refused, because TLS does not verify the certificate again. The status
// must not be one that agents take as a refusal of the node.
func TestAgentStream_EndsWithCertificate(t *testing.T) {
	ca := newTestCA(t, "omnimesh.local")
	serverSVID := ca.svid(t, "spiffe://omnimesh.local/ns/omnimesh-system/sa/omnimeshcontrol")
	ids, err := model.NewNodeIdentity("", "omnimesh.local")
	if err != nil {
		t.Fatal(err)
	}
	addr, registrar := startAgentServer(t, credentials.NewTLS(tlsconfig.MTLSServerConfig(serverSVID, ca.bundle, tlsconfig.AuthorizeAny())), &ids)

	expires := time.Now().Add(3 * time.Second).Truncate(time.Second)
	clientTLS := tlsconfig.MTLSClientConfig(ca.svidUntil(t, "spiffe://omnimesh.local/omnimesh/node/node-a", expires), ca.bundle, tlsconfig.AuthorizeAny())
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(credentials.NewTLS(clientTLS)))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	open := func() (omnimeshv1.AgentService_AgentStreamClient, error) {
		stream, err := omnimeshv1.NewAgentServiceClient(conn).AgentStream(ctx)
		if err != nil {
			return nil, err
		}
		if err := stream.Send(&omnimeshv1.AgentStreamRequest{Payload: &omnimeshv1.AgentStreamRequest_RegisterNode{
			RegisterNode: &omnimeshv1.RegisterNodeRequest{NodeId: "node-a"},
		}}); err != nil {
			return nil, err
		}
		_, err = stream.Recv() // the full configuration
		return stream, err
	}
	stream, err := open()
	if err != nil {
		t.Fatalf("open stream with a valid certificate: %v", err)
	}
	_, err = stream.Recv()
	if now := time.Now(); now.Before(expires) {
		t.Errorf("the stream ended %v before the certificate expired", expires.Sub(now))
	}
	if status.Code(err) != codes.Unavailable {
		t.Errorf("stream status = %v, want Unavailable", err)
	}
	if _, err := open(); status.Code(err) != codes.Unavailable {
		t.Errorf("second stream on the connection: error = %v, want Unavailable", err)
	}
	if nodes := registrar.registered(); len(nodes) != 1 {
		t.Errorf("registered %v, want node-a once", nodes)
	}
}
