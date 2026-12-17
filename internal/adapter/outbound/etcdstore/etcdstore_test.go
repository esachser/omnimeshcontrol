// SPDX-License-Identifier: GPL-3.0-or-later

package etcdstore

import (
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"

	tcetcd "github.com/testcontainers/testcontainers-go/modules/etcd"
	"github.com/esachser/omnimeshcontrol/internal/domain"
	"github.com/esachser/omnimeshcontrol/internal/domain/model"
	"github.com/esachser/omnimeshcontrol/internal/port/outbound"
	clientv3 "go.etcd.io/etcd/client/v3"
)

// testEtcdClient starts an etcd container for the test and returns a connected
// client plus a cleanup function. Each call creates an independent container so
// tests can run in parallel safely.
func testEtcdClient(t *testing.T) (*clientv3.Client, func()) {
	t.Helper()

	ctx := context.Background()

	if endpoints := os.Getenv("ETCD_ENDPOINTS"); endpoints != "" {
		client, err := NewEtcdClient(EtcdClientConfig{Endpoints: strings.Split(endpoints, ",")})
		if err != nil {
			t.Fatalf("failed to create etcd client: %v", err)
		}
		// Whoever sets ETCD_ENDPOINTS expects storage to be tested, so a missing etcd
		// is a failure here and not a reason to skip.
		pingCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		if _, err := client.Delete(pingCtx, "/omnimesh/", clientv3.WithPrefix()); err != nil {
			_ = client.Close()
			t.Fatalf("etcd at %s is not usable: %v", endpoints, err)
		}
		cleanup := func() {
			_, _ = client.Delete(ctx, "/omnimesh/", clientv3.WithPrefix())
			_ = client.Close()
		}
		return client, cleanup
	}

	container, err := tcetcd.Run(ctx, "gcr.io/etcd-development/etcd:v3.5.21")
	if err != nil {
		// Fallback: try connecting to local etcd on 127.0.0.1:2379
		client, dialErr := NewEtcdClient(EtcdClientConfig{Endpoints: []string{"http://127.0.0.1:2379"}})
		if dialErr == nil {
			pingCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
			defer cancel()
			if _, getErr := client.Get(pingCtx, "/ping"); getErr == nil {
				_, _ = client.Delete(ctx, "/omnimesh/", clientv3.WithPrefix())
				cleanup := func() {
					_, _ = client.Delete(ctx, "/omnimesh/", clientv3.WithPrefix())
					_ = client.Close()
				}
				return client, cleanup
			}
			_ = client.Close()
		}
		t.Skipf("skipping etcd integration test: etcd container failed (%v) and no local etcd running at 127.0.0.1:2379", err)
		return nil, func() {}
	}

	endpoint, err := container.ClientEndpoint(ctx)
	if err != nil {
		_ = container.Terminate(ctx)
		t.Fatalf("failed to get etcd client endpoint: %v", err)
	}

	client, err := NewEtcdClient(EtcdClientConfig{Endpoints: []string{endpoint}})
	if err != nil {
		_ = container.Terminate(ctx)
		t.Fatalf("failed to create etcd client: %v", err)
	}

	cleanup := func() {
		_ = client.Close()
		_ = container.Terminate(ctx)
	}

	return client, cleanup
}

func TestEtcdResourceStore_PutAndGet(t *testing.T) {
	client, cleanup := testEtcdClient(t)
	defer cleanup()

	store := NewEtcdResourceStore(client)
	ctx := context.Background()

	resource := &model.Resource{
		APIVersion: "core.omnimesh.io/v1",
		Kind:       "Service",
		Metadata: model.ResourceMetadata{
			Name:      "order-service",
			Namespace: "production",
		},
		Spec: json.RawMessage(`{"protocol": "HTTP", "port": 8080}`),
	}

	rev, err := store.Put(ctx, "core.omnimesh.io/v1/Service/production/order-service", resource)
	if err != nil {
		t.Fatalf("Put() error = %v", err)
	}
	if rev == 0 {
		t.Error("Put() returned revision 0")
	}

	got, err := store.Get(ctx, "core.omnimesh.io/v1/Service/production/order-service")
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if got.Metadata.Name != "order-service" {
		t.Errorf("Get() name = %q, want %q", got.Metadata.Name, "order-service")
	}
	if got.Metadata.Revision == 0 {
		t.Error("Get() returned resource with revision 0")
	}
}

