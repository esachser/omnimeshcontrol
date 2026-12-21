// SPDX-License-Identifier: GPL-3.0-or-later

package grpcadapter

import (
	"context"
	"time"

	omnimeshv1 "github.com/esachser/omnimeshcontrol/api/gen/omnimesh/v1"
	"github.com/esachser/omnimeshcontrol/internal/domain/model"
)

const (
	// configLateAfter is how long an agent may confirm nothing while it has
	// configuration to apply, before it counts as late.
	configLateAfter = 30 * time.Second
	// configStatusInterval is how often WatchConfigStatus looks at the agents.
	configStatusInterval = 5 * time.Second
)

// configStatus says whether an agent applied its configuration. Its values are the
// "status" label of MetricCPScopeAgents.
type configStatus string

const (
	configUpToDate configStatus = "up_to_date" // it applied everything
	configPending  configStatus = "pending"    // it still has something to apply
	configLate     configStatus = "late"       // the same, and it made no progress for configLateAfter
	configFailed   configStatus = "failed"     // it reported that applying failed
	configUnknown  configStatus = "unknown"    // it is an older agent, which confirms nothing
)

var configStatuses = []configStatus{configUpToDate, configPending, configLate, configFailed, configUnknown}

// configProgress is what one agent applied of the messages sent on its stream. It is
// guarded by agentConn.mu.
type configProgress struct {
	confirms  bool   // the agent sends confirmations
	sent      uint64 // version of the last message taken for sending
	confirmed uint64 // last version that the agent confirmed
	// waitingSince is when the agent last made progress, or got something to apply
	// after it was up to date.
	waitingSince time.Time
	applyError   string // what the agent last reported, or empty
}

// upToDate reports whether the agent applied everything, with queued messages waiting
// to be sent.
func (p *configProgress) upToDate(queued int) bool {
	return queued == 0 && p.confirmed == p.sent
}

// waitingLocked returns how many messages are not sent yet. The caller holds c.mu.
func (c *agentConn) waitingLocked() int {
	if c.needSnapshot {
		return 1
	}
	return len(c.queue)
}

// configStatus returns the agent's status, and how many messages it has not confirmed,
// including those not sent yet.
func (c *agentConn) configStatus(now time.Time) (status configStatus, unconfirmed uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	waiting := c.waitingLocked()
	unconfirmed = c.config.sent - c.config.confirmed + uint64(waiting)
	switch {
	case !c.config.confirms:
		return configUnknown, 0
	case !c.config.upToDate(waiting) && now.Sub(c.config.waitingSince) >= configLateAfter:
		return configLate, unconfirmed
	case c.config.applyError != "":
		return configFailed, unconfirmed
	case !c.config.upToDate(waiting):
		return configPending, unconfirmed
	default:
		return configUpToDate, 0
	}
}

// handleConfigConfirmation records which messages an agent has applied.
func (s *AgentServer) handleConfigConfirmation(ctx context.Context, confirmation *omnimeshv1.ConfigConfirmation, conn *agentConn) {
	version, applyError := confirmation.GetVersion(), confirmation.GetError()

	conn.mu.Lock()
	sent, confirmed, before := conn.config.sent, conn.config.confirmed, conn.config.applyError
	// The agent may confirm its last version again, to change what it reported.
	valid := version > 0 && version >= confirmed && version <= sent
	if valid {
		conn.config.applyError = applyError
		if version > confirmed {
			conn.config.confirmed = version
			conn.config.waitingSince = time.Now()
		}
	}
	conn.mu.Unlock()

	switch {
	case !valid:
		s.logger.Warn("agent confirmed a configuration version that it should not",
			"nodeID", conn.nodeID, "version", version, "lastSent", sent, "lastConfirmed", confirmed)
	case applyError != "" && applyError != before:
		s.logger.Warn("agent could not apply its configuration", "nodeID", conn.nodeID, "version", version, "error", applyError)
		s.metrics.IncrCounter(ctx, model.MetricCPScopeApplyErrorsTotal, map[string]string{"node_id": conn.nodeID})
	case applyError == "" && before != "":
		s.logger.Info("agent applies its configuration again", "nodeID", conn.nodeID, "version", version)
	}
}

// WatchConfigStatus records and logs which agents are not up to date, until ctx ends.
// It never disconnects an agent: a late one keeps serving with what it has.
func (s *AgentServer) WatchConfigStatus(ctx context.Context) {
	ticker := time.NewTicker(configStatusInterval)
	defer ticker.Stop()
	var last map[string]configStatus
	for {
		select {
		case now := <-ticker.C:
			last = s.recordConfigStatus(ctx, now, last)
		case <-ctx.Done():
			return
		}
	}
}

// recordConfigStatus records the status of every connected agent and returns it by
// node ID. last is what it returned before.
func (s *AgentServer) recordConfigStatus(ctx context.Context, now time.Time, last map[string]configStatus) map[string]configStatus {
	current := make(map[string]configStatus)
	counts := make(map[configStatus]int)
	for _, conn := range s.connectedAgents() {
		status, unconfirmed := conn.configStatus(now)
		current[conn.nodeID] = status
		counts[status]++
		if status != configUnknown {
			s.metrics.SetGauge(ctx, model.MetricCPScopeUnconfirmed, float64(unconfirmed), map[string]string{"node_id": conn.nodeID})
		}

		switch before := last[conn.nodeID]; {
		case status == configLate && before != configLate:
			s.logger.Warn("agent does not confirm its configuration: it may still use an older one",
				"nodeID", conn.nodeID, "unconfirmed", unconfirmed, "after", configLateAfter.String())
		case before == configLate && status != configLate:
			s.logger.Info("agent confirms its configuration again", "nodeID", conn.nodeID, "status", string(status))
		}
	}
	for nodeID, status := range last {
		if _, connected := current[nodeID]; !connected && status != configUnknown {
			s.metrics.SetGauge(ctx, model.MetricCPScopeUnconfirmed, 0, map[string]string{"node_id": nodeID})
		}
	}
	for _, status := range configStatuses {
		s.metrics.SetGauge(ctx, model.MetricCPScopeAgents, float64(counts[status]), map[string]string{"status": string(status)})
	}
	return current
}
