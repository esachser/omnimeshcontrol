// SPDX-License-Identifier: GPL-3.0-or-later

package grpcadapter

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"

	omnimeshv1 "github.com/esachser/omnimeshcontrol/api/gen/omnimesh/v1"
	"github.com/esachser/omnimeshcontrol/internal/application/apptest"
	"github.com/esachser/omnimeshcontrol/internal/application/node"
	"github.com/esachser/omnimeshcontrol/internal/domain/model"
)

const streamTestTimeout = 5 * time.Second

// fakeStream is one agent's stream. Send fails the test when two calls overlap,
// which gRPC does not allow, and blocks while the agent is paused.
type fakeStream struct {
	grpc.ServerStream
	t      *testing.T
	ctx    context.Context
	cancel context.CancelFunc
	in     chan *omnimeshv1.AgentStreamRequest
	out    chan *omnimeshv1.AgentStreamResponse
	paused chan struct{} // Send waits until it is closed; nil never blocks
	inSend atomic.Bool
	result chan error // what AgentStream returned
}

func (f *fakeStream) Context() context.Context { return f.ctx }

func (f *fakeStream) Recv() (*omnimeshv1.AgentStreamRequest, error) {
	select {
	case msg, ok := <-f.in:
		if !ok {
			return nil, io.EOF
		}
		return msg, nil
	case <-f.ctx.Done():
		return nil, f.ctx.Err()
	}
}

func (f *fakeStream) Send(msg *omnimeshv1.AgentStreamResponse) error {
	if !f.inSend.CompareAndSwap(false, true) {
		f.t.Error("Send was called while another Send was running")
		return nil
	}
	defer f.inSend.Store(false)
	time.Sleep(10 * time.Microsecond) // give another Send the time to overlap
	if f.paused != nil {
		select {
		case <-f.paused:
		case <-f.ctx.Done():
			return f.ctx.Err()
		}
	}
	select {
	case f.out <- msg:
		return nil
	case <-f.ctx.Done():
		return f.ctx.Err()
	}
}

// next returns the next message the agent receives.
func (f *fakeStream) next() *omnimeshv1.AgentStreamResponse {
	f.t.Helper()
	select {
	case msg := <-f.out:
		return msg
	case <-time.After(streamTestTimeout):
		f.t.Fatal("the agent received nothing")
		return nil
	}
}

// ended waits until the server ends the stream, and returns its error.
func (f *fakeStream) ended() error {
	f.t.Helper()
	select {
	case err := <-f.result:
		return err
	case <-time.After(streamTestTimeout):
		f.t.Fatal("the server did not end the stream")
		return nil
	}
}

// openStream registers nodeID on a new stream. When paused is set, the agent
// receives nothing until it is closed.
func openStream(t *testing.T, srv *AgentServer, nodeID string, paused chan struct{}) *fakeStream {
	t.Helper()
	return openStreamAs(t, srv, nodeID, paused, context.Background())
}

// openOldStream is openStream with an agent that does not confirm its configuration.
func openOldStream(t *testing.T, srv *AgentServer, nodeID string) *fakeStream {
	t.Helper()
	return openStreamWith(t, srv, &omnimeshv1.RegisterNodeRequest{NodeId: nodeID, Platform: "linux"}, nil, context.Background())
}

// openStreamAs is openStream with the peer that parent holds.
func openStreamAs(t *testing.T, srv *AgentServer, nodeID string, paused chan struct{}, parent context.Context) *fakeStream {
	t.Helper()
	return openStreamWith(t, srv, &omnimeshv1.RegisterNodeRequest{NodeId: nodeID, Platform: "linux", ConfirmsConfig: true}, paused, parent)
}

func openStreamWith(t *testing.T, srv *AgentServer, reg *omnimeshv1.RegisterNodeRequest, paused chan struct{}, parent context.Context) *fakeStream {
	t.Helper()
	ctx, cancel := context.WithCancel(parent)
	f := &fakeStream{
		t: t, ctx: ctx, cancel: cancel, paused: paused,
		in:     make(chan *omnimeshv1.AgentStreamRequest, 1),
		out:    make(chan *omnimeshv1.AgentStreamResponse, 10000),
		result: make(chan error, 1),
	}
	f.in <- &omnimeshv1.AgentStreamRequest{Payload: &omnimeshv1.AgentStreamRequest_RegisterNode{
		RegisterNode: reg,
	}}
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		f.result <- srv.AgentStream(f)
		cancel() // gRPC ends the stream's context when the handler returns
	}()
	t.Cleanup(func() {
		cancel()
		<-stopped
	})
	return f
}

