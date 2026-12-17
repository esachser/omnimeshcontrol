// SPDX-License-Identifier: GPL-3.0-or-later

package etcdstore

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"time"

	"github.com/esachser/omnimeshcontrol/internal/domain"
	"github.com/esachser/omnimeshcontrol/internal/domain/model"
	"github.com/esachser/omnimeshcontrol/internal/port/outbound"
	clientv3 "go.etcd.io/etcd/client/v3"
	"go.etcd.io/etcd/client/v3/concurrency"
)

const (
	statePrefix      = "/omnimesh/state/"
	ipAllocPrefix    = statePrefix + "ip-alloc/"
	ipNextPrefix     = statePrefix + "ip-next/" // /omnimesh/state/ip-next/<namespace>
	ipFreePrefix     = statePrefix + "ip-free/" // /omnimesh/state/ip-free/<namespace>
	nodePrefix       = statePrefix + "nodes/"
	routePrefix      = statePrefix + "routes/"
	leaderElectionPf = "/omnimesh/leader/"
)

// EtcdStateStore implements the StateStore outbound port using an embedded etcd instance.
type EtcdStateStore struct {
	client   *clientv3.Client
	session  *concurrency.Session
	election *concurrency.Election
	isLeader bool
	metrics  outbound.MetricsRecorder
	tracer   outbound.TraceExporter
}

// NewEtcdStateStore creates a new EtcdStateStore.
func NewEtcdStateStore(client *clientv3.Client) (*EtcdStateStore, error) {
	session, err := concurrency.NewSession(client, concurrency.WithTTL(15))
	if err != nil {
		return nil, fmt.Errorf("state store: failed to create session: %w", err)
	}

	election := concurrency.NewElection(session, leaderElectionPf)

	return &EtcdStateStore{
		client:   client,
		session:  session,
		election: election,
		metrics:  noopMetrics{},
		tracer:   noopTracer{},
	}, nil
}

// SetTelemetry configures optional metrics and tracing recorders.
func (s *EtcdStateStore) SetTelemetry(metrics outbound.MetricsRecorder, tracer outbound.TraceExporter) {
	s.metrics = ensureMetrics(metrics)
	s.tracer = ensureTracer(tracer)
}

// Campaign starts a leader election campaign. Blocks until elected or context is cancelled.
func (s *EtcdStateStore) Campaign(ctx context.Context, nodeID string) error {
	if err := s.election.Campaign(ctx, nodeID); err != nil {
		return fmt.Errorf("state store: campaign: %w", err)
	}
	s.isLeader = true
	return nil
}

// Resign resigns leadership.
func (s *EtcdStateStore) Resign(ctx context.Context) error {
	s.isLeader = false
	return s.election.Resign(ctx)
}

