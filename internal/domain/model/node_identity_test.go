// SPDX-License-Identifier: GPL-3.0-or-later

package model

import (
	"errors"
	"strings"
	"testing"

	"github.com/esachser/omnimeshcontrol/internal/domain"
)

func TestNewNodeIdentity(t *testing.T) {
	tests := []struct {
		name     string
		template string
		td       string
		wantErr  bool
	}{
		{"default", "", "omnimesh.local", false},
		{"custom", "spiffe://corp.example/agents/{node_id}", "", false},
		{"not spiffe", "https://{trust_domain}/{node_id}", "omnimesh.local", true},
		{"no node id", "spiffe://{trust_domain}/omnimesh/node", "omnimesh.local", true},
		{"node id twice", "spiffe://{trust_domain}/{node_id}/{node_id}", "omnimesh.local", true},
		{"needs a trust domain", "", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := NewNodeIdentity(tt.template, tt.td)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, want error %v", err, tt.wantErr)
			}
			if err != nil && !errors.Is(err, domain.ErrInvalidNodeIdentityTemplate) {
				t.Errorf("err = %v, want ErrInvalidNodeIdentityTemplate", err)
			}
		})
	}
}

func TestNodeIdentity_Verify(t *testing.T) {
	ids, err := NewNodeIdentity("", "omnimesh.local")
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name     string
		nodeID   string
		spiffeID string
		wantErr  error
	}{
		{"own identity", "node-a", "spiffe://omnimesh.local/omnimesh/node/node-a", nil},
		{"kubernetes node name", "ip-10-0-1-7.ec2.internal", "spiffe://omnimesh.local/omnimesh/node/ip-10-0-1-7.ec2.internal", nil},
		{"another node's identity", "node-a", "spiffe://omnimesh.local/omnimesh/node/node-b", domain.ErrNodeIdentityMismatch},
		{"a service identity", "node-a", "spiffe://omnimesh.local/ns/prod/sa/orders", domain.ErrNodeIdentityMismatch},
		{"foreign trust domain", "node-a", "spiffe://evil.local/omnimesh/node/node-a", domain.ErrNodeIdentityMismatch},
		{"no identity", "node-a", "", domain.ErrNodeIdentityMismatch},
		{"prefix of the identity", "node", "spiffe://omnimesh.local/omnimesh/node/node-a", domain.ErrNodeIdentityMismatch},
		{"node id with a slash", "node-a/../node-b", "spiffe://omnimesh.local/omnimesh/node/node-b", domain.ErrInvalidNodeID},
		{"empty node id", "", "spiffe://omnimesh.local/omnimesh/node/", domain.ErrInvalidNodeID},
		{"dot dot", "..", "spiffe://omnimesh.local/omnimesh/", domain.ErrInvalidNodeID},
		{"space", "node a", "spiffe://omnimesh.local/omnimesh/node/node a", domain.ErrInvalidNodeID},
		{"too long", strings.Repeat("a", 254), "", domain.ErrInvalidNodeID},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ids.Verify(tt.nodeID, tt.spiffeID)
			if tt.wantErr == nil {
				if err != nil {
					t.Fatalf("Verify() = %v, want nil", err)
				}
				return
			}
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("Verify() = %v, want %v", err, tt.wantErr)
			}
		})
	}
}

func TestServiceSPIFFEID(t *testing.T) {
	got := ServiceSPIFFEID("omnimesh.local", ServiceID{Namespace: "prod", Name: "orders"})
	if want := "spiffe://omnimesh.local/ns/prod/sa/orders"; got != want {
		t.Errorf("ServiceSPIFFEID() = %q, want %q", got, want)
	}
}
