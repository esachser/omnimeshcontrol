// SPDX-License-Identifier: GPL-3.0-or-later

package service

import (
	"errors"
	"net/netip"
	"testing"

	"github.com/esachser/omnimeshcontrol/internal/domain"
)

func TestNewBlockAllocator_Validation(t *testing.T) {
	tests := []struct {
		name    string
		cidr    netip.Prefix
		bits    int
		wantErr bool
	}{
		{"default", netip.MustParsePrefix("100.64.0.0/10"), 20, false},
		{"one block for the whole mesh", netip.MustParsePrefix("10.0.0.0/24"), 24, false},
		{"block larger than the mesh", netip.MustParsePrefix("10.0.0.0/24"), 20, true},
		{"block too small for services", netip.MustParsePrefix("10.0.0.0/24"), 31, true},
		{"IPv6", netip.MustParsePrefix("fd00::/48"), 20, true},
		{"missing CIDR", netip.Prefix{}, 20, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := NewBlockAllocator(tt.cidr, tt.bits)
			if (err != nil) != tt.wantErr {
				t.Fatalf("error = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.wantErr && !errors.Is(err, domain.ErrInvalidCIDR) {
				t.Errorf("error = %v, want %v", err, domain.ErrInvalidCIDR)
			}
		})
	}
}

func TestBlockAllocator_NextBlock(t *testing.T) {
	tests := []struct {
		name string
		mesh string
		bits int
		used []string
		want string // empty means exhausted
	}{
		{"first block", "100.64.0.0/10", 20, nil, "100.64.0.0/20"},
		{"after one block", "100.64.0.0/10", 20, []string{"100.64.0.0/20"}, "100.64.16.0/20"},
		{"fills a gap", "100.64.0.0/10", 20, []string{"100.64.0.0/20", "100.64.32.0/20"}, "100.64.16.0/20"},
		{"skips a small explicit CIDR", "100.64.0.0/10", 20, []string{"100.64.5.0/24"}, "100.64.16.0/20"},
		{"skips a large explicit CIDR", "100.64.0.0/10", 20, []string{"100.64.0.0/12"}, "100.80.0.0/20"},
		{"ignores CIDRs outside the mesh", "100.64.0.0/10", 20, []string{"10.0.0.0/8"}, "100.64.0.0/20"},
		{"mesh CIDR with host bits", "10.0.0.9/16", 24, nil, "10.0.0.0/24"},
		{"whole mesh taken", "100.64.0.0/10", 20, []string{"100.64.0.0/10"}, ""},
		{"all blocks taken", "10.0.0.0/23", 24, []string{"10.0.1.0/24", "10.0.0.0/24"}, ""},
		{"end of the IPv4 range", "255.255.254.0/23", 24, []string{"255.255.254.0/24", "255.255.255.0/24"}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a, err := NewBlockAllocator(netip.MustParsePrefix(tt.mesh), tt.bits)
			if err != nil {
				t.Fatalf("NewBlockAllocator() error = %v", err)
			}
			var used []netip.Prefix
			for _, u := range tt.used {
				used = append(used, netip.MustParsePrefix(u))
			}
			got, err := a.NextBlock(used)
			if tt.want == "" {
				if !errors.Is(err, domain.ErrCIDRExhausted) {
					t.Fatalf("NextBlock() = %v, %v, want %v", got, err, domain.ErrCIDRExhausted)
				}
				return
			}
			if err != nil || got.String() != tt.want {
				t.Fatalf("NextBlock() = %v, %v, want %s", got, err, tt.want)
			}
		})
	}
}
