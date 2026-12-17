// SPDX-License-Identifier: GPL-3.0-or-later

package grpcadapter

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
)

// DefaultControlAddr is the default address of the admin API. It is a loopback
// address because the admin API has no TLS or authentication yet.
const DefaultControlAddr = "127.0.0.1:9090"

// DefaultAgentAddr is the default address of the agent API. Agents connect from
// other machines, so it covers every interface.
const DefaultAgentAddr = ":9091"

// ErrListenConfig is returned when the two gRPC addresses cannot be used safely.
var ErrListenConfig = errors.New("invalid gRPC listen configuration")

// ListenConfig holds the addresses of the admin and agent gRPC servers.
type ListenConfig struct {
	// ControlAddr is the address of the admin API, which omnimeshctl uses.
	ControlAddr string
	// AgentAddr is the address of the API that data plane agents use.
	AgentAddr string
	// AgentTLS reports whether the agent API requires mTLS.
	AgentTLS bool
}

// SharedListener reports whether both APIs are served from one listener.
func (c ListenConfig) SharedListener() bool {
	return c.ControlAddr == c.AgentAddr
}

// ControlExposed reports whether other machines may be able to reach the admin
// API. A host name other than localhost counts as exposed.
func (c ListenConfig) ControlExposed() bool {
	host, _, err := net.SplitHostPort(c.ControlAddr)
	if err != nil {
		return true
	}
	if host == "localhost" {
		return false
	}
	ip, err := netip.ParseAddr(host)
	return err != nil || !ip.Unmap().IsLoopback()
}

// Validate checks both addresses. It rejects a shared address when the agent API
// requires mTLS, because the admin API does not have it and the agent API would
// silently lose it.
func (c ListenConfig) Validate() error {
	controlHost, controlPort, err := splitListenAddr(c.ControlAddr)
	if err != nil {
		return fmt.Errorf("%w: admin API: %w", ErrListenConfig, err)
	}
	agentHost, agentPort, err := splitListenAddr(c.AgentAddr)
	if err != nil {
		return fmt.Errorf("%w: agent API: %w", ErrListenConfig, err)
	}

	// Port 0 asks the system for a free port, so two of them never collide.
	samePort := controlPort == agentPort && controlPort != 0
	overlap := samePort && (controlHost == agentHost || isWildcard(controlHost) || isWildcard(agentHost))
	switch {
	case c.AgentTLS && (overlap || c.SharedListener()):
		return fmt.Errorf("%w: the admin API (%s) and the agent API (%s) share an address, but only the agent API uses mTLS; use different ports",
			ErrListenConfig, c.ControlAddr, c.AgentAddr)
	case overlap && !c.SharedListener():
		return fmt.Errorf("%w: the admin API (%s) and the agent API (%s) overlap; use different ports, or the same address for both",
			ErrListenConfig, c.ControlAddr, c.AgentAddr)
	}
	return nil
}

func splitListenAddr(addr string) (host string, port int, err error) {
	host, service, err := net.SplitHostPort(addr)
	if err != nil {
		return "", 0, err
	}
	port, err = net.LookupPort("tcp", service)
	if err != nil {
		return "", 0, fmt.Errorf("address %s: %w", addr, err)
	}
	return host, port, nil
}

func isWildcard(host string) bool {
	if host == "" {
		return true
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.IsUnspecified()
}
