// SPDX-License-Identifier: GPL-3.0-or-later

package mapper

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/esachser/omnimeshcontrol/internal/domain/model"
)

// BlockedNodePrefix is the storage key of blocked nodes, without the node id.
const BlockedNodePrefix = "core.omnimesh.io/v1/BlockedNode/"

// blockedNodeSpec is the JSON spec representation for BlockedNode resources.
type blockedNodeSpec struct {
	Reason    string    `json:"reason,omitempty"`
	BlockedAt time.Time `json:"blockedAt,omitzero"`
}

// BlockedNodeToResource converts a BlockedNode to a generic Resource. The name of the
// resource is the node id.
func BlockedNodeToResource(node *model.BlockedNode) *model.Resource {
	specJSON, _ := json.Marshal(blockedNodeSpec{Reason: node.Reason, BlockedAt: node.BlockedAt})
	return &model.Resource{
		APIVersion: "core.omnimesh.io/v1",
		Kind:       "BlockedNode",
		Metadata:   model.ResourceMetadata{Name: node.NodeID},
		Spec:       specJSON,
	}
}

// ResourceToBlockedNode converts a generic Resource back to a BlockedNode.
func ResourceToBlockedNode(r *model.Resource) (*model.BlockedNode, error) {
	if r.Kind != "BlockedNode" {
		return nil, fmt.Errorf("expected kind BlockedNode, got %s", r.Kind)
	}
	var spec blockedNodeSpec
	if len(r.Spec) > 0 {
		if err := json.Unmarshal(r.Spec, &spec); err != nil {
			return nil, fmt.Errorf("unmarshal blocked node spec: %w", err)
		}
	}
	return &model.BlockedNode{NodeID: r.Metadata.Name, Reason: spec.Reason, BlockedAt: spec.BlockedAt}, nil
}
