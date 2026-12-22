// SPDX-License-Identifier: GPL-3.0-or-later

package grpcadapter

import (
	"context"
	"errors"
	"fmt"

	omnimeshv1 "github.com/esachser/omnimeshcontrol/api/gen/omnimesh/v1"
	"github.com/esachser/omnimeshcontrol/internal/domain"
	"github.com/esachser/omnimeshcontrol/internal/domain/model"
)

// provenServices returns the services of announced that nodeID may serve: those with
// a valid SPIFFE JWT-SVID of the service, with this node as audience (JWT-SVID section 3.2,
// and our rfcs/rfc-0007). The others are logged and counted, and
// do not affect the rest. Without node identities (SPIRE disabled), all are returned.
func (s *AgentServer) provenServices(ctx context.Context, nodeID string, announced []*omnimeshv1.NodeServiceInfo) []*omnimeshv1.NodeServiceInfo {
	if s.nodeIdentity == nil {
		return announced
	}
	proven := make([]*omnimeshv1.NodeServiceInfo, 0, len(announced))
	for _, svc := range announced {
		if err := s.verifyServiceProof(ctx, nodeID, svc); err != nil {
			s.logger.Warn("announced service refused, no route is given to it",
				"nodeID", nodeID, "namespace", svc.GetNamespace(), "service", svc.GetName(), "id", svc.GetId(), "error", err)
			s.metrics.IncrCounter(ctx, model.MetricCPIdentityUnprovenServicesTotal, map[string]string{"node_id": nodeID})
			continue
		}
		proven = append(proven, svc)
	}
	return proven
}

func (s *AgentServer) verifyServiceProof(ctx context.Context, nodeID string, svc *omnimeshv1.NodeServiceInfo) error {
	if svc.GetIdentityToken() == "" {
		return fmt.Errorf("%w: no token", domain.ErrServiceNotProven)
	}
	if s.serviceProofs == nil {
		return fmt.Errorf("%w: no verifier is configured", domain.ErrServiceNotProven)
	}
	nodeSPIFFEID, err := s.nodeIdentity.ExpectedID(nodeID)
	if err != nil {
		return err
	}
	got, err := s.serviceProofs.VerifyServiceProof(ctx, svc.GetIdentityToken(), model.ServiceProofAudience(nodeSPIFFEID))
	if err != nil {
		return fmt.Errorf("%w: %w", domain.ErrServiceNotProven, err)
	}
	want := model.ServiceSPIFFEID(s.nodeIdentity.TrustDomain(), model.ServiceID{Namespace: svc.GetNamespace(), Name: svc.GetName()})
	if got != want {
		return fmt.Errorf("%w: the token is of %q, want %q", domain.ErrServiceNotProven, got, want)
	}
	return nil
}

// removeUnprovenRoutes deletes the routes nodeID has from an earlier stream, except
// those of the services it proved now. Without it, a route would outlive the right to
// serve the service for as long as the node stays connected.
func (s *AgentServer) removeUnprovenRoutes(ctx context.Context, nodeID string, proven []*omnimeshv1.NodeServiceInfo) error {
	if s.nodeIdentity == nil {
		return nil
	}
	type routeKey struct{ namespace, service, name string }
	keep := make(map[routeKey]bool, len(proven))
	for _, svc := range proven {
		keep[routeKey{svc.GetNamespace(), svc.GetName(), svc.GetId()}] = true
	}
	routes, err := s.routeManager.ListByNode(ctx, nodeID)
	if err != nil {
		return err
	}
	var errs []error
	for _, r := range routes {
		if keep[routeKey{r.Namespace, r.TargetService, r.Name}] {
			continue
		}
		if err := s.routeManager.Delete(ctx, r.Namespace, r.Name, r.TargetService, nodeID); err != nil && !errors.Is(err, domain.ErrResourceNotFound) {
			errs = append(errs, err)
			continue
		}
		s.logger.Info("route of an earlier stream removed, its service is not proven",
			"nodeID", nodeID, "namespace", r.Namespace, "service", r.TargetService, "id", r.Name)
	}
	return errors.Join(errs...)
}