func TestEtcdResourceStore_GetNotFound(t *testing.T) {
	client, cleanup := testEtcdClient(t)
	defer cleanup()

	store := NewEtcdResourceStore(client)
	ctx := context.Background()

	_, err := store.Get(ctx, "nonexistent")
	if err == nil {
		t.Error("Get() expected error for nonexistent key")
	}
}

func TestEtcdResourceStore_List(t *testing.T) {
	client, cleanup := testEtcdClient(t)
	defer cleanup()

	store := NewEtcdResourceStore(client)
	ctx := context.Background()

	// Create multiple resources.
	for i := range 3 {
		r := &model.Resource{
			APIVersion: "core.omnimesh.io/v1",
			Kind:       "Service",
			Metadata: model.ResourceMetadata{
				Name:      fmt.Sprintf("svc-%d", i),
				Namespace: "production",
			},
		}
		if _, err := store.Put(ctx, fmt.Sprintf("core.omnimesh.io/v1/Service/production/svc-%d", i), r); err != nil {
			t.Fatalf("Put() error = %v", err)
		}
	}

	resources, err := store.List(ctx, "core.omnimesh.io/v1/Service/production/")
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(resources) != 3 {
		t.Errorf("List() returned %d resources, want 3", len(resources))
	}
}

func TestEtcdResourceStore_Delete(t *testing.T) {
	client, cleanup := testEtcdClient(t)
	defer cleanup()

	store := NewEtcdResourceStore(client)
	ctx := context.Background()

	r := &model.Resource{
		APIVersion: "core.omnimesh.io/v1",
		Kind:       "Service",
		Metadata:   model.ResourceMetadata{Name: "to-delete", Namespace: "test"},
	}
	if _, err := store.Put(ctx, "test/to-delete", r); err != nil {
		t.Fatalf("Put() error = %v", err)
	}

	if err := store.Delete(ctx, "test/to-delete"); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}

	// Should not be found now.
	_, err := store.Get(ctx, "test/to-delete")
	if err == nil {
		t.Error("Get() after Delete() expected error")
	}
}

func TestEtcdResourceStore_CompareAndPut(t *testing.T) {
	client, cleanup := testEtcdClient(t)
	defer cleanup()

	store := NewEtcdResourceStore(client)
	ctx := context.Background()

	r := &model.Resource{
		APIVersion: "core.omnimesh.io/v1",
		Kind:       "Service",
		Metadata:   model.ResourceMetadata{Name: "cas-test", Namespace: "test"},
	}
	rev, err := store.Put(ctx, "test/cas-test", r)
	if err != nil {
		t.Fatalf("Put() error = %v", err)
	}

	// Should succeed with correct revision.
	r.Spec = json.RawMessage(`{"updated": true}`)
	_, err = store.CompareAndPut(ctx, "test/cas-test", rev, r)
	if err != nil {
		t.Fatalf("CompareAndPut() with correct revision: error = %v", err)
	}

	// Should fail with stale revision.
	_, err = store.CompareAndPut(ctx, "test/cas-test", rev, r)
	if err == nil {
		t.Error("CompareAndPut() with stale revision: expected error")
	}
}

func TestEtcdResourceStore_Watch(t *testing.T) {
	client, cleanup := testEtcdClient(t)
	defer cleanup()

	store := NewEtcdResourceStore(client)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	eventCh, err := store.Watch(ctx, "core.omnimesh.io/v1/Service/production/")
	if err != nil {
		t.Fatalf("Watch() error = %v", err)
	}

	// Write after starting watch.
	go func() {
		time.Sleep(100 * time.Millisecond)
		r := &model.Resource{
			APIVersion: "core.omnimesh.io/v1",
			Kind:       "Service",
			Metadata:   model.ResourceMetadata{Name: "watched", Namespace: "production"},
		}
		store.Put(context.Background(), "core.omnimesh.io/v1/Service/production/watched", r)
	}()

	select {
	case event := <-eventCh:
		if event.Type != outbound.ResourceEventPut {
			t.Errorf("Watch() event type = %v, want Put", event.Type)
		}
		if event.Resource == nil {
			t.Error("Watch() event resource is nil")
		}
	case <-ctx.Done():
		t.Error("Watch() timed out waiting for event")
	}
}

