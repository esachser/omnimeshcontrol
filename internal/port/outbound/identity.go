// SPDX-License-Identifier: GPL-3.0-or-later

package outbound

import (
	"context"

	"github.com/esachser/omnimeshcontrol/internal/domain/model"
)

// IdentityManager manages SPIFFE workload identities. The default implementation
// integrates with a SPIRE Server to register and deregister workload entries.
type IdentityManager interface {
	// RegisterWorkload registers a SPIFFE identity for a mesh service.
	RegisterWorkload(ctx context.Context, identity model.ServiceIdentity) error
	// DeregisterWorkload removes the SPIFFE identity for a mesh service.
	DeregisterWorkload(ctx context.Context, serviceID model.ServiceID) error
}

// ServiceProofVerifier checks the JWT-SVIDs with which nodes prove the services
// they announce.
type ServiceProofVerifier interface {
	// VerifyServiceProof returns the SPIFFE ID token was issued to, after checking
	// its signature against the trust bundle, its expiry and that it is meant for
	// audience.
	VerifyServiceProof(ctx context.Context, token, audience string) (string, error)
}