// AllocateIP atomically allocates a mesh IP for a service from its namespace's CIDR.
//
// Strategy (O(1) with distributed safety):
//  1. Check if this service already has an allocation → ErrIPConflict.
//  2. Try to pop an IP from the namespace free list (reuse freed IPs in namespace).
//  3. If free list is empty, increment the counter at /omnimesh/state/ip-next/<namespace> via CAS.
//  4. Write the service→IP mapping atomically (only if key doesn't exist yet).
//
// All writes use etcd Txn for distributed lock-free safety.
func (s *EtcdStateStore) AllocateIP(ctx context.Context, id model.ServiceID, cidr netip.Prefix) (netip.Addr, error) {
	ctx, span := s.tracer.StartSpan(ctx, "etcd.allocate_ip", map[string]string{
		"omnimesh.service":   id.Name,
		"omnimesh.namespace": id.Namespace,
	})
	defer span.End()

	recordAllocErr := func(errType string, err error) {
		span.SetError(err)
		s.metrics.IncrCounter(ctx, model.MetricCPIpamAllocationErrors, map[string]string{
			"error_type": errType,
		})
	}

	if id.Namespace == "" {
		err := fmt.Errorf("state store: allocate IP: %w", domain.ErrInvalidNamespace)
		recordAllocErr("invalid", err)
		return netip.Addr{}, err
	}
	if id.Name == "" {
		err := fmt.Errorf("state store: allocate IP: %w", domain.ErrInvalidName)
		recordAllocErr("invalid", err)
		return netip.Addr{}, err
	}
	if !cidr.IsValid() {
		err := fmt.Errorf("state store: allocate IP: %w", domain.ErrInvalidCIDR)
		recordAllocErr("invalid", err)
		return netip.Addr{}, err
	}

	allocKey := ipAllocPrefix + id.String()
	nsNextKey := ipNextPrefix + id.Namespace
	nsFreeKey := ipFreePrefix + id.Namespace

	// Step 1: Check if already allocated.
	getStart := time.Now()
	resp, err := s.client.Get(ctx, allocKey)
	recordEtcdOp(ctx, s.metrics, nil, "get", getStart, err)
	if err != nil {
		recordAllocErr("storage", err)
		return netip.Addr{}, fmt.Errorf("state store: get allocation %q: %w", id, err)
	}
	if len(resp.Kvs) > 0 {
		err := fmt.Errorf("state store: allocate IP for %q: %w", id, domain.ErrIPConflict)
		recordAllocErr("conflict", err)
		return netip.Addr{}, err
	}

	// Step 2: Try to pop from namespace free list first (reuse deleted IPs).
	addr, fromFree, err := s.popFreeIP(ctx, nsFreeKey, cidr)
	if err != nil {
		recordAllocErr("storage", err)
		return netip.Addr{}, fmt.Errorf("state store: pop free IP: %w", err)
	}

	// Step 3: If no free IP available, allocate from namespace counter.
	if !fromFree {
		addr, err = s.allocateFromCounter(ctx, nsNextKey, cidr)
		if err != nil {
			errType := "storage"
			if errors.Is(err, domain.ErrIPExhausted) {
				errType = "exhaustion"
			}
			recordAllocErr(errType, err)
			return netip.Addr{}, err
		}
	}

	// Step 4: Atomically write the service→IP mapping (only if key doesn't exist).
	addrBytes := addr.As4()
	txnStart := time.Now()
	txnResp, err := s.client.Txn(ctx).
		If(clientv3.Compare(clientv3.CreateRevision(allocKey), "=", 0)).
		Then(clientv3.OpPut(allocKey, string(addrBytes[:]))).
		Commit()
	recordEtcdOp(ctx, s.metrics, nil, "txn", txnStart, err)
	if err != nil {
		recordAllocErr("storage", err)
		return netip.Addr{}, fmt.Errorf("state store: txn allocate IP: %w", err)
	}
	if !txnResp.Succeeded {
		// Another instance allocated for this service concurrently — return the freed IP.
		s.pushFreeIP(ctx, nsFreeKey, addr)
		err := fmt.Errorf("state store: allocate IP for %q: %w", id, domain.ErrIPConflict)
		recordAllocErr("conflict", err)
		return netip.Addr{}, err
	}

	return addr, nil
}

// allocateFromCounter atomically increments the per-namespace IP counter via CAS and returns the next IP.
func (s *EtcdStateStore) allocateFromCounter(ctx context.Context, nsNextKey string, cidr netip.Prefix) (netip.Addr, error) {
	for {
		resp, err := s.client.Get(ctx, nsNextKey)
		if err != nil {
			return netip.Addr{}, fmt.Errorf("state store: get ip-next %q: %w", nsNextKey, err)
		}

		var nextAddr netip.Addr
		var currentRev int64

		if len(resp.Kvs) == 0 {
			// First allocation for this namespace: start from network address + 1.
			nextAddr = cidr.Addr().Next()
			currentRev = 0
		} else {
			val := resp.Kvs[0].Value
			if len(val) != 4 {
				return netip.Addr{}, fmt.Errorf("state store: invalid ip-next data for %q (len=%d)", nsNextKey, len(val))
			}
			nextAddr = netip.AddrFrom4([4]byte(val))
			currentRev = resp.Kvs[0].ModRevision
		}

		// A namespace recreated with another CIDR still has its old counter. Outside
		// the CIDR, only the address right after the last one means it is full.
		if prev := nextAddr.Prev(); !cidr.Contains(nextAddr) && !cidr.Contains(prev) {
			nextAddr = cidr.Addr().Next()
		}

		if !cidr.Contains(nextAddr) {
			return netip.Addr{}, fmt.Errorf("state store: %w", domain.ErrIPExhausted)
		}

		// Write the incremented counter via CAS.
		successor := nextAddr.Next()
		succBytes := successor.As4()

		var cmp clientv3.Cmp
		if currentRev == 0 {
			cmp = clientv3.Compare(clientv3.CreateRevision(nsNextKey), "=", 0)
		} else {
			cmp = clientv3.Compare(clientv3.ModRevision(nsNextKey), "=", currentRev)
		}

		txnResp, err := s.client.Txn(ctx).
			If(cmp).
			Then(clientv3.OpPut(nsNextKey, string(succBytes[:]))).
			Commit()
		if err != nil {
			return netip.Addr{}, fmt.Errorf("state store: txn ip-next %q: %w", nsNextKey, err)
		}
		if txnResp.Succeeded {
			return nextAddr, nil
		}
		// CAS failed — another instance incremented. Retry.
	}
}