func TestEtcdStateStore_IPAllocation(t *testing.T) {
	client, cleanup := testEtcdClient(t)
	defer cleanup()

	stateStore, err := NewEtcdStateStore(client)
	if err != nil {
		t.Fatalf("NewEtcdStateStore() error = %v", err)
	}
	defer stateStore.Close()

	ctx := context.Background()
	cidr := netip.MustParsePrefix("100.64.0.0/24")
	svcID := model.ServiceID{Namespace: "production", Name: "order-service"}

	// Allocate IP.
	addr, err := stateStore.AllocateIP(ctx, svcID, cidr)
	if err != nil {
		t.Fatalf("AllocateIP() error = %v", err)
	}
	if !cidr.Contains(addr) {
		t.Errorf("AllocateIP() returned %v which is not in CIDR %v", addr, cidr)
	}

	// Get allocation.
	got, err := stateStore.GetIPAllocation(ctx, svcID)
	if err != nil {
		t.Fatalf("GetIPAllocation() error = %v", err)
	}
	if got != addr {
		t.Errorf("GetIPAllocation() = %v, want %v", got, addr)
	}

	// Duplicate allocation should fail.
	_, err = stateStore.AllocateIP(ctx, svcID, cidr)
	if err == nil {
		t.Error("AllocateIP() duplicate should return error")
	}

	// Release IP.
	if err := stateStore.ReleaseIP(ctx, svcID); err != nil {
		t.Fatalf("ReleaseIP() error = %v", err)
	}

	// Get allocation should fail after release.
	_, err = stateStore.GetIPAllocation(ctx, svcID)
	if err == nil {
		t.Error("GetIPAllocation() after release should return error")
	}
}

func TestEtcdStateStore_MultiNamespaceIPAllocation(t *testing.T) {
	client, cleanup := testEtcdClient(t)
	defer cleanup()

	stateStore, err := NewEtcdStateStore(client)
	if err != nil {
		t.Fatalf("NewEtcdStateStore() error = %v", err)
	}
	defer stateStore.Close()

	ctx := context.Background()
	cidrA := netip.MustParsePrefix("100.64.0.0/24")
	cidrB := netip.MustParsePrefix("100.65.0.0/24")

	svcA1 := model.ServiceID{Namespace: "ns-a", Name: "service-1"}
	svcB1 := model.ServiceID{Namespace: "ns-b", Name: "service-1"}

	// Allocate in namespace A
	addrA1, err := stateStore.AllocateIP(ctx, svcA1, cidrA)
	if err != nil {
		t.Fatalf("AllocateIP(ns-a) error = %v", err)
	}
	if !cidrA.Contains(addrA1) {
		t.Errorf("AllocateIP(ns-a) returned %v not in cidrA %v", addrA1, cidrA)
	}

	// Allocate in namespace B
	addrB1, err := stateStore.AllocateIP(ctx, svcB1, cidrB)
	if err != nil {
		t.Fatalf("AllocateIP(ns-b) error = %v", err)
	}
	if !cidrB.Contains(addrB1) {
		t.Errorf("AllocateIP(ns-b) returned %v not in cidrB %v", addrB1, cidrB)
	}

	// Release in namespace A
	if err := stateStore.ReleaseIP(ctx, svcA1); err != nil {
		t.Fatalf("ReleaseIP(ns-a) error = %v", err)
	}

	// Re-allocate in namespace A (should reuse released IP from ns-a)
	svcA2 := model.ServiceID{Namespace: "ns-a", Name: "service-2"}
	addrA2, err := stateStore.AllocateIP(ctx, svcA2, cidrA)
	if err != nil {
		t.Fatalf("AllocateIP(ns-a service-2) error = %v", err)
	}
	if addrA2 != addrA1 {
		t.Errorf("AllocateIP(ns-a service-2) = %v, expected reused %v", addrA2, addrA1)
	}
}

func TestEtcdStateStore_NodeLifecycle(t *testing.T) {
	client, cleanup := testEtcdClient(t)
	defer cleanup()

	stateStore, err := NewEtcdStateStore(client)
	if err != nil {
		t.Fatalf("NewEtcdStateStore() error = %v", err)
	}
	defer stateStore.Close()

	ctx := context.Background()
	node := &model.Node{
		ID:       "node-1",
		Platform: model.NodePlatformLinux,
		Status:   model.NodeStatusActive,
	}

	// Persist node (leaseID=0: not attached to a node lease in this low-level test).
	if err := stateStore.PersistNode(ctx, "node-1", node, 0); err != nil {
		t.Fatalf("PersistNode() error = %v", err)
	}

	// Verify node can be retrieved.
	got, err := stateStore.GetNode(ctx, "node-1")
	if err != nil {
		t.Fatalf("GetNode() error = %v", err)
	}
	if got.ID != "node-1" {
		t.Errorf("GetNode() ID = %q, want %q", got.ID, "node-1")
	}
}

// Suppress unused import.
var _ = domain.ErrResourceNotFound
