// SPDX-License-Identifier: GPL-3.0-or-later

package grpcadapter

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	omnimeshv1 "github.com/esachser/omnimeshcontrol/api/gen/omnimesh/v1"
	"github.com/esachser/omnimeshcontrol/internal/domain"
	"github.com/esachser/omnimeshcontrol/internal/domain/model"
)

// agentQueueSize is how many updates may wait for one agent. An agent that falls
// further behind gets a new full configuration instead.
const agentQueueSize = 1024

// agentConn is the sending side of one agent stream. Any goroutine may queue
// updates; only runSender writes to the stream, because gRPC allows one Send at a
// time.
type agentConn struct {
	nodeID   string
	addr     string
	platform string
	stream   omnimeshv1.AgentService_AgentStreamServer
	// ctx ends when the stream ends or a newer stream of the node replaces it.
	ctx    context.Context
	cancel context.CancelCauseFunc
	// wake tells runSender that there is something to send.
	wake chan struct{}

	// connected is guarded by AgentServer.mu. It is set once the node is registered.
	connected bool

	mu    sync.Mutex
	queue []queuedUpdate
	// needSnapshot means that the agent needs the full configuration next. Updates
	// are not queued while it is set, because that configuration is read later and
	// so includes them.
	needSnapshot bool
	// config is what the agent has and has not applied, see config_status.go.
	config configProgress
}

type queuedUpdate struct {
	updateType string
	// payload is shared by all agents that get the update.
	payload *omnimeshv1.AgentStreamResponse_ScopeUpdate
}

// newAgentConn returns the sending side of stream. Its first message is the full
// configuration.
func newAgentConn(stream omnimeshv1.AgentService_AgentStreamServer, nodeID, addr, platform string, confirms bool) *agentConn {
	ctx, cancel := context.WithCancelCause(stream.Context())
	return &agentConn{
		nodeID:       nodeID,
		addr:         addr,
		platform:     platform,
		stream:       stream,
		ctx:          ctx,
		cancel:       cancel,
		wake:         make(chan struct{}, 1),
		needSnapshot: true,
		config:       configProgress{confirms: confirms, waitingSince: time.Now()},
	}
}

// certificateCheckInterval is how often the time is compared with the end of the agent's
// certificate. A single long timer would not notice that the clock was changed or that the
// machine slept.
const certificateCheckInterval = time.Minute

// errCertificateExpired asks the agent to connect again. The code is not Unauthenticated,
// which agents take as a refusal of the node.
var errCertificateExpired = status.Error(codes.Unavailable, "the node certificate of this connection expired, connect again with the new one")

// endWithCertificate ends the stream when the certificate that opened its connection
// expires, because TLS verifies a certificate only once. A healthy agent connects again
// with its new certificate. One whose node was banned in SPIRE has none. The caller must
// call the returned function when the stream ends.
func (c *agentConn) endWithCertificate(expires time.Time) (stop func()) {
	timer := time.NewTimer(untilCertificateCheck(expires))
	done := make(chan struct{})
	go func() {
		defer timer.Stop()
		for {
			select {
			case <-done:
				return
			case <-timer.C:
			}
			if !time.Now().Before(expires) {
				c.cancel(errCertificateExpired)
				return
			}
			timer.Reset(untilCertificateCheck(expires))
		}
	}()
	return func() { close(done) }
}

func untilCertificateCheck(expires time.Time) time.Duration {
	return max(0, min(time.Until(expires), certificateCheckInterval))
}

// enqueue adds an update without waiting for the agent. It reports true when the
// queue was full: the queue is then dropped, and the agent gets a new full
// configuration.
func (c *agentConn) enqueue(update queuedUpdate) (overflowed bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.needSnapshot {
		return false
	}
	if c.config.upToDate(len(c.queue)) {
		c.config.waitingSince = time.Now()
	}
	if len(c.queue) >= agentQueueSize {
		c.queue = nil
		c.needSnapshot = true
		overflowed = true
	} else {
		c.queue = append(c.queue, update)
	}
	select {
	case c.wake <- struct{}{}:
	default:
	}
	return overflowed
}

// next takes the next message to send and gives it its version. An update that is
// returned is sent before any newer one. When snapshot is true, the full configuration
// must be read after this call. Version 0 means that there is nothing to send.
func (c *agentConn) next() (update queuedUpdate, snapshot bool, version uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case c.needSnapshot:
		c.needSnapshot = false
		snapshot = true
	case len(c.queue) > 0:
		update = c.queue[0]
		c.queue[0] = queuedUpdate{}
		c.queue = c.queue[1:]
	default:
		return queuedUpdate{}, false, 0
	}
	c.config.sent++
	return update, snapshot, c.config.sent
}

// nodeSlot lets one stream at a time act for a node.
type nodeSlot struct {
	// turn is held by the stream that acts for the node, until its cleanup is done.
	turn chan struct{}
	// current is the node's newest stream, or nil. It may still wait for its turn.
	current *agentConn
	// streams counts the streams that use the slot, so that it can be deleted.
	streams int
}

