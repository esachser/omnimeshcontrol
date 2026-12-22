// SPDX-License-Identifier: GPL-3.0-or-later

package node

import (
	"context"
	"log/slog"
	"slices"
	"time"

	"github.com/esachser/omnimeshcontrol/internal/application/mapper"
	"github.com/esachser/omnimeshcontrol/internal/domain/model"
	"github.com/esachser/omnimeshcontrol/internal/port/outbound"
)

// blockSyncInterval is how often the stored blocks are read without a change. It limits
// how long a block is not enforced when the store's change events are interrupted.
const blockSyncInterval = 30 * time.Second

// NodeBlockUpdateService enforces blocks: it ends the streams of blocked nodes, and tells
// all agents which nodes to refuse. Every control plane instance runs one for its agents.
type NodeBlockUpdateService struct {
	resources    outbound.ResourceStore
	distributor  outbound.ScopeDistributor
	disconnector outbound.NodeDisconnector
	logger       *slog.Logger

	// announced are the ids that the agents were told. Only Run uses it.
	announced []string
}

// NewNodeBlockUpdateService creates a new NodeBlockUpdateService.
func NewNodeBlockUpdateService(
	resources outbound.ResourceStore,
	distributor outbound.ScopeDistributor,
	disconnector outbound.NodeDisconnector,
	logger *slog.Logger,
) *NodeBlockUpdateService {
	if logger == nil {
		logger = slog.Default()
	}
	return &NodeBlockUpdateService{resources: resources, distributor: distributor, disconnector: disconnector, logger: logger}
}

// Run enforces blocks until ctx ends.
func (s *NodeBlockUpdateService) Run(ctx context.Context) {
	ticker := time.NewTicker(blockSyncInterval)
	defer ticker.Stop()
	// Watched before the first sync, so that no change is missed in between.
	events := s.watch(ctx)
	for {
		s.sync(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if events == nil {
				events = s.watch(ctx)
			}
		case _, ok := <-events:
			if !ok {
				events = nil // watch again at the next tick
			}
		}
	}
}

func (s *NodeBlockUpdateService) watch(ctx context.Context) <-chan outbound.ResourceEvent {
	events, err := s.resources.Watch(ctx, mapper.BlockedNodePrefix)
	if err != nil {
		s.logger.Warn("cannot watch blocked nodes, trying again", "after", blockSyncInterval, "error", err)
		return nil
	}
	return events
}

// sync makes the connected agents follow the stored blocks.
func (s *NodeBlockUpdateService) sync(ctx context.Context) {
	resources, err := s.resources.List(ctx, mapper.BlockedNodePrefix)
	if err != nil {
		if ctx.Err() == nil {
			s.logger.Warn("cannot read blocked nodes, trying again", "after", blockSyncInterval, "error", err)
		}
		return
	}
	blocked := make([]string, 0, len(resources))
	for _, r := range resources {
		blocked = append(blocked, r.Metadata.Name)
		s.disconnector.DisconnectBlockedNode(r.Metadata.Name)
	}
	s.announce(ctx, model.ScopeUpdateAdd, without(blocked, s.announced))
	s.announce(ctx, model.ScopeUpdateRemove, without(s.announced, blocked))
	s.announced = blocked
}

func (s *NodeBlockUpdateService) announce(ctx context.Context, change model.ScopeUpdateType, nodeIDs []string) {
	if len(nodeIDs) == 0 {
		return
	}
	if err := s.distributor.BroadcastUpdate(ctx, model.ScopeUpdate{Type: change, BlockedNodes: nodeIDs}); err != nil {
		s.logger.Warn("cannot send blocked nodes to the agents", "nodeIDs", nodeIDs, "error", err)
	}
}

// without returns the elements of ids that are not in excluded.
func without(ids, excluded []string) []string {
	return slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return slices.Contains(excluded, id) })
}
