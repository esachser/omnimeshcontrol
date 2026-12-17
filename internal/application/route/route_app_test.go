// SPDX-License-Identifier: GPL-3.0-or-later

package route

import (
	"context"
	"testing"

	"github.com/esachser/omnimeshcontrol/internal/application/apptest"
	"github.com/esachser/omnimeshcontrol/internal/domain/model"
)

func TestRouteAppService_ApplyAndGet(t *testing.T) {
	state := apptest.NewMockStateStore()
	app := NewRouteAppService(nil, state, nil, nil)
	ctx := context.Background()

	route := &model.TargetRoute{
		Name:          "order-route",
		Namespace:     "production",
		TargetService: "order-service",
		NodeID:        "node-1",
		Labels:        map[string]string{"env": "prod", "version": "v1"},
	}

	if err := app.Apply(ctx, route); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}

	got, err := app.Get(ctx, "production", "order-route", "order-service", "node-1")
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}

	if got.Name != "order-route" || got.Namespace != "production" {
		t.Errorf("Get() metadata mismatch: got %v/%v", got.Namespace, got.Name)
	}
	if got.TargetService != "order-service" {
		t.Errorf("Get().TargetService = %q, want %q", got.TargetService, "order-service")
	}
	if got.Labels["env"] != "prod" || got.Labels["version"] != "v1" {
		t.Errorf("Get().Labels mismatch: got %v", got.Labels)
	}
}

func TestRouteAppService_ApplyValidation(t *testing.T) {
	state := apptest.NewMockStateStore()
	app := NewRouteAppService(nil, state, nil, nil)
	ctx := context.Background()

	tests := []struct {
		name      string
		route     *model.TargetRoute
		wantError bool
	}{
		{
			name: "missing name",
			route: &model.TargetRoute{
				Namespace:     "default",
				NodeID:        "node-1",
				TargetService: "svc",
			},
			wantError: true,
		},
		{
			name: "missing namespace",
			route: &model.TargetRoute{
				Name:          "route-1",
				NodeID:        "node-1",
				TargetService: "svc",
			},
			wantError: true,
		},
		{
			name: "missing nodeID",
			route: &model.TargetRoute{
				Name:          "route-1",
				Namespace:     "default",
				TargetService: "svc",
			},
			wantError: true,
		},
		{
			name: "missing targetService",
			route: &model.TargetRoute{
				Name:      "route-1",
				Namespace: "default",
				NodeID:    "node-1",
			},
			wantError: true,
		},
		{
			name: "valid route",
			route: &model.TargetRoute{
				Name:          "route-1",
				Namespace:     "default",
				NodeID:        "node-1",
				TargetService: "order-service",
			},
			wantError: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := app.Apply(ctx, tt.route)
			if (err != nil) != tt.wantError {
				t.Errorf("Apply() error = %v, wantError %v", err, tt.wantError)
			}
		})
	}
}

func TestRouteAppService_Delete(t *testing.T) {
	state := apptest.NewMockStateStore()
	app := NewRouteAppService(nil, state, nil, nil)
	ctx := context.Background()

	route := &model.TargetRoute{Name: "test-route", Namespace: "default", NodeID: "node-1", TargetService: "svc"}
	app.Apply(ctx, route)

	if err := app.Delete(ctx, "default", "test-route", "svc", "node-1"); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}

	_, err := app.Get(ctx, "default", "test-route", "svc", "node-1")
	if err == nil {
		t.Error("Get() after Delete() should fail")
	}
}

func TestRouteAppService_List(t *testing.T) {
	state := apptest.NewMockStateStore()
	app := NewRouteAppService(nil, state, nil, nil)
	ctx := context.Background()

	app.Apply(ctx, &model.TargetRoute{Name: "route-a", Namespace: "ns1", NodeID: "node-1", TargetService: "svc"})
	app.Apply(ctx, &model.TargetRoute{Name: "route-b", Namespace: "ns1", NodeID: "node-2", TargetService: "svc"})
	app.Apply(ctx, &model.TargetRoute{Name: "route-c", Namespace: "ns2", NodeID: "node-3", TargetService: "svc"})

	all, err := app.List(ctx, "")
	if err != nil {
		t.Fatalf("List() all error = %v", err)
	}
	if len(all) != 3 {
		t.Errorf("List() all = %d routes, want 3", len(all))
	}

	ns1, err := app.List(ctx, "ns1")
	if err != nil {
		t.Fatalf("List() ns1 error = %v", err)
	}
	if len(ns1) != 2 {
		t.Errorf("List() ns1 = %d routes, want 2", len(ns1))
	}
}
