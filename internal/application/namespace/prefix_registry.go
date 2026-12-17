// SPDX-License-Identifier: GPL-3.0-or-later

package namespace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"slices"

	"github.com/esachser/omnimeshcontrol/internal/application/mapper"
	"github.com/esachser/omnimeshcontrol/internal/domain"
	"github.com/esachser/omnimeshcontrol/internal/domain/model"
	"github.com/esachser/omnimeshcontrol/internal/domain/service"
	"github.com/esachser/omnimeshcontrol/internal/port/outbound"
)

// prefixRegistryKey holds the prefixes reserved by every namespace in one record.
// Because there is one record, a compare-and-put on it makes reservations atomic
// across control plane instances.
const prefixRegistryKey = "ipam.omnimesh.io/v1/NamespacePrefixes/mesh"

// prefixTable maps a namespace name to the prefixes it reserved.
type prefixTable map[string][]netip.Prefix

// prefixRegistry reserves address prefixes for namespaces, so that no two overlap.
type prefixRegistry struct {
	resources outbound.ResourceStore
	blocks    *service.BlockAllocator
}

// reserve records prefixes as owned by the namespace and returns its CIDR.
// Only the prefixes in added are checked for overlaps, so that a namespace created
// before this check existed can still be updated. When prefixes is empty, the
// namespace keeps the block it already reserved or receives a free one.
func (r *prefixRegistry) reserve(ctx context.Context, name string, prefixes, added []netip.Prefix) (netip.Prefix, error) {
	var cidr netip.Prefix
	err := r.update(ctx, func(table prefixTable) (bool, error) {
		others, err := r.takenByOthers(ctx, table, name)
		if err != nil {
			return false, err
		}

		wanted := prefixes
		if len(wanted) == 0 {
			wanted = table[name]
			if len(wanted) == 0 || findOverlap(wanted, others) != nil {
				block, err := r.nextBlock(others)
				if err != nil {
					return false, err
				}
				wanted = []netip.Prefix{block}
			}
		} else if err := findOverlap(added, others); err != nil {
			return false, err
		}

		cidr = wanted[0]
		if slices.Equal(table[name], wanted) {
			return false, nil
		}
		table[name] = wanted
		return true, nil
	})
	return cidr, err
}

// release frees the prefixes reserved by the namespace.
func (r *prefixRegistry) release(ctx context.Context, name string) error {
	return r.update(ctx, func(table prefixTable) (bool, error) {
		if _, ok := table[name]; !ok {
			return false, nil
		}
		delete(table, name)
		return true, nil
	})
}

// update applies change to the stored table and repeats it when another instance
// wrote first. change reports whether there is something to store.
func (r *prefixRegistry) update(ctx context.Context, change func(prefixTable) (bool, error)) error {
	for {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("prefix registry: %w", err)
		}
		table, revision, err := r.load(ctx)
		if err != nil {
			return err
		}
		changed, err := change(table)
		if err != nil || !changed {
			return err
		}

		spec, err := json.Marshal(table)
		if err != nil {
			return fmt.Errorf("prefix registry: marshal: %w", err)
		}
		_, err = r.resources.CompareAndPut(ctx, prefixRegistryKey, revision, &model.Resource{
			APIVersion: "ipam.omnimesh.io/v1",
			Kind:       "NamespacePrefixes",
			Metadata:   model.ResourceMetadata{Name: "mesh"},
			Spec:       spec,
		})
		if errors.Is(err, domain.ErrRevisionConflict) {
			continue
		}
		if err != nil {
			return fmt.Errorf("prefix registry: store: %w", err)
		}
		return nil
	}
}

// load returns the stored table and its revision, which is 0 when none exists yet.
func (r *prefixRegistry) load(ctx context.Context) (prefixTable, int64, error) {
	table := make(prefixTable)
	resource, err := r.resources.Get(ctx, prefixRegistryKey)
	if errors.Is(err, domain.ErrResourceNotFound) {
		return table, 0, nil
	}
	if err != nil {
		return nil, 0, fmt.Errorf("prefix registry: load: %w", err)
	}
	if err := json.Unmarshal(resource.Spec, &table); err != nil {
		return nil, 0, fmt.Errorf("prefix registry: unmarshal: %w", err)
	}
	return table, resource.Metadata.Revision, nil
}

// takenByOthers returns the prefixes of all other namespaces. It also reads the
// namespaces themselves, because older ones are not in the table.
func (r *prefixRegistry) takenByOthers(ctx context.Context, table prefixTable, name string) (prefixTable, error) {
	others := make(prefixTable, len(table))
	for owner, prefixes := range table {
		if owner != name {
			others[owner] = slices.Clone(prefixes)
		}
	}

	resources, err := r.resources.List(ctx, namespaceResourcePrefix)
	if err != nil {
		return nil, fmt.Errorf("prefix registry: list namespaces: %w", err)
	}
	for _, resource := range resources {
		ns, err := mapper.ResourceToNamespace(resource)
		if err != nil {
			// Its addresses are unknown, so a safe answer is not possible.
			return nil, fmt.Errorf("prefix registry: namespace %q: %w", resource.Metadata.Name, err)
		}
		if ns.Name != name {
			others[ns.Name] = append(others[ns.Name], namespacePrefixes(ns)...)
		}
	}
	return others, nil
}

func (r *prefixRegistry) nextBlock(others prefixTable) (netip.Prefix, error) {
	var (
		used         []netip.Prefix
		largest      netip.Prefix
		largestOwner string
	)
	for owner, prefixes := range others {
		for _, prefix := range prefixes {
			used = append(used, prefix)
			if !largest.IsValid() || prefix.Bits() < largest.Bits() {
				largest, largestOwner = prefix, owner
			}
		}
	}
	block, err := r.blocks.NextBlock(used)
	if errors.Is(err, domain.ErrCIDRExhausted) && largest.IsValid() {
		// Before blocks existed, one namespace could receive the whole mesh CIDR.
		return netip.Prefix{}, fmt.Errorf("%w (the largest prefix in use is %s, of namespace %q)", err, largest, largestOwner)
	}
	return block, err
}

// findOverlap returns domain.ErrCIDROverlap, naming both sides, when any of the
// prefixes overlaps one that belongs to another namespace.
func findOverlap(prefixes []netip.Prefix, others prefixTable) error {
	for owner, taken := range others {
		for _, other := range taken {
			for _, prefix := range prefixes {
				if prefix.Overlaps(other) {
					return fmt.Errorf("%w: %s overlaps %s of namespace %q", domain.ErrCIDROverlap, prefix, other, owner)
				}
			}
		}
	}
	return nil
}

// namespacePrefixes returns the CIDR of the namespace, when set, followed by its
// other subnets, without repetition.
func namespacePrefixes(ns *model.Namespace) []netip.Prefix {
	var prefixes []netip.Prefix
	if ns.CIDR.IsValid() {
		prefixes = append(prefixes, ns.CIDR)
	}
	for _, subnet := range ns.Subnets {
		if subnet.IsValid() && !slices.Contains(prefixes, subnet) {
			prefixes = append(prefixes, subnet)
		}
	}
	return prefixes
}
