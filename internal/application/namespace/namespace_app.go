// SPDX-License-Identifier: GPL-3.0-or-later

package namespace

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"slices"

	"github.com/esachser/omnimeshcontrol/internal/application/mapper"
	"github.com/esachser/omnimeshcontrol/internal/application/telemetry"
	"github.com/esachser/omnimeshcontrol/internal/domain"
	"github.com/esachser/omnimeshcontrol/internal/domain/model"
	"github.com/esachser/omnimeshcontrol/internal/domain/service"
	"github.com/esachser/omnimeshcontrol/internal/port/inbound"
	"github.com/esachser/omnimeshcontrol/internal/port/outbound"
)

// NamespaceAppService implements the NamespaceManager inbound port.
type NamespaceAppService struct {
	resources outbound.ResourceStore
	prefixes  *prefixRegistry
	logger    *slog.Logger
	metrics   outbound.MetricsRecorder
	tracer    outbound.TraceExporter
}

// NewNamespaceAppService creates a new NamespaceAppService.
// blocks supplies the address block of a namespace created without an explicit CIDR.
func NewNamespaceAppService(resources outbound.ResourceStore, blocks *service.BlockAllocator, logger *slog.Logger) *NamespaceAppService {
	if logger == nil {
		logger = slog.Default()
	}
	return &NamespaceAppService{
		resources: resources,
		prefixes:  &prefixRegistry{resources: resources, blocks: blocks},
		logger:    logger,
		metrics:   telemetry.NoopMetricsRecorder{},
		tracer:    telemetry.NoopTraceExporter{},
	}
}

// SetTelemetry injects optional metrics and tracing ports.
func (s *NamespaceAppService) SetTelemetry(metrics outbound.MetricsRecorder, tracer outbound.TraceExporter) {
	s.metrics = telemetry.EnsureMetrics(metrics)
	s.tracer = telemetry.EnsureTracer(tracer)
}

// Apply creates or updates a namespace.
func (s *NamespaceAppService) Apply(ctx context.Context, namespace *model.Namespace) error {
	ctx, span := s.tracer.StartSpan(ctx, "NamespaceAppService.Apply", map[string]string{
		"omnimesh.namespace": namespace.Name,
	})
	defer span.End()

	if namespace.Name == "" {
		err := fmt.Errorf("namespace apply: %w: name is required", domain.ErrInvalidName)
		span.SetError(err)
		return err
	}

	key := "core.omnimesh.io/v1/Namespace/" + namespace.Name

	// Check if namespace already exists (for CIDR immutability).
	var current []netip.Prefix
	existingResource, err := s.resources.Get(ctx, key)
	if err == nil {
		// Namespace exists — enforce CIDR immutability.
		existing, mapErr := mapper.ResourceToNamespace(existingResource)
		if mapErr != nil {
			return fmt.Errorf("namespace apply: %w", mapErr)
		}

		if existing.CIDR.IsValid() && namespace.CIDR.IsValid() && existing.CIDR != namespace.CIDR {
			return fmt.Errorf("namespace apply %q: CIDR cannot be changed after creation (current: %s, requested: %s)",
				namespace.Name, existing.CIDR, namespace.CIDR)
		}
		// Preserve existing CIDR on update if not specified.
		if !namespace.CIDR.IsValid() {
			namespace.CIDR = existing.CIDR
		}
		current = namespacePrefixes(existing)
	} else if !errors.Is(err, domain.ErrResourceNotFound) {
		err = fmt.Errorf("namespace apply: %w", err)
		span.SetError(err)
		return err
	}

	// Reserve new prefixes before storing the namespace, so that a crash in between
	// leaves an unused reservation and never an overlap.
	wanted := namespacePrefixes(namespace)
	if len(wanted) == 0 || !slices.Equal(wanted, current) {
		added := slices.DeleteFunc(slices.Clone(wanted), func(p netip.Prefix) bool {
			return slices.Contains(current, p)
		})
		cidr, err := s.prefixes.reserve(ctx, namespace.Name, wanted, added)
		if err != nil {
			err = fmt.Errorf("namespace apply %q: %w", namespace.Name, err)
			span.SetError(err)
			return err
		}
		if !namespace.CIDR.IsValid() {
			namespace.CIDR = cidr
		}
	}

	if _, err := s.resources.Put(ctx, key, mapper.NamespaceToResource(namespace)); err != nil {
		return fmt.Errorf("namespace apply: %w", err)
	}

	s.logger.Info("namespace applied",
		"name", namespace.Name,
		"isolation", namespace.Isolation,
		"cidr", namespace.CIDR,
	)
	return nil
}

// Get retrieves a namespace by name.
func (s *NamespaceAppService) Get(ctx context.Context, name string) (*model.Namespace, error) {
	key := "core.omnimesh.io/v1/Namespace/" + name
	resource, err := s.resources.Get(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("namespace get: %w", domain.ErrNamespaceNotFound)
	}
	return mapper.ResourceToNamespace(resource)
}

// List returns all namespaces.
func (s *NamespaceAppService) List(ctx context.Context) ([]*model.Namespace, error) {
	resources, err := s.resources.List(ctx, "core.omnimesh.io/v1/Namespace/")
	if err != nil {
		return nil, fmt.Errorf("namespace list: %w", err)
	}

	namespaces := make([]*model.Namespace, 0, len(resources))
	for _, r := range resources {
		ns, err := mapper.ResourceToNamespace(r)
		if err != nil {
			s.logger.Warn("skipping invalid namespace resource", "error", err)
			continue
		}
		namespaces = append(namespaces, ns)
	}
	return namespaces, nil
}

// Delete removes a namespace.
func (s *NamespaceAppService) Delete(ctx context.Context, name string, force bool) error {
	ctx, span := s.tracer.StartSpan(ctx, "NamespaceAppService.Delete", map[string]string{
		"omnimesh.namespace": name,
	})
	defer span.End()

	if !force {
		// Check namespace is empty (no services).
		svcPrefix := fmt.Sprintf("core.omnimesh.io/v1/Service/%s/", name)
		services, err := s.resources.List(ctx, svcPrefix)
		if err != nil {
			err = fmt.Errorf("namespace delete: %w", err)
			span.SetError(err)
			return err
		}
		if len(services) > 0 {
			err = fmt.Errorf("namespace delete %q: %w (contains %d service(s))",
				name, domain.ErrNamespaceNotEmpty, len(services))
			span.SetError(err)
			return err
		}
	}

	key := "core.omnimesh.io/v1/Namespace/" + name
	if err := s.resources.Delete(ctx, key); err != nil {
		err = fmt.Errorf("namespace delete: %w", err)
		span.SetError(err)
		return err
	}

	// A forced deletion can leave services that still hold addresses, so in that case
	// the prefixes stay reserved until a namespace with the same name is deleted empty.
	if !force {
		if err := s.prefixes.release(ctx, name); err != nil {
			s.logger.Warn("namespace deleted, but its address block stays reserved", "name", name, "error", err)
		}
	}

	s.logger.Info("namespace deleted", "name", name, "force", force)
	return nil
}

// Compile-time interface check.
var _ inbound.NamespaceManager = (*NamespaceAppService)(nil)
