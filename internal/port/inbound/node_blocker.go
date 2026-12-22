// SPDX-License-Identifier: GPL-3.0-or-later

package inbound

import (
	"context"

	"github.com/esachser/omnimeshcontrol/internal/domain/model"
)

// NodeBlocker defines the use cases to block nodes.
type NodeBlocker interface {
	// Block makes the mesh refuse a node until Unblock. Blocking a node again only
	// changes the reason. The warnings tell the operator what the block may not achieve.
	Block(ctx context.Context, node *model.BlockedNode) (warnings []string, err error)
	// Unblock lets the node register again.
	// Returns domain.ErrNodeNotBlocked if the node is not blocked.
	Unblock(ctx context.Context, nodeID string) error
	// Get returns a blocked node.
	// Returns domain.ErrNodeNotBlocked if the node is not blocked.
	Get(ctx context.Context, nodeID string) (*model.BlockedNode, error)
	// List returns all blocked nodes, sorted by id.
	List(ctx context.Context) ([]*model.BlockedNode, error)
}
