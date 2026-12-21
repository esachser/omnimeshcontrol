// SPDX-License-Identifier: GPL-3.0-or-later

package route

import (
	"context"
	"testing"

	"github.com/esachser/omnimeshcontrol/internal/application/apptest"
	"github.com/esachser/omnimeshcontrol/internal/domain/model"
)

func TestRouteAppService_Telemetry(t *testing.T) {
	state := apptest.NewMockStateStore()
	metrics := apptest.NewRecordingMetricsRecorder()
	tracer := apptest.NewRecordingTraceExporter()

	routeApp := NewRouteAppService(state, nil)
	routeApp.SetTelemetry(metrics, tracer)

	ctx := context.Background()
	rt := &model.TargetRoute{
		Name:          "r1",
		Namespace:     "prod",
		NodeID:        "node-1",
		TargetService: "api",
	}
	if err := routeApp.Apply(ctx, rt); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if err := routeApp.Delete(ctx, "prod", "r1", "api", "node-1"); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}

	if got := metrics.CountByName(model.MetricCPRoutesAnnouncementsTotal); got != 1 {
		t.Errorf("announcements = %d, want 1", got)
	}
	if got := metrics.CountByName(model.MetricCPRoutesWithdrawalsTotal); got != 1 {
		t.Errorf("withdrawals = %d, want 1", got)
	}
	if len(tracer.Spans) != 2 {
		t.Errorf("expected 2 spans, got %d", len(tracer.Spans))
	}
}
