// SPDX-License-Identifier: GPL-3.0-or-later

package service

import (
	"context"
	"errors"
	"net/netip"
	"reflect"
	"testing"

	"github.com/esachser/omnimeshcontrol/internal/application/apptest"
	"github.com/esachser/omnimeshcontrol/internal/application/namespace"
	"github.com/esachser/omnimeshcontrol/internal/domain"
	"github.com/esachser/omnimeshcontrol/internal/domain/model"
)

var svcTestCIDR = netip.MustParsePrefix("100.64.0.0/10")

func newTestServiceApp(t *testing.T) (*ServiceAppService, *apptest.MockResourceStore, *apptest.MockStateStore, *apptest.MockDNSManager, *apptest.MockIdentityManager) {
	t.Helper()
	resources := apptest.NewMockResourceStore()
	state := apptest.NewMockStateStore()
	dns := apptest.NewMockDNSManager()
	identity := apptest.NewMockIdentityManager()
	nsApp := namespace.NewNamespaceAppService(resources, apptest.NewBlockAllocator(svcTestCIDR), nil)

	svc := NewServiceAppService(ServiceAppServiceConfig{
		Resources:  resources,
		State:      state,
		DNS:        dns,
		Identity:   identity,
		Namespaces: nsApp,
		DNSZone:    "omnimesh.local",
	})
	return svc, resources, state, dns, identity
}

func TestServiceAppService_Apply(t *testing.T) {
	app, resources, state, dns, identity := newTestServiceApp(t)
	ctx := context.Background()

	// Create namespace first.
	nsApp := namespace.NewNamespaceAppService(resources, apptest.NewBlockAllocator(svcTestCIDR), nil)
	if err := nsApp.Apply(ctx, &model.Namespace{Name: "production"}); err != nil {
		t.Fatalf("namespace apply: %v", err)
	}

	svc := &model.Service{
		ID:        model.ServiceID{Namespace: "production", Name: "order-service"},
		Protocol:  model.ServiceProtocolHTTP,
		Port:      8080,
		Selectors: []string{"windows:process-name:orders.exe", "unix:uid:1000"},
	}

	if err := app.Apply(ctx, svc); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}

	// Verify IP was allocated.
	if !svc.MeshAddr.IsValid() {
		t.Error("Apply() did not allocate mesh IP")
	}

	// Verify IP is in state store.
	addr, err := state.GetIPAllocation(ctx, svc.ID)
	if err != nil {
		t.Fatalf("IP not in state store: %v", err)
	}
	if addr != svc.MeshAddr {
		t.Errorf("state IP = %v, want %v", addr, svc.MeshAddr)
	}

	// DNS record was created.
	fqdn := "order-service.production.omnimesh.local"
	dnsAddr, ok := dns.Records[fqdn]
	if !ok {
		t.Error("DNS record not created")
	}
	if dnsAddr != svc.MeshAddr {
		t.Errorf("DNS addr = %v, want %v", dnsAddr, svc.MeshAddr)
	}

	// Verify identity registration with selectors.
	registeredID, ok := identity.Identities[svc.ID.String()]
	if !ok {
		t.Fatalf("identity was not registered in IdentityManager")
	}
	if len(registeredID.Selectors) != 2 || registeredID.Selectors[0] != "windows:process-name:orders.exe" {
		t.Errorf("registered selectors = %v, want %v", registeredID.Selectors, svc.Selectors)
	}
}

func TestServiceAppService_Apply_SelectorSets(t *testing.T) {
	app, resources, _, _, identity := newTestServiceApp(t)
	ctx := context.Background()

	nsApp := namespace.NewNamespaceAppService(resources, apptest.NewBlockAllocator(svcTestCIDR), nil)
	if err := nsApp.Apply(ctx, &model.Namespace{Name: "production"}); err != nil {
		t.Fatalf("namespace apply: %v", err)
	}

	svc := &model.Service{
		ID:       model.ServiceID{Namespace: "production", Name: "cross-platform-api"},
		Protocol: model.ServiceProtocolGRPC,
		Port:     50051,
		SelectorSets: [][]string{
			{"windows:user_sid:S-1-5-21-1001", "windows:sha256:abcdef"},
			{"unix:user:api", "unix:pid:4321"},
		},
	}

	if err := app.Apply(ctx, svc); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}

	registeredID, ok := identity.Identities[svc.ID.String()]
	if !ok {
		t.Fatalf("identity was not registered in IdentityManager")
	}
	if !reflect.DeepEqual(registeredID.SelectorSets, svc.SelectorSets) {
		t.Errorf("registered selectorSets = %v, want %v", registeredID.SelectorSets, svc.SelectorSets)
	}

	got, err := app.Get(ctx, "production", "cross-platform-api")
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if !reflect.DeepEqual(got.SelectorSets, svc.SelectorSets) {
		t.Errorf("persisted selectorSets = %v, want %v", got.SelectorSets, svc.SelectorSets)
	}
}