// Binary free list format:
// The ip-free key stores a flat byte slice of packed IP entries.
// Each entry: [tag][addr_bytes]
//   - tag 0x04: IPv4, followed by 4 bytes  (entry size = 5)
//   - tag 0x06: IPv6, followed by 16 bytes (entry size = 17)

const (
	ipTagV4   byte = 0x04
	ipTagV6   byte = 0x06
	ipEntryV4      = 1 + 4  // tag + 4 bytes
	ipEntryV6      = 1 + 16 // tag + 16 bytes
)

// marshalIP encodes an IP address to its binary representation with tag byte.
func marshalIP(addr netip.Addr) []byte {
	if addr.Is4() {
		b := addr.As4()
		return append([]byte{ipTagV4}, b[:]...)
	}
	b := addr.As16()
	return append([]byte{ipTagV6}, b[:]...)
}

// popFirstIP reads the first IP entry from a packed byte slice.
// Returns the IP, the remaining bytes after the entry, and success.
func popFirstIP(data []byte) (netip.Addr, []byte, bool) {
	if len(data) == 0 {
		return netip.Addr{}, data, false
	}

	tag := data[0]
	switch tag {
	case ipTagV4:
		if len(data) < ipEntryV4 {
			return netip.Addr{}, data, false
		}
		return netip.AddrFrom4([4]byte(data[1:ipEntryV4])), data[ipEntryV4:], true
	case ipTagV6:
		if len(data) < ipEntryV6 {
			return netip.Addr{}, data, false
		}
		return netip.AddrFrom16([16]byte(data[1:ipEntryV6])), data[ipEntryV6:], true
	default:
		return netip.Addr{}, data, false
	}
}

// popFreeIP atomically pops the first IP from the namespace binary free list via CAS.
// Returns (addr, true, nil) if an IP was popped, or (Addr{}, false, nil) if the list is empty.
func (s *EtcdStateStore) popFreeIP(ctx context.Context, nsFreeKey string, cidr netip.Prefix) (netip.Addr, bool, error) {
	for {
		resp, err := s.client.Get(ctx, nsFreeKey)
		if err != nil {
			return netip.Addr{}, false, err
		}
		if len(resp.Kvs) == 0 || len(resp.Kvs[0].Value) == 0 {
			return netip.Addr{}, false, nil
		}

		addr, remaining, ok := popFirstIP(resp.Kvs[0].Value)
		if !ok {
			return netip.Addr{}, false, nil
		}

		if !cidr.Contains(addr) {
			// Discard out-of-CIDR IP from free list
			txnResp, err := s.client.Txn(ctx).
				If(clientv3.Compare(clientv3.ModRevision(nsFreeKey), "=", resp.Kvs[0].ModRevision)).
				Then(clientv3.OpPut(nsFreeKey, string(remaining))).
				Commit()
			if err == nil && txnResp.Succeeded {
				continue
			}
			continue
		}

		// CAS: only update if revision hasn't changed.
		txnResp, err := s.client.Txn(ctx).
			If(clientv3.Compare(clientv3.ModRevision(nsFreeKey), "=", resp.Kvs[0].ModRevision)).
			Then(clientv3.OpPut(nsFreeKey, string(remaining))).
			Commit()
		if err != nil {
			return netip.Addr{}, false, err
		}
		if !txnResp.Succeeded {
			continue
		}

		return addr, true, nil
	}
}

