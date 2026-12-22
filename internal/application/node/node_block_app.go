// SPDX-License-Identifier: GPL-3.0-or-later

package node

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/esachser/omnimeshcontrol/internal/application/mapper"
	"github.com/esachser/omnimeshcontrol/internal/domain"
	"github.com/esachser/omnimeshcontrol/internal/domain/model"
	"github.com/esachser/omnimeshcontrol/internal/port/inbound"
	"github.com/esachser/omnimeshcontrol/internal/port/outbound"
)

// NodeBlockAppService implements the NodeBlocker inbound port. NodeBlockUpdateService
// enforces what it stores.
type NodeBlockAppService struct {
	resources   outbound.ResourceStore
	state       outbound.StateStore
	provenNodes bool
	logger      *slog.Logger
}

// NewNodeBlockAppService creates a new NodeBlockAppService. provenNodes says that nodes
// must prove their id with a certificate.
func NewNodeBlockAppService(resources outbound.ResourceStore, state outbound.StateStore, provenNodes bool, logger *slog.Logger) *NodeBlockAppService {
	if logger == nil {
		logger = slog.Default()
	}
	return &NodeBlockAppService{resources: resources, state: state, provenNodes: provenNodes, logger: logger}
}

// Block makes the mesh refuse a node until Unblock.
func (s *NodeBlockAppService) Block(ctx context.Context, node *model.BlockedNode) ([]string, error) {
	if err := model.ValidateNodeID(node.NodeID); err != nil {
		return nil, fmt.Errorf("block node: %w", err)
	}
	node.BlockedAt = time.Now().UTC().Truncate(time.Second)
	switch existing, err := s.Get(ctx, node.NodeID); {
	case err == nil:
		node.BlockedAt = existing.BlockedAt
	case !errors.Is(err, domain.ErrNodeNotBlocked):
		return nil, fmt.Errorf("block node: %w", err)
	}

	if _, err := s.resources.Put(ctx, mapper.BlockedNodePrefix+node.NodeID, mapper.BlockedNodeToResource(node)); err != nil {
		return nil, fmt.Errorf("block node: %w", err)
	}
	s.logger.Warn("node blocked", "nodeID", node.NodeID, "reason", node.Reason)

	var warnings []string
	if _, err := s.state.GetNode(ctx, node.NodeID); errors.Is(err, domain.ErrNodeNotFound) {
		warnings = append(warnings, fmt.Sprintf("no node with the id %q is connected: check the spelling, unless the node is offline", node.NodeID))
	}
	if !s.provenNodes {
		warnings = append(warnings, "SPIRE is disabled, so nodes do not prove their id: the node can come back with another id")
	}
	return warnings, nil
}

// Unblock lets the node register again.
func (s *NodeBlockAppService) Unblock(ctx context.Context, nodeID string) error {
	if _, err := s.Get(ctx, nodeID); err != nil {
		return fmt.Errorf("unblock node: %w", err)
	}
	if err := s.resources.Delete(ctx, mapper.BlockedNodePrefix+nodeID); err != nil {
		return fmt.Errorf("unblock node: %w", err)
	}
	s.logger.Warn("node unblocked", "nodeID", nodeID)
	return nil
}

// Get returns a blocked node.
func (s *NodeBlockAppService) Get(ctx context.Context, nodeID string) (*model.BlockedNode, error) {
	if err := model.ValidateNodeID(nodeID); err != nil {
		return nil, fmt.Errorf("get blocked node: %w", err)
	}
	resource, err := s.resources.Get(ctx, mapper.BlockedNodePrefix+nodeID)
	if errors.Is(err, domain.ErrResourceNotFound) {
		return nil, fmt.Errorf("%w: %q", domain.ErrNodeNotBlocked, nodeID)
	}
	if err != nil {
		return nil, fmt.Errorf("get blocked node: %w", err)
	}
	return mapper.ResourceToBlockedNode(resource)
}

// List returns all blocked nodes, sorted by id.
func (s *NodeBlockAppService) List(ctx context.Context) ([]*model.BlockedNode, error) {
	resources, err := s.resources.List(ctx, mapper.BlockedNodePrefix)
	if err != nil {
		return nil, fmt.Errorf("list blocked nodes: %w", err)
	}
	nodes := make([]*model.BlockedNode, 0, len(resources))
	for _, r := range resources {
		node, err := mapper.ResourceToBlockedNode(r)
		if err != nil {
			return nil, fmt.Errorf("list blocked nodes: %w", err)
		}
		nodes = append(nodes, node)
	}
	slices.SortFunc(nodes, func(a, b *model.BlockedNode) int { return cmp.Compare(a.NodeID, b.NodeID) })
	return nodes, nil
}

// Compile-time interface check.
var _ inbound.NodeBlocker = (*NodeBlockAppService)(nil)