func TestServiceAppService_Apply_InvalidSelectors(t *testing.T) {
	app, resources, _, _, _ := newTestServiceApp(t)
	ctx := context.Background()

	nsApp := namespace.NewNamespaceAppService(resources, apptest.NewBlockAllocator(svcTestCIDR), nil)
	if err := nsApp.Apply(ctx, &model.Namespace{Name: "production"}); err != nil {
		t.Fatalf("namespace apply: %v", err)
	}

	tests := []struct {
		name string
		svc  *model.Service
	}{
		{
			name: "empty selector set",
			svc: &model.Service{
				ID:           model.ServiceID{Namespace: "production", Name: "bad-svc-1"},
				SelectorSets: [][]string{{"windows:user_sid:S-1"}, {}},
			},
		},
		{
			name: "both selectors and selectorSets",
			svc: &model.Service{
				ID:           model.ServiceID{Namespace: "production", Name: "bad-svc-2"},
				Selectors:    []string{"unix:user:app"},
				SelectorSets: [][]string{{"windows:user_sid:S-1"}},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := app.Apply(ctx, tc.svc)
			if !errors.Is(err, domain.ErrInvalidSelectors) {
				t.Errorf("Apply() error = %v, want errors.Is(ErrInvalidSelectors)", err)
			}
		})
	}
}

func TestServiceAppService_Apply_MissingNamespace(t *testing.T) {
	app, _, _, _, _ := newTestServiceApp(t)
	ctx := context.Background()

	svc := &model.Service{
		ID: model.ServiceID{Namespace: "nonexistent", Name: "test"},
	}

	err := app.Apply(ctx, svc)
	if err == nil {
		t.Error("Apply() should fail when namespace doesn't exist")
	}
	if !errors.Is(err, domain.ErrNamespaceNotFound) {
		t.Errorf("Apply() error = %v, want %v", err, domain.ErrNamespaceNotFound)
	}
}

func TestServiceAppService_Apply_IdempotentIP(t *testing.T) {
	app, resources, _, _, _ := newTestServiceApp(t)
	ctx := context.Background()

	nsApp := namespace.NewNamespaceAppService(resources, apptest.NewBlockAllocator(svcTestCIDR), nil)
	nsApp.Apply(ctx, &model.Namespace{Name: "production"})

	svc := &model.Service{
		ID: model.ServiceID{Namespace: "production", Name: "idempotent"},
	}

	// First apply.
	if err := app.Apply(ctx, svc); err != nil {
		t.Fatalf("first Apply() error = %v", err)
	}
	firstAddr := svc.MeshAddr

	// Second apply should use the same IP.
	if err := app.Apply(ctx, svc); err != nil {
		t.Fatalf("second Apply() error = %v", err)
	}
	if svc.MeshAddr != firstAddr {
		t.Errorf("second Apply() IP = %v, want %v (same as first)", svc.MeshAddr, firstAddr)
	}
}

func TestServiceAppService_GetAndDelete(t *testing.T) {
	app, resources, _, _, _ := newTestServiceApp(t)
	ctx := context.Background()

	nsApp := namespace.NewNamespaceAppService(resources, apptest.NewBlockAllocator(svcTestCIDR), nil)
	nsApp.Apply(ctx, &model.Namespace{Name: "production"})

	svc := &model.Service{
		ID:       model.ServiceID{Namespace: "production", Name: "to-delete"},
		Protocol: model.ServiceProtocolGRPC,
	}
	app.Apply(ctx, svc)

	// Get.
	got, err := app.Get(ctx, "production", "to-delete")
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if got.ID.Name != "to-delete" {
		t.Errorf("Get() name = %q", got.ID.Name)
	}

	// Delete.
	if err := app.Delete(ctx, "production", "to-delete"); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}

	// Get should fail.
	_, err = app.Get(ctx, "production", "to-delete")
	if err == nil {
		t.Error("Get() after Delete() should fail")
	}
}

