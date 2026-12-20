// SPDX-License-Identifier: GPL-3.0-or-later

package model

import (
	"fmt"
	"strings"

	"github.com/esachser/omnimeshcontrol/internal/domain"
)

// DefaultNodeIdentityTemplate is the SPIFFE ID a node's agent must present. It
// lies outside the ns/<namespace>/sa/<service> paths of services, so a node is
// never mistaken for a service.
const DefaultNodeIdentityTemplate = "spiffe://{trust_domain}/omnimesh/node/{node_id}"

const (
	trustDomainPlaceholder = "{trust_domain}"
	nodeIDPlaceholder      = "{node_id}"
	maxNodeIDLength        = 253
)

// NodeIdentity binds node ids to the SPIFFE IDs their agents must present.
// SPIRE decides which machine receives which SVID; the control plane only checks
// that an agent's SVID names the node it registers as.
type NodeIdentity struct {
	template    string
	trustDomain string
}

// NewNodeIdentity validates template and returns a NodeIdentity for trustDomain.
// The template must be a spiffe:// URI containing {node_id}, and may contain
// {trust_domain}.
func NewNodeIdentity(template, trustDomain string) (NodeIdentity, error) {
	if template == "" {
		template = DefaultNodeIdentityTemplate
	}
	trustDomain = strings.TrimSpace(trustDomain)
	switch {
	case !strings.HasPrefix(template, "spiffe://"):
		return NodeIdentity{}, fmt.Errorf("%w: %q must start with spiffe://", domain.ErrInvalidNodeIdentityTemplate, template)
	case strings.Count(template, nodeIDPlaceholder) != 1:
		return NodeIdentity{}, fmt.Errorf("%w: %q must contain %s exactly once", domain.ErrInvalidNodeIdentityTemplate, template, nodeIDPlaceholder)
	case strings.Contains(template, trustDomainPlaceholder) && trustDomain == "":
		return NodeIdentity{}, fmt.Errorf("%w: %q needs a trust domain", domain.ErrInvalidNodeIdentityTemplate, template)
	}
	return NodeIdentity{template: template, trustDomain: trustDomain}, nil
}

// Template returns the template in use.
func (n NodeIdentity) Template() string { return n.template }

// TrustDomain returns the trust domain node and service identities belong to.
func (n NodeIdentity) TrustDomain() string { return n.trustDomain }

// ExpectedID returns the SPIFFE ID the agent of nodeID must present.
func (n NodeIdentity) ExpectedID(nodeID string) (string, error) {
	if err := ValidateNodeID(nodeID); err != nil {
		return "", err
	}
	id := strings.ReplaceAll(n.template, trustDomainPlaceholder, n.trustDomain)
	return strings.Replace(id, nodeIDPlaceholder, nodeID, 1), nil
}

// Verify checks that spiffeID is the identity of nodeID.
func (n NodeIdentity) Verify(nodeID, spiffeID string) error {
	want, err := n.ExpectedID(nodeID)
	if err != nil {
		return err
	}
	if spiffeID != want {
		return fmt.Errorf("%w: node %q must present %q, got %q", domain.ErrNodeIdentityMismatch, nodeID, want, spiffeID)
	}
	return nil
}

// ValidateNodeID reports whether id can be used as a node id: 1 to 253 letters,
// digits, '.', '-' or '_', and not "." or "..". These are valid in a SPIFFE ID
// path segment and match Kubernetes node names, so an id cannot change the path.
func ValidateNodeID(id string) error {
	if id == "" || len(id) > maxNodeIDLength || id == "." || id == ".." {
		return fmt.Errorf("%w: %q", domain.ErrInvalidNodeID, id)
	}
	for _, r := range id {
		ok := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '-' || r == '_'
		if !ok {
			return fmt.Errorf("%w: %q has %q; use letters, digits, '.', '-' or '_'", domain.ErrInvalidNodeID, id, r)
		}
	}
	return nil
}
