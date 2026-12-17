// SPDX-License-Identifier: GPL-3.0-or-later

package service

import (
	"encoding/binary"
	"fmt"
	"net/netip"

	"github.com/esachser/omnimeshcontrol/internal/domain"
)

// maxBlockBits is the longest block prefix that still leaves room for services.
const maxBlockBits = 30

// BlockAllocator divides the mesh CIDR into equal blocks, one for each namespace
// that does not choose its own CIDR. It is stateless: callers pass the prefixes
// that are already taken.
type BlockAllocator struct {
	meshCIDR  netip.Prefix
	blockBits int
}

// NewBlockAllocator creates a BlockAllocator that hands out blocks of the given
// prefix length from meshCIDR, for example /20 blocks from 100.64.0.0/10.
func NewBlockAllocator(meshCIDR netip.Prefix, blockBits int) (*BlockAllocator, error) {
	if !meshCIDR.IsValid() || !meshCIDR.Addr().Is4() {
		return nil, fmt.Errorf("block allocator: %w: mesh CIDR %q must be IPv4", domain.ErrInvalidCIDR, meshCIDR)
	}
	if blockBits < meshCIDR.Bits() || blockBits > maxBlockBits {
		return nil, fmt.Errorf("block allocator: %w: namespace block /%d must be between /%d (the mesh CIDR) and /%d",
			domain.ErrInvalidCIDR, blockBits, meshCIDR.Bits(), maxBlockBits)
	}
	return &BlockAllocator{meshCIDR: meshCIDR.Masked(), blockBits: blockBits}, nil
}

// NextBlock returns the lowest block that does not overlap any prefix in used.
// It returns domain.ErrCIDRExhausted when no block is free.
func (a *BlockAllocator) NextBlock(used []netip.Prefix) (netip.Prefix, error) {
	blockSize := uint64(1) << (32 - a.blockBits)
	start := addrToUint(a.meshCIDR.Addr())
	end := start + uint64(1)<<(32-a.meshCIDR.Bits())

	for start < end {
		block := netip.PrefixFrom(uintToAddr(start), a.blockBits)
		taken, overlaps := firstOverlap(block, used)
		if !overlaps {
			return block, nil
		}
		// Continue after whichever is larger: this block or the prefix in its way.
		next := start + blockSize
		if taken.Bits() < a.blockBits {
			next = addrToUint(taken.Masked().Addr()) + uint64(1)<<(32-taken.Bits())
		}
		start = next
	}
	return netip.Prefix{}, fmt.Errorf("block allocator: %w: no free /%d block in %s",
		domain.ErrCIDRExhausted, a.blockBits, a.meshCIDR)
}

func firstOverlap(prefix netip.Prefix, others []netip.Prefix) (netip.Prefix, bool) {
	for _, other := range others {
		if prefix.Overlaps(other) {
			return other, true
		}
	}
	return netip.Prefix{}, false
}

func addrToUint(addr netip.Addr) uint64 {
	b := addr.As4()
	return uint64(binary.BigEndian.Uint32(b[:]))
}

func uintToAddr(v uint64) netip.Addr {
	var b [4]byte
	binary.BigEndian.PutUint32(b[:], uint32(v))
	return netip.AddrFrom4(b)
}
