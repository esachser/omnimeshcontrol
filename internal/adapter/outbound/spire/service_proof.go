// SPDX-License-Identifier: GPL-3.0-or-later

package spire

import (
	"context"
	"fmt"

	"github.com/spiffe/go-spiffe/v2/bundle/jwtbundle"
	"github.com/spiffe/go-spiffe/v2/svid/jwtsvid"
	"github.com/spiffe/go-spiffe/v2/workloadapi"

	"github.com/esachser/omnimeshcontrol/internal/port/outbound"
)

// ServiceProofVerifier implements outbound.ServiceProofVerifier with the JWT trust
// bundles of a SPIRE agent, which keeps them current as keys rotate.
type ServiceProofVerifier struct {
	bundles jwtbundle.Source
}

var _ outbound.ServiceProofVerifier = (*ServiceProofVerifier)(nil)

// NewServiceProofVerifier returns a verifier that trusts bundles.
func NewServiceProofVerifier(bundles jwtbundle.Source) *ServiceProofVerifier {
	return &ServiceProofVerifier{bundles: bundles}
}

// NewJWTSource connects to the SPIRE Agent Workload API for JWT trust bundles. It
// returns once the first bundles arrive. The caller closes it.
func NewJWTSource(ctx context.Context, agentAddr string) (*workloadapi.JWTSource, error) {
	source, err := workloadapi.NewJWTSource(ctx, workloadapi.WithClientOptions(
		workloadapi.WithAddr(parseAgentAddr(agentAddr)),
	))
	if err != nil {
		return nil, fmt.Errorf("spire jwtsource: %w", err)
	}
	return source, nil
}

// VerifyServiceProof returns the SPIFFE ID token was issued to, after checking its
// signature, expiry and audience.
func (v *ServiceProofVerifier) VerifyServiceProof(_ context.Context, token, audience string) (string, error) {
	svid, err := jwtsvid.ParseAndValidate(token, v.bundles, []string{audience})
	if err != nil {
		return "", fmt.Errorf("verify JWT-SVID: %w", err)
	}
	return svid.ID.String(), nil
}
