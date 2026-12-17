// SPDX-License-Identifier: GPL-3.0-or-later

package etcdstore

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"sync"
	"testing"

	"github.com/esachser/omnimeshcontrol/internal/application/apptest"
	"github.com/esachser/omnimeshcontrol/internal/application/namespace"
	"github.com/esachser/omnimeshcontrol/internal/domain"
	"github.com/esachser/omnimeshcontrol/internal/domain/model"
)

// TestMeshAddresses_UniqueAcrossDefaultNamespaces creates many namespaces without
// a CIDR at the same time, through two control plane instances that share one etcd,
// and checks that no two services receive the same mesh address.
func TestMeshAddresses_UniqueAcrossDefaultNamespaces(t *testing.T) {
	client, cleanup := testEtcdClient(t)
	defer cleanup()

	state, err := NewEtcdStateStore(client)
	if err != nil {
		t.Fatalf("NewEtcdStateStore() error = %v", err)
	}
	instances := []*namespace.NamespaceAppService{
		newTestNamespaceApp(t, NewEtcdResourceStore(client)),
		newTestNamespaceApp(t, NewEtcdResourceStore(client)),
	}

	const namespaces, servicesPerNamespace = 12, 3
	var (
		mu     sync.Mutex
		owners = make(map[netip.Addr]model.ServiceID)
		wg     sync.WaitGroup
	)
	for i := range namespaces {
		wg.Go(func() {
			ctx := context.Background()
			app := instances[i%len(instances)]
			name := fmt.Sprintf("ns-%d", i)
			if err := app.Apply(ctx, &model.Namespace{Name: name}); err != nil {
				t.Errorf("Apply(%q) error = %v", name, err)
				return
			}
			ns, err := app.Get(ctx, name)
			if err != nil {
				t.Errorf("Get(%q) error = %v", name, err)
				return
			}
			for j := range servicesPerNamespace {
				id := model.ServiceID{Name: fmt.Sprintf("svc-%d", j), Namespace: name}
				addr, err := state.AllocateIP(ctx, id, ns.CIDR)
				if err != nil {
					t.Errorf("AllocateIP(%s) error = %v", id, err)
					return
				}
				mu.Lock()
				if other, dup := owners[addr]; dup {
					t.Errorf("address %s given to both %s and %s", addr, other, id)
				}
				owners[addr] = id
				mu.Unlock()
			}
		})
	}
	wg.Wait()
}

func newTestNamespaceApp(t *testing.T, resources *EtcdResourceStore) *namespace.NamespaceAppService {
	t.Helper()
	return namespace.NewNamespaceAppService(resources, apptest.NewBlockAllocator(netip.MustParsePrefix("100.64.0.0/10")), nil)
}

// TestAllocateIP_NamespaceRecreatedWithAnotherCIDR checks that the address counter
// left by a deleted namespace does not make the new CIDR look full.
func TestAllocateIP_NamespaceRecreatedWithAnotherCIDR(t *testing.T) {
	client, cleanup := testEtcdClient(t)
	defer cleanup()

	state, err := NewEtcdStateStore(client)
	if err != nil {
		t.Fatalf("NewEtcdStateStore() error = %v", err)
	}
	ctx := context.Background()

	allocate := func(name, cidr string) (netip.Addr, error) {
		return state.AllocateIP(ctx, model.ServiceID{Name: name, Namespace: "ns"}, netip.MustParsePrefix(cidr))
	}
	if _, err := allocate("old", "10.0.0.0/24"); err != nil {
		t.Fatalf("AllocateIP(old CIDR) error = %v", err)
	}

	for _, want := range []string{"10.9.0.1", "10.9.0.2", "10.9.0.3"} {
		got, err := allocate("new-"+want, "10.9.0.0/30")
		if err != nil || got.String() != want {
			t.Fatalf("AllocateIP(new CIDR) = %v, %v, want %s", got, err, want)
		}
	}
	if _, err := allocate("one-too-many", "10.9.0.0/30"); !errors.Is(err, domain.ErrIPExhausted) {
		t.Fatalf("AllocateIP(full CIDR) error = %v, want %v", err, domain.ErrIPExhausted)
	}
}