func TestServiceAppService_List(t *testing.T) {
	app, resources, _, _, _ := newTestServiceApp(t)
	ctx := context.Background()

	nsApp := namespace.NewNamespaceAppService(resources, apptest.NewBlockAllocator(svcTestCIDR), nil)
	nsApp.Apply(ctx, &model.Namespace{Name: "production"})

	for _, name := range []string{"svc-a", "svc-b", "svc-c"} {
		app.Apply(ctx, &model.Service{
			ID: model.ServiceID{Namespace: "production", Name: name},
		})
	}

	services, err := app.List(ctx, "production")
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(services) != 3 {
		t.Errorf("List() = %d services, want 3", len(services))
	}
}

func TestServiceAppService_Apply_UpdateSelectors(t *testing.T) {
	app, resources, _, _, identity := newTestServiceApp(t)
	ctx := context.Background()

	nsApp := namespace.NewNamespaceAppService(resources, apptest.NewBlockAllocator(svcTestCIDR), nil)
	if err := nsApp.Apply(ctx, &model.Namespace{Name: "production"}); err != nil {
		t.Fatalf("namespace apply: %v", err)
	}

	first := &model.Service{
		ID:        model.ServiceID{Namespace: "production", Name: "order-service"},
		Protocol:  model.ServiceProtocolHTTP,
		Port:      8080,
		Selectors: []string{"windows:process-name:old.exe"},
	}
	if err := app.Apply(ctx, first); err != nil {
		t.Fatalf("first Apply() error = %v", err)
	}
	firstAddr := first.MeshAddr

	updated := &model.Service{
		ID:       model.ServiceID{Namespace: "production", Name: "order-service"},
		Protocol: model.ServiceProtocolHTTP,
		Port:     8080,
		SelectorSets: [][]string{
			{"windows:user_sid:S-1-5-21-1001"},
			{"unix:user:orders"},
		},
	}
	if err := app.Apply(ctx, updated); err != nil {
		t.Fatalf("second Apply() error = %v", err)
	}

	if updated.MeshAddr != firstAddr {
		t.Errorf("updated MeshAddr = %v, want %v", updated.MeshAddr, firstAddr)
	}

	registeredID, ok := identity.Identities[updated.ID.String()]
	if !ok {
		t.Fatalf("identity missing after update")
	}
	if len(registeredID.Selectors) != 0 {
		t.Errorf("expected legacy Selectors cleared, got %v", registeredID.Selectors)
	}
	if !reflect.DeepEqual(registeredID.SelectorSets, updated.SelectorSets) {
		t.Errorf("registered SelectorSets = %v, want %v", registeredID.SelectorSets, updated.SelectorSets)
	}
}

func TestServiceAppService_Apply_CustomTrustDomain(t *testing.T) {
	resources := apptest.NewMockResourceStore()
	state := apptest.NewMockStateStore()
	dns := apptest.NewMockDNSManager()
	identity := apptest.NewMockIdentityManager()
	nsApp := namespace.NewNamespaceAppService(resources, apptest.NewBlockAllocator(svcTestCIDR), nil)

	ctx := context.Background()
	if err := nsApp.Apply(ctx, &model.Namespace{Name: "production"}); err != nil {
		t.Fatalf("namespace apply: %v", err)
	}

	app := NewServiceAppService(ServiceAppServiceConfig{
		Resources:   resources,
		State:       state,
		DNS:         dns,
		Identity:    identity,
		Namespaces:  nsApp,
		DNSZone:     "mesh.example.com",
		TrustDomain: "spiffe.example.org",
	})

	svc := &model.Service{
		ID:       model.ServiceID{Namespace: "production", Name: "payment-service"},
		Protocol: model.ServiceProtocolGRPC,
		Port:     50051,
	}
	if err := app.Apply(ctx, svc); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}

	registeredID, ok := identity.Identities[svc.ID.String()]
	if !ok {
		t.Fatalf("identity not registered")
	}
	wantSPIFFEID := "spiffe://spiffe.example.org/ns/production/sa/payment-service"
	if registeredID.SPIFFEID != wantSPIFFEID {
		t.Errorf("SPIFFEID = %q, want %q", registeredID.SPIFFEID, wantSPIFFEID)
	}

	wantFQDN := "payment-service.production.mesh.example.com"
	if _, ok := dns.Records[wantFQDN]; !ok {
		t.Errorf("expected DNS record for %q", wantFQDN)
	}
}
