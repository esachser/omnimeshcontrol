// SPDX-License-Identifier: GPL-3.0-or-later

package grpcadapter

import (
	"context"
	"testing"
	"time"

	omnimeshv1 "github.com/esachser/omnimeshcontrol/api/gen/omnimesh/v1"
	"github.com/esachser/omnimeshcontrol/internal/application/apptest"
	"github.com/esachser/omnimeshcontrol/internal/domain/model"
)

func (f *fakeStream) confirm(version uint64, applyError string) {
	f.in <- &omnimeshv1.AgentStreamRequest{Payload: &omnimeshv1.AgentStreamRequest_ConfigConfirmation{
		ConfigConfirmation: &omnimeshv1.ConfigConfirmation{Version: version, Error: applyError},
	}}
}

// waitStatus waits until the agent has a status at the time now.
func waitStatus(t *testing.T, srv *AgentServer, nodeID string, now time.Time, want configStatus, wantUnconfirmed uint64) {
	t.Helper()
	var got configStatus
	var unconfirmed uint64
	for deadline := time.Now().Add(streamTestTimeout); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		if conn := srv.connectedAgent(nodeID); conn != nil {
			if got, unconfirmed = conn.configStatus(now); got == want && unconfirmed == wantUnconfirmed {
				return
			}
		}
	}
	t.Fatalf("status of %s = %s with %d unconfirmed, want %s with %d", nodeID, got, unconfirmed, want, wantUnconfirmed)
}

// Every message of a stream has the next number, also when a full configuration
// replaces updates.
func TestAgentStream_NumbersMessages(t *testing.T) {
	srv, _ := newStreamTestServer(nil)
	resume := make(chan struct{})
	agent := openStream(t, srv, "node-a", resume)
	waitConnected(t, srv, "node-a")
	waitSending(t, agent)
	for range agentQueueSize + 1 {
		broadcast(t, srv, "orders")
	}
	close(resume)
	wantSnapshot(t, agent.next())
	second := agent.next()
	wantSnapshot(t, second)
	broadcast(t, srv, "billing")
	broadcast(t, srv, "billing")
	third, fourth := agent.next(), agent.next()
	if second.Version != 2 || third.Version != 3 || fourth.Version != 4 {
		t.Errorf("versions = %d, %d, %d, want 2, 3, 4", second.Version, third.Version, fourth.Version)
	}

	// A new stream starts again.
	again := openStream(t, srv, "node-a", nil)
	if msg := again.next(); msg.Version != 1 {
		t.Errorf("first version of a new stream = %d, want 1", msg.Version)
	}
}

func TestConfigStatus(t *testing.T) {
	srv, _ := newStreamTestServer(nil)
	agent := openStream(t, srv, "node-a", nil)
	wantSnapshot(t, agent.next())
	now := time.Now()
	waitStatus(t, srv, "node-a", now, configPending, 1)
	agent.confirm(1, "")
	waitStatus(t, srv, "node-a", now, configUpToDate, 0)

	broadcast(t, srv, "orders")
	broadcast(t, srv, "billing")
	wantUpdate(t, agent.next(), "orders")
	wantUpdate(t, agent.next(), "billing")
	waitStatus(t, srv, "node-a", time.Now(), configPending, 2)
	waitStatus(t, srv, "node-a", time.Now().Add(configLateAfter), configLate, 2)

	// Progress ends the lateness, even when not everything is applied yet.
	agent.confirm(2, "")
	waitStatus(t, srv, "node-a", time.Now(), configPending, 1)
	agent.confirm(3, "no driver")
	waitStatus(t, srv, "node-a", time.Now(), configFailed, 0)
	agent.confirm(3, "") // the agent solved it without a new message
	waitStatus(t, srv, "node-a", time.Now(), configUpToDate, 0)

	// An agent with nothing to apply is never late.
	waitStatus(t, srv, "node-a", time.Now().Add(time.Hour), configUpToDate, 0)

	// Versions that were not sent, or are older, change nothing.
	agent.confirm(9, "wrong")
	agent.confirm(1, "wrong")
	broadcast(t, srv, "orders")
	wantUpdate(t, agent.next(), "orders")
	agent.confirm(4, "")
	waitStatus(t, srv, "node-a", time.Now(), configUpToDate, 0)
}

// After a long time without changes, an agent has the full time to apply a new one.
func TestConfigStatus_NotLateAfterAQuietTime(t *testing.T) {
	conn := &agentConn{wake: make(chan struct{}, 1), config: configProgress{
		confirms: true, sent: 5, confirmed: 5, waitingSince: time.Now().Add(-time.Hour),
	}}
	conn.enqueue(queuedUpdate{})
	if status, _ := conn.configStatus(time.Now()); status != configPending {
		t.Errorf("status = %s, want pending", status)
	}
	conn.next()
	if status, unconfirmed := conn.configStatus(time.Now()); status != configPending || unconfirmed != 1 {
		t.Errorf("status = %s with %d unconfirmed, want pending with 1", status, unconfirmed)
	}
}

func TestRecordConfigStatus(t *testing.T) {
	srv, _ := newStreamTestServer(nil)
	metrics := apptest.NewRecordingMetricsRecorder()
	srv.metrics = metrics
	good := openStream(t, srv, "node-good", nil)
	wantSnapshot(t, good.next())
	good.confirm(1, "")
	stuck := openStream(t, srv, "node-stuck", nil)
	wantSnapshot(t, stuck.next())
	old := openOldStream(t, srv, "node-old")
	wantSnapshot(t, old.next())
	waitStatus(t, srv, "node-good", time.Now(), configUpToDate, 0)

	ctx := context.Background()
	last := srv.recordConfigStatus(ctx, time.Now().Add(configLateAfter), nil)
	want := map[string]configStatus{"node-good": configUpToDate, "node-stuck": configLate, "node-old": configUnknown}
	for nodeID, status := range want {
		if last[nodeID] != status {
			t.Errorf("status of %s = %s, want %s", nodeID, last[nodeID], status)
		}
	}

	stuck.cancel()
	_ = stuck.ended()
	last = srv.recordConfigStatus(ctx, time.Now(), last)
	if _, ok := last["node-stuck"]; ok {
		t.Error("a disconnected agent still has a status")
	}
	gauges := map[string]float64{} // the last value of each
	for _, m := range metrics.FindByName(model.MetricCPScopeUnconfirmed) {
		gauges[m.Labels["node_id"]] = m.Value
	}
	for _, m := range metrics.FindByName(model.MetricCPScopeAgents) {
		gauges[m.Labels["status"]] = m.Value
	}
	for name, value := range map[string]float64{"node-good": 0, "node-stuck": 0, "up_to_date": 1, "late": 0, "unknown": 1} {
		if got, ok := gauges[name]; !ok || got != value {
			t.Errorf("gauge %s = %v (recorded: %v), want %v", name, got, ok, value)
		}
	}
	if _, ok := gauges["node-old"]; ok {
		t.Error("an agent that confirms nothing has an unconfirmed gauge")
	}
}
