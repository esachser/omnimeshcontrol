// SPDX-License-Identifier: GPL-3.0-or-later

package namespace

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"sync"
	"testing"

	"github.com/esachser/omnimeshcontrol/internal/application/apptest"
	"github.com/esachser/omnimeshcontrol/internal/application/mapper"
	"github.com/esachser/omnimeshcontrol/internal/domain"
	"github.com/esachser/omnimeshcontrol/internal/domain/model"
)

func newTestApp() (*NamespaceAppService, *apptest.MockResourceStore) {
	resources := apptest.NewMockResourceStore()
	return NewNamespaceAppService(resources, apptest.NewBlockAllocator(testCIDR), nil), resources
}

func mustApply(t *testing.T, app *NamespaceAppService, name, cidr string) netip.Prefix {
	t.Helper()
	ns := &model.Namespace{Name: name}
	if cidr != "" {
		ns.CIDR = netip.MustParsePrefix(cidr)
	}
	if err := app.Apply(context.Background(), ns); err != nil {
		t.Fatalf("Apply(%q) error = %v", name, err)
	}
	return ns.CIDR
}

func TestApply_DefaultCIDRs(t *testing.T) {
	app, _ := newTestApp()

	first := mustApply(t, app, "a", "")
	mustApply(t, app, "explicit", "100.64.16.0/24")
	second := mustApply(t, app, "b", "")

	if got := first.String(); got != "100.64.0.0/20" {
		t.Errorf("first block = %s, want 100.64.0.0/20", got)
	}
	if got := second.String(); got != "100.64.32.0/20" {
		t.Errorf("second block = %s, want 100.64.32.0/20 (after the explicit CIDR)", got)
	}
	if again := mustApply(t, app, "a", ""); again != first {
		t.Errorf("block after update = %s, want %s", again, first)
	}
}

func TestApply_RejectsOverlap(t *testing.T) {
	tests := []struct {
		name string
		ns   model.Namespace
	}{
		{"same CIDR", model.Namespace{CIDR: netip.MustParsePrefix("10.1.0.0/16")}},
		{"inside", model.Namespace{CIDR: netip.MustParsePrefix("10.1.2.0/24")}},
		{"around", model.Namespace{CIDR: netip.MustParsePrefix("10.0.0.0/8")}},
		{"extra subnet", model.Namespace{
			CIDR:    netip.MustParsePrefix("10.2.0.0/16"),
			Subnets: []netip.Prefix{netip.MustParsePrefix("10.1.0.0/24")},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			app, _ := newTestApp()
			mustApply(t, app, "owner", "10.1.0.0/16")

			tt.ns.Name = "intruder"
			err := app.Apply(context.Background(), &tt.ns)
			if !errors.Is(err, domain.ErrCIDROverlap) {
				t.Fatalf("Apply() error = %v, want %v", err, domain.ErrCIDROverlap)
			}
			if !strings.Contains(err.Error(), `"owner"`) {
				t.Errorf("error %q does not name the other namespace", err)
			}
			if _, err := app.Get(context.Background(), "intruder"); err == nil {
				t.Error("rejected namespace was stored")
			}
		})
	}
}

// TestApply_NamespacesFromOlderVersions covers namespaces stored before blocks
// existed, which can all hold the whole mesh CIDR.
func TestApply_NamespacesFromOlderVersions(t *testing.T) {
	app, resources := newTestApp()
	ctx := context.Background()
	for _, name := range []string{"old-a", "old-b"} {
		old := mapper.NamespaceToResource(&model.Namespace{Name: name, CIDR: testCIDR})
		if _, err := resources.Put(ctx, namespaceResourcePrefix+name, old); err != nil {
			t.Fatalf("Put() error = %v", err)
		}
	}

	update := &model.Namespace{Name: "old-a", Isolation: model.NamespaceIsolationOpen}
	if err := app.Apply(ctx, update); err != nil {
		t.Errorf("updating an old namespace: error = %v", err)
	}
	if update.CIDR != testCIDR {
		t.Errorf("CIDR after update = %s, want %s", update.CIDR, testCIDR)
	}

	err := app.Apply(ctx, &model.Namespace{Name: "new"})
	if !errors.Is(err, domain.ErrCIDRExhausted) || !strings.Contains(err.Error(), "old-") {
		t.Errorf("Apply(new) error = %v, want %v naming the old namespace", err, domain.ErrCIDRExhausted)
	}
	mustApply(t, app, "outside", "10.5.0.0/16")
}

func TestDelete_BlockReuse(t *testing.T) {
	tests := []struct {
		name      string
		force     bool
		wantReuse bool
	}{
		{"normal deletion frees the block", false, true},
		{"forced deletion keeps it, services may remain", true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			app, _ := newTestApp()
			block := mustApply(t, app, "a", "")
			if err := app.Delete(context.Background(), "a", tt.force); err != nil {
				t.Fatalf("Delete() error = %v", err)
			}
			if got := mustApply(t, app, "b", ""); (got == block) != tt.wantReuse {
				t.Errorf("block of the next namespace = %s, deleted block = %s, want reuse %v", got, block, tt.wantReuse)
			}
		})
	}
}

func TestApply_StorageErrorIsNotANewNamespace(t *testing.T) {
	app, resources := newTestApp()
	failure := errors.New("storage down")
	app.resources = failingGet{resources, failure}

	if err := app.Apply(context.Background(), &model.Namespace{Name: "a"}); !errors.Is(err, failure) {
		t.Fatalf("Apply() error = %v, want %v", err, failure)
	}
}

type failingGet struct {
	*apptest.MockResourceStore
	err error
}

func (f failingGet) Get(context.Context, string) (*model.Resource, error) { return nil, f.err }

func TestApply_Concurrent(t *testing.T) {
	app, _ := newTestApp()
	var wg sync.WaitGroup
	for i := range 50 {
		wg.Go(func() {
			if err := app.Apply(context.Background(), &model.Namespace{Name: fmt.Sprintf("ns-%d", i)}); err != nil {
				t.Errorf("Apply() error = %v", err)
			}
		})
	}
	wg.Wait()

	all, err := app.List(context.Background())
	if err != nil || len(all) != 50 {
		t.Fatalf("List() = %d namespaces, %v, want 50", len(all), err)
	}
	for i, a := range all {
		for _, b := range all[i+1:] {
			if a.CIDR.Overlaps(b.CIDR) {
				t.Errorf("%s (%s) overlaps %s (%s)", a.Name, a.CIDR, b.Name, b.CIDR)
			}
		}
	}
}
