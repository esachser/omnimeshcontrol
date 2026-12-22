// SPDX-License-Identifier: GPL-3.0-or-later

package model

import "time"

// BlockedNode is a node that the mesh refuses, for example because somebody took it over.
// It cannot register, and all other agents refuse connections from and to it. A block has
// no end time: it stays until an operator removes it.
type BlockedNode struct {
	// NodeID is the id that the node registers with.
	NodeID string
	// Reason is why the node was blocked, for operators. Nodes are not told.
	Reason string
	// BlockedAt is when the node was first blocked.
	BlockedAt time.Time
}