// claimNode makes conn the current stream of its node. It ends the previous one and
// waits until that one's cleanup is done, so that the cleanup cannot disconnect the
// node that conn registers. On success the caller must call releaseNode.
func (s *AgentServer) claimNode(conn *agentConn) error {
	s.mu.Lock()
	slot := s.nodes[conn.nodeID]
	if slot == nil {
		slot = &nodeSlot{turn: make(chan struct{}, 1)}
		s.nodes[conn.nodeID] = slot
	}
	previous := slot.current
	slot.current = conn
	slot.streams++
	s.mu.Unlock()

	if previous != nil {
		s.logger.Warn("agent stream replaced by a newer one of the same node",
			"nodeID", conn.nodeID, "oldAddr", previous.addr, "newAddr", conn.addr)
		previous.cancel(status.Errorf(codes.Aborted, "replaced by a newer stream of node %q", conn.nodeID))
	}

	select {
	case slot.turn <- struct{}{}:
		return nil
	case <-conn.ctx.Done():
		s.leaveNode(conn)
		return context.Cause(conn.ctx)
	}
}

// releaseNode ends conn's turn. Call it after the stream's cleanup.
func (s *AgentServer) releaseNode(conn *agentConn) {
	s.mu.RLock()
	slot := s.nodes[conn.nodeID]
	s.mu.RUnlock()
	<-slot.turn
	s.leaveNode(conn)
}

func (s *AgentServer) leaveNode(conn *agentConn) {
	s.mu.Lock()
	defer s.mu.Unlock()
	slot := s.nodes[conn.nodeID]
	if slot.current == conn {
		slot.current = nil
	}
	slot.streams--
	if slot.streams == 0 {
		delete(s.nodes, conn.nodeID)
	}
}

// errNodeBlocked tells an agent that its node is blocked. Agents take PermissionDenied as
// a refusal: they delete their saved configuration, and do not start.
var errNodeBlocked = status.Error(codes.PermissionDenied, "this node is blocked")

// checkNotBlocked refuses conn if its node is blocked, or if that is not known.
func (s *AgentServer) checkNotBlocked(ctx context.Context, conn *agentConn) error {
	if s.blocks == nil {
		return nil
	}
	blocked, err := s.blocks.Get(ctx, conn.nodeID)
	switch {
	case errors.Is(err, domain.ErrNodeNotBlocked):
		return nil
	case err != nil:
		s.logger.Error("agent stream refused: cannot read whether the node is blocked", "nodeID", conn.nodeID, "error", err)
		return status.Errorf(codes.Unavailable, "register node: %v", err)
	}
	s.logger.Warn("agent stream refused: the node is blocked", "nodeID", conn.nodeID, "addr", conn.addr, "reason", blocked.Reason)
	return errNodeBlocked
}

// DisconnectBlockedNode ends the stream of a blocked node, if it has one here. It also
// ends one that is still registering.
func (s *AgentServer) DisconnectBlockedNode(nodeID string) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	slot := s.nodes[nodeID]
	if slot == nil || slot.current == nil || slot.current.ctx.Err() != nil {
		return
	}
	s.logger.Warn("agent stream ended: the node is blocked", "nodeID", nodeID, "addr", slot.current.addr)
	slot.current.cancel(errNodeBlocked)
}

// setConnected records whether conn receives updates, and updates the gauge of
// connected nodes.
func (s *AgentServer) setConnected(conn *agentConn, connected bool) {
	s.mu.Lock()
	conn.connected = connected
	count := 0
	for _, slot := range s.nodes {
		if c := slot.current; c != nil && c.connected && c.platform == conn.platform {
			count++
		}
	}
	// Set under the lock, so that an older count cannot overwrite a newer one.
	s.metrics.SetGauge(context.WithoutCancel(conn.ctx), model.MetricCPNodesConnected, float64(count), map[string]string{
		"platform": conn.platform,
	})
	s.mu.Unlock()
}

// connectedAgents returns the current stream of every connected node.
func (s *AgentServer) connectedAgents() []*agentConn {
	s.mu.RLock()
	defer s.mu.RUnlock()
	conns := make([]*agentConn, 0, len(s.nodes))
	for _, slot := range s.nodes {
		if slot.current != nil && slot.current.connected {
			conns = append(conns, slot.current)
		}
	}
	return conns
}

// connectedAgent returns the current stream of a node, or nil.
func (s *AgentServer) connectedAgent(nodeID string) *agentConn {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if slot := s.nodes[nodeID]; slot != nil && slot.current != nil && slot.current.connected {
		return slot.current
	}
	return nil
}

// queueUpdate queues an update for one agent and returns without waiting for it.
func (s *AgentServer) queueUpdate(ctx context.Context, conn *agentConn, update queuedUpdate) {
	if !conn.enqueue(update) {
		return
	}
	s.logger.Warn("agent is too slow: its waiting updates are replaced by a new full configuration",
		"nodeID", conn.nodeID, "queueSize", agentQueueSize)
	s.metrics.IncrCounter(ctx, model.MetricCPScopeResyncsTotal, map[string]string{
		"node_id": conn.nodeID,
	})
}

