// SPDX-License-Identifier: GPL-3.0-or-later

package outbound

// NodeDisconnector ends the connection of a node to this control plane.
type NodeDisconnector interface {
	// DisconnectBlockedNode ends the stream of a blocked node, if it has one here.
	DisconnectBlockedNode(nodeID string)
}
