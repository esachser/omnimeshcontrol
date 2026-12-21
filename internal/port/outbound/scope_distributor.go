// SPDX-License-Identifier: GPL-3.0-or-later

package outbound

import (
	"context"

	"github.com/esachser/omnimeshcontrol/internal/domain/model"
)

// ScopeDistributor announces scope updates to agent nodes over their persistent stream.
type ScopeDistributor interface {
	// PushUpdate queues a differential scope update for a specific agent node, and
	// does not wait until it is sent. Returns an error if the agent is not connected.
	PushUpdate(ctx context.Context, nodeID string, update model.ScopeUpdate) error
	// BroadcastUpdate queues a differential scope update for all connected agent
	// nodes, and does not wait until it is sent. The change must already be stored:
	// an agent that is behind gets the stored state instead of the update.
	BroadcastUpdate(ctx context.Context, update model.ScopeUpdate) error
}