// pushFreeIP atomically appends an IP to the namespace binary free list via CAS.
func (s *EtcdStateStore) pushFreeIP(ctx context.Context, nsFreeKey string, addr netip.Addr) {
	entry := marshalIP(addr)

	for {
		resp, err := s.client.Get(ctx, nsFreeKey)
		if err != nil {
			return
		}

		var existing []byte
		var rev int64
		if len(resp.Kvs) > 0 {
			existing = resp.Kvs[0].Value
			rev = resp.Kvs[0].ModRevision
		}

		newData := make([]byte, len(existing)+len(entry))
		copy(newData, existing)
		copy(newData[len(existing):], entry)

		var cmp clientv3.Cmp
		if rev == 0 {
			cmp = clientv3.Compare(clientv3.CreateRevision(nsFreeKey), "=", 0)
		} else {
			cmp = clientv3.Compare(clientv3.ModRevision(nsFreeKey), "=", rev)
		}

		txnResp, err := s.client.Txn(ctx).
			If(cmp).
			Then(clientv3.OpPut(nsFreeKey, string(newData))).
			Commit()
		if err != nil {
			return
		}
		if txnResp.Succeeded {
			return
		}
		// CAS failed — retry.
	}
}

// ReleaseIP releases the mesh IP allocated to a service, pushing it onto the namespace free list for reuse.
func (s *EtcdStateStore) ReleaseIP(ctx context.Context, id model.ServiceID) error {
	if id.Namespace == "" {
		return fmt.Errorf("state store: release IP: %w", domain.ErrInvalidNamespace)
	}
	if id.Name == "" {
		return fmt.Errorf("state store: release IP: %w", domain.ErrInvalidName)
	}

	allocKey := ipAllocPrefix + id.String()
	nsFreeKey := ipFreePrefix + id.Namespace

	// Read the allocated IP first so we can push it to the free list.
	resp, err := s.client.Get(ctx, allocKey)
	if err != nil {
		return fmt.Errorf("state store: get IP for release %q: %w", id, err)
	}
	if len(resp.Kvs) == 0 {
		return fmt.Errorf("state store: release IP for %q: %w", id, domain.ErrServiceNotFound)
	}

	// Parse the IP from the raw bytes.
	val := resp.Kvs[0].Value
	var addr netip.Addr
	switch len(val) {
	case 4:
		addr = netip.AddrFrom4([4]byte(val))
	case 16:
		addr = netip.AddrFrom16([16]byte(val))
	}

	// Delete the allocation.
	delResp, err := s.client.Delete(ctx, allocKey)
	if err != nil {
		return fmt.Errorf("state store: release IP for %q: %w", id, err)
	}
	if delResp.Deleted == 0 {
		return fmt.Errorf("state store: release IP for %q: %w", id, domain.ErrServiceNotFound)
	}

	// Push the freed IP onto the namespace free list for reuse.
	s.pushFreeIP(ctx, nsFreeKey, addr)
	return nil
}

// GetIPAllocation returns the mesh IP allocated to a service.
func (s *EtcdStateStore) GetIPAllocation(ctx context.Context, id model.ServiceID) (netip.Addr, error) {
	allocKey := ipAllocPrefix + id.String()
	resp, err := s.client.Get(ctx, allocKey)
	if err != nil {
		return netip.Addr{}, fmt.Errorf("state store: get IP for %q: %w", id, err)
	}
	if len(resp.Kvs) == 0 {
		return netip.Addr{}, fmt.Errorf("state store: get IP for %q: %w", id, domain.ErrServiceNotFound)
	}

	val := resp.Kvs[0].Value
	if len(val) == 4 {
		return netip.AddrFrom4([4]byte(val)), nil
	}
	// Fallback: try 16-byte IPv6.
	if len(val) == 16 {
		return netip.AddrFrom16([16]byte(val)), nil
	}
	return netip.Addr{}, fmt.Errorf("state store: invalid IP data for %q (len=%d)", id, len(val))
}

// GetNode retrieves a node's state from etcd.
func (s *EtcdStateStore) GetNode(ctx context.Context, nodeID string) (*model.Node, error) {
	key := nodePrefix + nodeID
	resp, err := s.client.Get(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("state store: get node %q: %w", nodeID, err)
	}
	if len(resp.Kvs) == 0 {
		return nil, fmt.Errorf("state store: get node %q: %w", nodeID, domain.ErrNodeNotFound)
	}

	var node model.Node
	if err := json.Unmarshal(resp.Kvs[0].Value, &node); err != nil {
		return nil, fmt.Errorf("state store: unmarshal node %q: %w", nodeID, err)
	}
	return &node, nil
}

