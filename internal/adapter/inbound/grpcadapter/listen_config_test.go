// SPDX-License-Identifier: GPL-3.0-or-later

package grpcadapter

import (
	"errors"
	"testing"
)

func TestListenConfig_Validate(t *testing.T) {
	tests := []struct {
		name    string
		config  ListenConfig
		wantErr bool
	}{
		{"defaults", ListenConfig{DefaultControlAddr, DefaultAgentAddr, false}, false},
		{"defaults with mTLS", ListenConfig{DefaultControlAddr, DefaultAgentAddr, true}, false},
		{"shared without mTLS", ListenConfig{":9090", ":9090", false}, false},
		{"shared with mTLS", ListenConfig{":9090", ":9090", true}, true},
		{"shared loopback with mTLS", ListenConfig{"127.0.0.1:9090", "127.0.0.1:9090", true}, true},
		{"same port, agent on every interface, mTLS", ListenConfig{"127.0.0.1:9091", ":9091", true}, true},
		{"same port, admin on every interface, mTLS", ListenConfig{"0.0.0.0:9091", "10.0.0.5:9091", true}, true},
		{"same port, every IPv6 interface, mTLS", ListenConfig{"[::]:9091", "10.0.0.5:9091", true}, true},
		{"overlap without mTLS", ListenConfig{"127.0.0.1:9091", ":9091", false}, true},
		{"same port on different addresses", ListenConfig{"127.0.0.1:9091", "10.0.0.5:9091", true}, false},
		{"system-chosen ports", ListenConfig{"127.0.0.1:0", ":0", true}, false},
		{"admin address without a port", ListenConfig{"127.0.0.1", ":9091", false}, true},
		{"agent address with a bad port", ListenConfig{"127.0.0.1:9090", ":99999", false}, true},
		{"empty admin address", ListenConfig{"", ":9091", false}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.config.Validate()
			if (err != nil) != tt.wantErr {
				t.Fatalf("Validate() error = %v, wantErr %v", err, tt.wantErr)
			}
			if err != nil && !errors.Is(err, ErrListenConfig) {
				t.Errorf("Validate() error = %v, want it to wrap ErrListenConfig", err)
			}
		})
	}
}

func TestListenConfig_ControlExposed(t *testing.T) {
	tests := map[string]bool{
		DefaultControlAddr:        false,
		"127.0.0.2:9090":          false,
		"localhost:9090":          false,
		"[::1]:9090":              false,
		"[::ffff:127.0.0.1]:9090": false,
		":9090":                   true,
		"0.0.0.0:9090":            true,
		"[::]:9090":               true,
		"10.0.0.5:9090":           true,
		"control.example:9090":    true,
		"not an address":          true,
	}
	for addr, want := range tests {
		t.Run(addr, func(t *testing.T) {
			if got := (ListenConfig{ControlAddr: addr}).ControlExposed(); got != want {
				t.Errorf("ControlExposed(%q) = %v, want %v", addr, got, want)
			}
		})
	}
}
