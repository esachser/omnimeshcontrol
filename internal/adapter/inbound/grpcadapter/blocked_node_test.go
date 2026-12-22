// SPDX-License-Identifier: GPL-3.0-or-later

package grpcadapter

import (
	"context"
	"errors"
	"slices"
	"testing"

	omnimeshv1 "github.com/esachser/omnimeshcontrol/api/gen/omnimesh/v1"
	"github.com/esachser/omnimeshcontrol/internal/application/apptest"
	"github.com/esachser/omnimeshcontrol/internal/application/node"
	"github.com/esachser/omnimeshcontrol/internal/domain/model"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// failingStore cannot read a resource while err is set.
type failingStore struct {
	*apptest.MockResourceStore
	err error
}

func (s *failingStore) Get(ctx context.Context, key string) (*model.Resource, error) {
	if s.err != nil {
		return nil, s.err
	}
	return s.MockResourceStore.Get(ctx, key)
}

func TestAgentStream_BlockedNode(t *testing.T) {
	ctx := context.Background()
	srv, _ := newStreamTestServer(nil)
	store := &failingStore{MockResourceStore: apptest.NewMockResourceStore()}
	blocks := node.NewNodeBlockAppService(store, apptest.NewMockStateStore(), true, nil)
	srv.RefuseBlockedNodes(blocks)

	other := openStream(t, srv, "node-8", nil)
	wantSnapshot(t, other.next())
	agent := openStream(t, srv, "node-7", nil)
	wantSnapshot(t, agent.next())

	if _, err := blocks.Block(ctx, &model.BlockedNode{NodeID: "node-7"}); err != nil {
		t.Fatal(err)
	}
	srv.DisconnectBlockedNode("node-7")
	srv.DisconnectBlockedNode("node-9") // not connected
	if err := agent.ended(); status.Code(err) != codes.PermissionDenied {
		t.Errorf("open stream of the blocked node ended with %v, want PermissionDenied", err)
	}
	if err := openStream(t, srv, "node-7", nil).ended(); status.Code(err) != codes.PermissionDenied {
		t.Errorf("new stream of the blocked node ended with %v, want PermissionDenied", err)
	}

	if err := blocks.Unblock(ctx, "node-7"); err != nil {
		t.Fatal(err)
	}
	wantSnapshot(t, openStream(t, srv, "node-7", nil).next())

	// The agent must try again, not delete its configuration as after a refusal.
	store.err = errors.New("etcd does not answer")
	if err := openStream(t, srv, "node-6", nil).ended(); status.Code(err) != codes.Unavailable {
		t.Errorf("stream without an answer from the store ended with %v, want Unavailable", err)
	}

	broadcast(t, srv, "orders")
	wantUpdate(t, other.next(), "orders") // its stream was not touched
}

// blockWhileRegistering blocks a node just after the server read that it is not blocked.
type blockWhileRegistering struct {
	*node.NodeBlockAppService
	block func()
}

func (b blockWhileRegistering) Get(ctx context.Context, nodeID string) (*model.BlockedNode, error) {
	blocked, err := b.NodeBlockAppService.Get(ctx, nodeID)
	b.block()
	return blocked, err
}

func TestAgentStream_BlockedWhileRegistering(t *testing.T) {
	srv, _ := newStreamTestServer(nil)
	blocks := node.NewNodeBlockAppService(apptest.NewMockResourceStore(), apptest.NewMockStateStore(), true, nil)
	srv.RefuseBlockedNodes(blockWhileRegistering{blocks, func() { srv.DisconnectBlockedNode("node-7") }})
	if err := openStream(t, srv, "node-7", nil).ended(); err == nil {
		t.Error("the stream ended without an error")
	}
}

func TestAgentStream_SendsBlockedNodes(t *testing.T) {
	srv, _ := newStreamTestServer(func(context.Context, string) (*model.AgentScope, error) {
		return &model.AgentScope{BlockedNodes: []string{"node-7"}}, nil
	})
	agent := openStream(t, srv, "node-8", nil)
	if got := wantSnapshot(t, agent.next()).BlockedNodes; !slices.Equal(got, []string{"node-7"}) {
		t.Errorf("full configuration blocks %q, want node-7", got)
	}
	if err := srv.BroadcastUpdate(context.Background(), model.ScopeUpdate{Type: model.ScopeUpdateRemove, BlockedNodes: []string{"node-7"}}); err != nil {
		t.Fatal(err)
	}
	update := agent.next().GetScopeUpdate()
	if update.GetType() != omnimeshv1.ScopeUpdateType_SCOPE_UPDATE_TYPE_REMOVE || !slices.Equal(update.GetBlockedNodes(), []string{"node-7"}) {
		t.Errorf("update = %v, want that node-7 is unblocked", update)
	}
}

func TestControlPlaneServer_BlockedNode(t *testing.T) {
	ctx := context.Background()
	srv, _ := newTestControlPlaneServer(t)
	apply := func(id string) (*omnimeshv1.ApplyResourceResponse, error) {
		return srv.ApplyResource(ctx, &omnimeshv1.ApplyResourceRequest{Resource: &omnimeshv1.Resource{
			Kind: "BlockedNode", Metadata: &omnimeshv1.ResourceMetadata{Name: id, Namespace: "default"}, Spec: []byte(`{"reason":"stolen"}`),
		}})
	}
	if resp, err := apply("node-7"); err != nil || len(resp.Warnings) != 1 {
		t.Errorf("ApplyResource() = %v, %v, want one warning, because the node is not known", resp, err)
	}
	if _, err := apply("a/b"); status.Code(err) != codes.InvalidArgument {
		t.Errorf("ApplyResource(a/b) error = %v, want InvalidArgument", err)
	}
	got, err := srv.GetResource(ctx, &omnimeshv1.GetResourceRequest{Kind: "BlockedNode", Name: "node-7"})
	if err != nil || got.Resource.Metadata.Name != "node-7" {
		t.Errorf("GetResource() = %v, %v, want node-7", got, err)
	}
	list, err := srv.ListResources(ctx, &omnimeshv1.ListResourcesRequest{Kind: "BlockedNode"})
	if err != nil || len(list.Resources) != 1 {
		t.Errorf("ListResources() = %v, %v, want one", list, err)
	}
	remove := &omnimeshv1.DeleteResourceRequest{Kind: "BlockedNode", Name: "node-7"}
	if _, err := srv.DeleteResource(ctx, remove); err != nil {
		t.Errorf("DeleteResource() error = %v", err)
	}
	if _, err := srv.DeleteResource(ctx, remove); status.Code(err) != codes.NotFound {
		t.Errorf("second DeleteResource() error = %v, want NotFound", err)
	}
}