// PersistNode persists a node's state to etcd, attaching the key to the
// provided etcd lease. When the lease expires or is revoked the key is
// automatically removed by etcd.
func (s *EtcdStateStore) PersistNode(ctx context.Context, nodeID string, node *model.Node, leaseID int64) error {
	data, err := json.Marshal(node)
	if err != nil {
		return fmt.Errorf("state store: marshal node %q: %w", nodeID, err)
	}
	key := nodePrefix + nodeID
	opts := []clientv3.OpOption{}
	if leaseID != 0 {
		opts = append(opts, clientv3.WithLease(clientv3.LeaseID(leaseID)))
	}
	if _, err := s.client.Put(ctx, key, string(data), opts...); err != nil {
		return fmt.Errorf("state store: persist node %q: %w", nodeID, err)
	}
	return nil
}

// IsLeader reports whether this instance is the current leader.
func (s *EtcdStateStore) IsLeader() bool {
	return s.isLeader
}

// WaitForLeader blocks until a leader is elected or the timeout expires.
func (s *EtcdStateStore) WaitForLeader(ctx context.Context, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	// Observe the election to find the leader.
	observeCh := s.election.Observe(ctx)
	select {
	case resp, ok := <-observeCh:
		if !ok {
			return fmt.Errorf("state store: leader observation channel closed")
		}
		_ = resp // leader was elected
		return nil
	case <-ctx.Done():
		return fmt.Errorf("state store: wait for leader: %w", ctx.Err())
	}
}

// LeaderAddr returns the address of the current leader.
func (s *EtcdStateStore) LeaderAddr() string {
	resp, err := s.election.Leader(context.Background())
	if err != nil {
		return ""
	}
	if len(resp.Kvs) == 0 {
		return ""
	}
	return string(resp.Kvs[0].Value)
}

// PersistTargetRoute persists a target route reported by a node, attaching the
// key to the node's etcd lease so it is removed automatically on disconnect.
func (s *EtcdStateStore) PersistTargetRoute(ctx context.Context, route *model.TargetRoute, leaseID int64) error {
	data, err := json.Marshal(route)
	if err != nil {
		return fmt.Errorf("state store: marshal target route: %w", err)
	}
	key := formatTargetRouteKey(route.Namespace, route.NodeID, route.TargetService, route.Name)
	opts := []clientv3.OpOption{}
	if leaseID != 0 {
		opts = append(opts, clientv3.WithLease(clientv3.LeaseID(leaseID)))
	}
	if _, err := s.client.Put(ctx, key, string(data), opts...); err != nil {
		return fmt.Errorf("state store: persist target route %q: %w", key, err)
	}
	return nil
}

// DeleteTargetRoute removes a specific target route.
func (s *EtcdStateStore) DeleteTargetRoute(ctx context.Context, namespace, nodeID, serviceName, name string) error {
	key := formatTargetRouteKey(namespace, nodeID, serviceName, name)
	if _, err := s.client.Delete(ctx, key); err != nil {
		return fmt.Errorf("state store: delete target route %q: %w", key, err)
	}
	return nil
}

// GetTargetRoute retrieves a specific target route.
func (s *EtcdStateStore) GetTargetRoute(ctx context.Context, namespace, nodeID, serviceName, name string) (*model.TargetRoute, error) {
	key := formatTargetRouteKey(namespace, nodeID, serviceName, name)
	resp, err := s.client.Get(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("state store: get target route %q: %w", key, err)
	}
	if len(resp.Kvs) == 0 {
		return nil, domain.ErrResourceNotFound
	}
	var route model.TargetRoute
	if err := json.Unmarshal(resp.Kvs[0].Value, &route); err != nil {
		return nil, fmt.Errorf("state store: unmarshal target route %q: %w", key, err)
	}
	return &route, nil
}

// ListTargetRoutes returns all target routes, optionally filtered by namespace.
func (s *EtcdStateStore) ListTargetRoutes(ctx context.Context, namespace string) ([]*model.TargetRoute, error) {
	resp, err := s.client.Get(ctx, routePrefix, clientv3.WithPrefix())
	if err != nil {
		return nil, fmt.Errorf("state store: list target routes: %w", err)
	}

	var routes []*model.TargetRoute
	for _, kv := range resp.Kvs {
		var route model.TargetRoute
		if err := json.Unmarshal(kv.Value, &route); err != nil {
			continue
		}
		if namespace != "" && route.Namespace != namespace {
			continue
		}
		routes = append(routes, &route)
	}
	return routes, nil
}