// runSender sends the full configuration and then the queued updates, until the
// stream ends or a message cannot be sent. AgentStream starts it and ends it through
// conn.ctx.
func (s *AgentServer) runSender(conn *agentConn) error {
	for {
		if conn.ctx.Err() != nil {
			return context.Cause(conn.ctx)
		}
		update, snapshot, version := conn.next()
		switch {
		case version == 0:
			select {
			case <-conn.wake:
			case <-conn.ctx.Done():
			}
		case snapshot:
			if err := s.sendSnapshot(conn, version); err != nil {
				return err
			}
		default:
			if err := conn.stream.Send(&omnimeshv1.AgentStreamResponse{Payload: update.payload, Version: version}); err != nil {
				return status.Errorf(codes.Unavailable, "send scope update: %v", err)
			}
			s.metrics.IncrCounter(conn.ctx, model.MetricCPScopeUpdatesTotal, map[string]string{
				"node_id":     conn.nodeID,
				"update_type": update.updateType,
			})
		}
	}
}

// sendSnapshot reads the agent's full configuration and sends it. An agent waits for
// it before it applies any update, so when it cannot be read the stream must end and
// the agent connect again.
func (s *AgentServer) sendSnapshot(conn *agentConn, version uint64) error {
	ctx, span := s.tracer.StartSpan(conn.ctx, "AgentService.SendScopeSnapshot", map[string]string{
		"omnimesh.node": conn.nodeID,
	})
	defer span.End()

	scope, err := s.scopeManager.GetAgentScope(ctx, conn.nodeID)
	if err != nil {
		span.SetError(err)
		if conn.ctx.Err() != nil {
			return context.Cause(conn.ctx)
		}
		s.logger.Error("agent stream ended: its full configuration cannot be read", "nodeID", conn.nodeID, "error", err)
		return status.Errorf(codes.Unavailable, "read the full configuration: %v", err)
	}
	snapshot := scopeToProto(scope)
	s.setServiceSPIFFEIDs(snapshot.Services)
	if err := conn.stream.Send(&omnimeshv1.AgentStreamResponse{
		Payload: &omnimeshv1.AgentStreamResponse_ScopeSnapshot{ScopeSnapshot: snapshot},
		Version: version,
	}); err != nil {
		span.SetError(err)
		return status.Errorf(codes.Unavailable, "send scope snapshot: %v", err)
	}
	s.metrics.IncrCounter(ctx, model.MetricCPScopeSnapshotsTotal, map[string]string{
		"node_id": conn.nodeID,
	})
	return nil
}

// received is one result of stream.Recv.
type received struct {
	msg *omnimeshv1.AgentStreamRequest
	err error
}

// receive passes the agent's messages to the stream handler, which can then also
// react to the end of conn.ctx. It stops at the first error or when conn.ctx ends.
func receive(conn *agentConn) <-chan received {
	messages := make(chan received)
	go func() {
		for {
			msg, err := conn.stream.Recv()
			select {
			case messages <- received{msg: msg, err: err}:
			case <-conn.ctx.Done():
				return
			}
			if err != nil {
				return
			}
		}
	}()
	return messages
}

// PushUpdate queues a differential scope update for a specific agent node. It
// returns an error when the agent is not connected, and does not wait until the
// update is sent.
func (s *AgentServer) PushUpdate(ctx context.Context, nodeID string, update model.ScopeUpdate) error {
	ctx, span := s.tracer.StartSpan(ctx, "AgentService.PushUpdate", map[string]string{
		"omnimesh.node":        nodeID,
		"omnimesh.update.type": scopeUpdateTypeString(update.Type),
	})
	defer span.End()

	conn := s.connectedAgent(nodeID)
	if conn == nil {
		err := fmt.Errorf("active stream not found for node %q", nodeID)
		span.SetError(err)
		return err
	}
	s.queueUpdate(ctx, conn, s.newQueuedUpdate(update))
	return nil
}

// BroadcastUpdate queues a differential scope update for all connected agents. It
// does not wait until the update is sent.
func (s *AgentServer) BroadcastUpdate(ctx context.Context, update model.ScopeUpdate) error {
	ctx, span := s.tracer.StartSpan(ctx, "AgentService.BroadcastUpdate", map[string]string{
		"omnimesh.update.type": scopeUpdateTypeString(update.Type),
	})
	defer span.End()

	queued := s.newQueuedUpdate(update)
	for _, conn := range s.connectedAgents() {
		s.queueUpdate(ctx, conn, queued)
	}
	return nil
}

// newQueuedUpdate builds the payload of an update. Agents share it, so it must not
// be changed afterwards.
func (s *AgentServer) newQueuedUpdate(update model.ScopeUpdate) queuedUpdate {
	protoUpdate := scopeUpdateToProto(update)
	s.setServiceSPIFFEIDs(protoUpdate.Services)
	return queuedUpdate{
		updateType: scopeUpdateTypeString(update.Type),
		payload:    &omnimeshv1.AgentStreamResponse_ScopeUpdate{ScopeUpdate: protoUpdate},
	}
}
