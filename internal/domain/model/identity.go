// SPDX-License-Identifier: GPL-3.0-or-later

package model

import (
	"fmt"
	"strings"
)

// ServiceSPIFFEID returns the SPIFFE ID of a mesh service in trustDomain:
// spiffe://<trust domain>/ns/<namespace>/sa/<name>. It is the one place that
// defines the format.
func ServiceSPIFFEID(trustDomain string, id ServiceID) string {
	return fmt.Sprintf("spiffe://%s/ns/%s/sa/%s", trustDomain, id.Namespace, id.Name)
}

// serviceProofAudiencePrefix separates tokens that prove an announced service from
// tokens a service requests for other purposes.
const serviceProofAudiencePrefix = "omnimesh:announce:"

// ServiceProofAudience returns the audience of the JWT-SVIDs with which the node
// that holds nodeSPIFFEID proves the services it announces. Because it names the
// node, a token taken from one node is refused when another node sends it.
func ServiceProofAudience(nodeSPIFFEID string) string {
	return serviceProofAudiencePrefix + nodeSPIFFEID
}

// ServiceIdentity represents the SPIFFE identity of a service in the mesh.
// Each service receives a SPIFFE Verifiable Identity Document (SVID) that
// enables mTLS authentication.
type ServiceIdentity struct {
	// SPIFFEID is the SPIFFE identity URI (e.g., "spiffe://omnimesh.local/ns/production/sa/order-service").
	SPIFFEID string
	// ServiceID is the mesh service this identity belongs to.
	ServiceID ServiceID
	// Selectors defines a single set of workload selectors (deprecated: use SelectorSets).
	Selectors []string
	// SelectorSets defines one or more independent sets of workload selectors used
	// to register this identity in SPIRE. Selectors within each set are AND-ed;
	// multiple sets are registered as separate SPIRE entries (OR-ed).
	SelectorSets [][]string
}

// EffectiveSelectorSets returns the normalized list of selector sets for this
// identity. If SelectorSets is populated, it is returned; otherwise Selectors is
// returned as a single selector set when non-empty.
func (id ServiceIdentity) EffectiveSelectorSets() [][]string {
	return effectiveSelectorSets(id.SelectorSets, id.Selectors)
}

func effectiveSelectorSets(sets [][]string, legacy []string) [][]string {
	if len(sets) > 0 {
		out := make([][]string, len(sets))
		for i, set := range sets {
			cp := make([]string, len(set))
			copy(cp, set)
			out[i] = cp
		}
		return out
	}
	if len(legacy) > 0 {
		cp := make([]string, len(legacy))
		copy(cp, legacy)
		return [][]string{cp}
	}
	return nil
}

func validateSelectorSets(sets [][]string, legacy []string) error {
	if len(sets) > 0 && len(legacy) > 0 {
		return fmt.Errorf("cannot specify both selectors and selectorSets")
	}
	for i, set := range sets {
		if len(set) == 0 {
			return fmt.Errorf("selector set %d must contain at least one selector", i)
		}
		for j, sel := range set {
			if strings.TrimSpace(sel) == "" {
				return fmt.Errorf("selector set %d contains an empty selector at index %d", i, j)
			}
		}
	}
	for j, sel := range legacy {
		if strings.TrimSpace(sel) == "" {
			return fmt.Errorf("selectors contains an empty selector at index %d", j)
		}
	}
	return nil
}