// ListTargetRoutesByNode retrieves all target routes associated with a specific node.
func (s *EtcdStateStore) ListTargetRoutesByNode(ctx context.Context, nodeID string) ([]*model.TargetRoute, error) {
	prefix := routePrefix + nodeID + "/"
	resp, err := s.client.Get(ctx, prefix, clientv3.WithPrefix())
	if err != nil {
		return nil, fmt.Errorf("state store: list target routes by node %q: %w", nodeID, err)
	}

	var routes []*model.TargetRoute
	for _, kv := range resp.Kvs {
		var route model.TargetRoute
		if err := json.Unmarshal(kv.Value, &route); err == nil {
			routes = append(routes, &route)
		}
	}
	return routes, nil
}

// ClearTargetRoutes removes all target routes.
func (s *EtcdStateStore) ClearTargetRoutes(ctx context.Context) error {
	if _, err := s.client.Delete(ctx, routePrefix, clientv3.WithPrefix()); err != nil {
		return fmt.Errorf("state store: clear target routes: %w", err)
	}
	return nil
}

// WatchTargetRoutes returns a channel of events for target route state changes.
func (s *EtcdStateStore) WatchTargetRoutes(ctx context.Context) (<-chan outbound.TargetRouteStateEvent, error) {
	watchCh := s.client.Watch(ctx, routePrefix, clientv3.WithPrefix(), clientv3.WithPrevKV())
	eventCh := make(chan outbound.TargetRouteStateEvent, 64)

	go func() {
		defer close(eventCh)
		for resp := range watchCh {
			for _, ev := range resp.Events {
				event := outbound.TargetRouteStateEvent{
					Key: string(ev.Kv.Key),
				}
				switch ev.Type {
				case clientv3.EventTypePut:
					event.Type = outbound.StateEventPut
					var route model.TargetRoute
					if err := json.Unmarshal(ev.Kv.Value, &route); err == nil {
						event.Route = &route
					}
				case clientv3.EventTypeDelete:
					event.Type = outbound.StateEventDelete
					kv := ev.PrevKv
					if kv == nil {
						kv = ev.Kv
					}
					if kv != nil && len(kv.Value) > 0 {
						var route model.TargetRoute
						if err := json.Unmarshal(kv.Value, &route); err == nil {
							event.Route = &route
						}
					}
				}
				select {
				case eventCh <- event:
				case <-ctx.Done():
					return
				}
			}
		}
	}()

	return eventCh, nil
}

// WatchNodes returns a channel of events for node state changes.
func (s *EtcdStateStore) WatchNodes(ctx context.Context) (<-chan outbound.NodeStateEvent, error) {
	watchCh := s.client.Watch(ctx, nodePrefix, clientv3.WithPrefix(), clientv3.WithPrevKV())
	eventCh := make(chan outbound.NodeStateEvent, 64)

	go func() {
		defer close(eventCh)
		for resp := range watchCh {
			for _, ev := range resp.Events {
				event := outbound.NodeStateEvent{
					Key: string(ev.Kv.Key),
				}
				switch ev.Type {
				case clientv3.EventTypePut:
					event.Type = outbound.StateEventPut
					var node model.Node
					if err := json.Unmarshal(ev.Kv.Value, &node); err == nil {
						event.Node = &node
					}
				case clientv3.EventTypeDelete:
					event.Type = outbound.StateEventDelete
					kv := ev.PrevKv
					if kv == nil {
						kv = ev.Kv
					}
					if kv != nil && len(kv.Value) > 0 {
						var node model.Node
						if err := json.Unmarshal(kv.Value, &node); err == nil {
							event.Node = &node
						}
					}
				}
				select {
				case eventCh <- event:
				case <-ctx.Done():
					return
				}
			}
		}
	}()

	return eventCh, nil
}

func formatTargetRouteKey(namespace, nodeID, serviceName, name string) string {
	return routePrefix + nodeID + "/" + namespace + "/" + serviceName + "/" + name
}

// Close closes the session.
func (s *EtcdStateStore) Close() error {
	return s.session.Close()
}

// Suppress unused import warning for binary package (used for potential future IP encoding).
var _ = binary.BigEndian

// Compile-time interface check.
var _ outbound.StateStore = (*EtcdStateStore)(nil)