// scopeFunc builds an agent's full configuration.
type scopeFunc func(ctx context.Context, nodeID string) (*model.AgentScope, error)

func (f scopeFunc) GetAgentScope(ctx context.Context, nodeID string) (*model.AgentScope, error) {
	return f(ctx, nodeID)
}

func (scopeFunc) ResolveService(context.Context, string, model.ServiceID) (*model.AgentScope, error) {
	return &model.AgentScope{}, nil
}

func newStreamTestServer(scope scopeFunc) (*AgentServer, *apptest.MockNodeTracker) {
	if scope == nil {
		scope = func(context.Context, string) (*model.AgentScope, error) { return &model.AgentScope{}, nil }
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	tracker := apptest.NewMockNodeTracker()
	routes := apptest.NewMockRouteManager()
	registrar := node.NewNodeAppService(apptest.NewMockStateStore(), tracker, routes, logger)
	return NewAgentServer(registrar, nil, scope, routes, logger), tracker
}

// serviceUpdate is an update that names one service.
func serviceUpdate(name string) model.ScopeUpdate {
	return model.ScopeUpdate{Type: model.ScopeUpdateAdd, Services: []model.Service{
		{ID: model.ServiceID{Namespace: "prod", Name: name}},
	}}
}

func broadcast(t *testing.T, srv *AgentServer, name string) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- srv.BroadcastUpdate(context.Background(), serviceUpdate(name)) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("BroadcastUpdate() error = %v", err)
		}
	case <-time.After(streamTestTimeout):
		t.Fatal("BroadcastUpdate() waited for an agent")
	}
}

func wantSnapshot(t *testing.T, msg *omnimeshv1.AgentStreamResponse) *omnimeshv1.ScopeSnapshot {
	t.Helper()
	if msg.GetScopeSnapshot() == nil {
		t.Fatalf("received %v, want a full configuration", msg)
	}
	return msg.GetScopeSnapshot()
}

func wantUpdate(t *testing.T, msg *omnimeshv1.AgentStreamResponse, name string) {
	t.Helper()
	if services := msg.GetScopeUpdate().GetServices(); len(services) != 1 || services[0].Name != name {
		t.Fatalf("received %v, want the update of %q", msg, name)
	}
}

// Many parts of the control plane send updates at once, but each stream sees one
// Send at a time (E06 finding 2). fakeStream.Send reports overlaps.
func TestAgentStream_OneSendAtATime(t *testing.T) {
	srv, _ := newStreamTestServer(nil)
	agent := openStream(t, srv, "node-a", nil)
	wantSnapshot(t, agent.next())

	const senders, each = 8, 50
	var wg sync.WaitGroup
	for range senders {
		wg.Go(func() {
			for range each {
				if err := srv.BroadcastUpdate(context.Background(), serviceUpdate("orders")); err != nil {
					t.Errorf("BroadcastUpdate() error = %v", err)
				}
			}
		})
	}
	wg.Wait()
	for range senders * each {
		wantUpdate(t, agent.next(), "orders")
	}
}

// An agent that does not read delays neither the caller nor the other agents
// (E06 finding 5).
func TestAgentStream_SlowAgentDelaysNobody(t *testing.T) {
	srv, _ := newStreamTestServer(nil)
	fast := openStream(t, srv, "node-fast", nil)
	wantSnapshot(t, fast.next())
	resume := make(chan struct{})
	slow := openStream(t, srv, "node-slow", resume)
	waitConnected(t, srv, "node-slow")

	broadcast(t, srv, "orders")
	broadcast(t, srv, "billing")
	wantUpdate(t, fast.next(), "orders")
	wantUpdate(t, fast.next(), "billing")

	close(resume)
	wantSnapshot(t, slow.next())
}

// A change made while the full configuration is being built comes after it, or it
// would be lost (E06 finding 3).
func TestAgentStream_SnapshotComesFirst(t *testing.T) {
	building, finish := make(chan struct{}), make(chan struct{})
	srv, _ := newStreamTestServer(func(context.Context, string) (*model.AgentScope, error) {
		close(building)
		<-finish
		return &model.AgentScope{}, nil
	})
	agent := openStream(t, srv, "node-a", nil)
	<-building
	broadcast(t, srv, "orders")
	close(finish)

	wantSnapshot(t, agent.next())
	wantUpdate(t, agent.next(), "orders")
}

// The end of a node's old stream does not disconnect its new one (E06 finding 4).
func TestAgentStream_ReconnectBeforeTheOldStreamEnds(t *testing.T) {
	srv, tracker := newStreamTestServer(nil)
	old := openStream(t, srv, "node-a", nil)
	wantSnapshot(t, old.next())

	current := openStream(t, srv, "node-a", nil)
	wantSnapshot(t, current.next())
	old.cancel() // the old connection is now noticed as lost
	_ = old.ended()

	if !tracker.IsAlive("node-a") {
		t.Error("the node counts as disconnected, so it would expire")
	}
	broadcast(t, srv, "orders")
	wantUpdate(t, current.next(), "orders")
}

func waitConnected(t *testing.T, srv *AgentServer, nodeID string) {
	t.Helper()
	for deadline := time.Now().Add(streamTestTimeout); srv.connectedAgent(nodeID) == nil; {
		if time.Now().After(deadline) {
			t.Fatalf("%s is not connected", nodeID)
		}
		time.Sleep(time.Millisecond)
	}
}

// A newer stream ends the node's old one, and the agent's old connection learns why.
func TestAgentStream_NewStreamReplacesTheOldOne(t *testing.T) {
	srv, tracker := newStreamTestServer(nil)
	// The old agent does not read, as when its connection is lost without notice.
	old := openStream(t, srv, "node-a", make(chan struct{}))
	waitConnected(t, srv, "node-a")
	current := openStream(t, srv, "node-a", nil)

	if err := old.ended(); status.Code(err) != codes.Aborted {
		t.Errorf("old stream ended with %v, want Aborted", err)
	}
	wantSnapshot(t, current.next())
	if !tracker.IsAlive("node-a") {
		t.Error("the node counts as disconnected")
	}

	current.cancel()
	_ = current.ended()
	if tracker.IsAlive("node-a") {
		t.Error("the node still counts as connected after its last stream ended")
	}
	if len(srv.nodes) != 0 {
		t.Errorf("%d nodes are still held, want none", len(srv.nodes))
	}
}

// Many streams of one node at once leave exactly one, and it works.
func TestAgentStream_ManyReconnects(t *testing.T) {
	srv, tracker := newStreamTestServer(nil)
	const streams = 50
	agents := make([]*fakeStream, streams)
	for i := range agents {
		agents[i] = openStream(t, srv, "node-a", nil)
	}
	for range streams - 1 {
		select {
		case <-firstEnded(agents):
		case <-time.After(streamTestTimeout):
			t.Fatal("more than one stream of the node is open")
		}
	}
	waitConnected(t, srv, "node-a")
	if !tracker.IsAlive("node-a") {
		t.Error("the node counts as disconnected")
	}
	if got := len(srv.connectedAgents()); got != 1 {
		t.Errorf("%d streams are connected, want 1", got)
	}
}

// firstEnded returns a channel that is closed when one more of the agents' streams
// has ended.
func firstEnded(agents []*fakeStream) <-chan struct{} {
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		for deadline := time.Now().Add(streamTestTimeout); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
			for _, agent := range agents {
				select {
				case <-agent.result:
					return
				default:
				}
			}
		}
	}()
	return ended
}

// An agent that falls too far behind gets the current full configuration instead of
// the updates it missed, and later updates after it.
func TestAgentStream_FullQueueBecomesASnapshot(t *testing.T) {
	var version atomic.Int64
	srv, _ := newStreamTestServer(func(context.Context, string) (*model.AgentScope, error) {
		return &model.AgentScope{Services: make([]model.Service, version.Load())}, nil
	})
	resume := make(chan struct{})
	agent := openStream(t, srv, "node-a", resume)
	waitConnected(t, srv, "node-a")
	waitSending(t, agent)

	const missed = agentQueueSize + 500
	for i := range missed {
		version.Store(int64(i + 1)) // stored before it is announced
		broadcast(t, srv, "orders")
	}
	conn := srv.connectedAgent("node-a")
	conn.mu.Lock()
	if len(conn.queue) != 0 || !conn.needSnapshot {
		t.Errorf("%d updates are queued, full configuration needed = %v; want none and true", len(conn.queue), conn.needSnapshot)
	}
	conn.mu.Unlock()

	close(resume)
	wantSnapshot(t, agent.next()) // the one that was being sent
	if got := len(wantSnapshot(t, agent.next()).Services); got != missed {
		t.Errorf("the new full configuration has %d services, want %d", got, missed)
	}
	broadcast(t, srv, "billing")
	wantUpdate(t, agent.next(), "billing")
}

func waitSending(t *testing.T, agent *fakeStream) {
	t.Helper()
	for deadline := time.Now().Add(streamTestTimeout); !agent.inSend.Load(); {
		if time.Now().After(deadline) {
			t.Fatal("the server sends nothing")
		}
		time.Sleep(time.Millisecond)
	}
}

// When the full configuration cannot be read, the stream ends, so that the agent
// connects again instead of waiting for it.
func TestAgentStream_EndsWithoutASnapshot(t *testing.T) {
	srv, tracker := newStreamTestServer(func(context.Context, string) (*model.AgentScope, error) {
		return nil, errors.New("storage is down")
	})
	agent := openStream(t, srv, "node-a", nil)
	if err := agent.ended(); status.Code(err) != codes.Unavailable {
		t.Errorf("the stream ended with %v, want Unavailable", err)
	}
	if tracker.IsAlive("node-a") {
		t.Error("the node still counts as connected")
	}
}

func TestPushUpdate(t *testing.T) {
	srv, _ := newStreamTestServer(nil)
	agent := openStream(t, srv, "node-a", nil)
	other := openStream(t, srv, "node-b", nil)
	wantSnapshot(t, agent.next())
	wantSnapshot(t, other.next())

	if err := srv.PushUpdate(context.Background(), "node-a", serviceUpdate("orders")); err != nil {
		t.Fatalf("PushUpdate() error = %v", err)
	}
	wantUpdate(t, agent.next(), "orders")
	if err := srv.PushUpdate(context.Background(), "node-c", serviceUpdate("orders")); err == nil {
		t.Error("PushUpdate() to a node that is not connected succeeded")
	}
	if len(other.out) != 0 {
		t.Error("the other node received the update")
	}
}

// Over real gRPC, an agent that does not read is replaced while the server is
// blocked sending to it.
func TestAgentStream_ReplacesABlockedConnection(t *testing.T) {
	addr, srv := serveAgents(t)
	connect := func() omnimeshv1.AgentService_AgentStreamClient {
		conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		stream, err := omnimeshv1.NewAgentServiceClient(conn).AgentStream(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if err := stream.Send(&omnimeshv1.AgentStreamRequest{Payload: &omnimeshv1.AgentStreamRequest_RegisterNode{
			RegisterNode: &omnimeshv1.RegisterNodeRequest{NodeId: "node-a"},
		}}); err != nil {
			t.Fatal(err)
		}
		msg, err := stream.Recv()
		if err != nil {
			t.Fatal(err)
		}
		wantSnapshot(t, msg)
		return stream
	}

	old := connect()
	large := strings.Repeat("x", 100_000) // fills the 64 KiB flow control window
	for range 50 {
		broadcast(t, srv, large)
	}
	current := connect()
	broadcast(t, srv, "orders")
	msg, err := current.Recv()
	if err != nil {
		t.Fatal(err)
	}
	wantUpdate(t, msg, "orders")
	for err == nil {
		_, err = old.Recv()
	}
	if status.Code(err) != codes.Aborted {
		t.Errorf("old stream ended with %v, want Aborted", err)
	}
}

func serveAgents(t *testing.T) (string, *AgentServer) {
	t.Helper()
	srv, _ := newStreamTestServer(nil)
	gs := grpc.NewServer()
	omnimeshv1.RegisterAgentServiceServer(gs, srv)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = gs.Serve(ln) }()
	t.Cleanup(gs.Stop)
	return ln.Addr().String(), srv
}

// unlistableRoutes cannot list a node's routes, so registration fails after the node is
// tracked.
type unlistableRoutes struct{ *apptest.MockRouteManager }

func (unlistableRoutes) ListByNode(context.Context, string) ([]*model.TargetRoute, error) {
	return nil, errors.New("storage is down")
}

// A registration that fails halfway does not leave the node alive without a stream.
func TestAgentStream_FailedRegistrationDisconnectsTheNode(t *testing.T) {
	srv, tracker := newStreamTestServer(nil)
	srv.routeManager = unlistableRoutes{apptest.NewMockRouteManager()}
	ids, err := model.NewNodeIdentity("", "omnimesh.local")
	if err != nil {
		t.Fatal(err)
	}
	srv.RequireNodeIdentity(ids, nil)
	agent := openStreamAs(t, srv, "node-a", nil, peerContext(t, "spiffe://omnimesh.local/omnimesh/node/node-a"))
	if err := agent.ended(); status.Code(err) != codes.Internal {
		t.Errorf("the stream ended with %v, want Internal", err)
	}
	if alive, tracked := tracker.Nodes["node-a"]; alive || !tracked {
		t.Errorf("node alive = %v, tracked = %v; want a tracked node that is not alive", alive, tracked)
	}
}
