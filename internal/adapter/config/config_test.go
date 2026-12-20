// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"errors"
	"io/fs"
	"testing"
)

func TestLoad(t *testing.T) {
	files := map[string]string{
		"custom.yaml":  "nodeIdentity:\n  spiffeIdTemplate: spiffe://{trust_domain}/agents/{node_id}\n",
		"empty.yaml":   "",
		"typo.yaml":    "nodeIdentity:\n  spiffeIDTemplat: spiffe://{trust_domain}/agents/{node_id}\n",
		"invalid.yaml": "nodeIdentity:\n  spiffeIdTemplate: spiffe://{trust_domain}/agents\n",
	}
	readFile := func(path string) ([]byte, error) {
		data, ok := files[path]
		if !ok {
			return nil, fs.ErrNotExist
		}
		return []byte(data), nil
	}
	tests := []struct {
		name    string
		env     map[string]string
		want    string
		wantErr bool
	}{
		{"nothing set uses the default", nil, "", false},
		{"from the file", map[string]string{EnvConfigFile: "custom.yaml"}, "spiffe://{trust_domain}/agents/{node_id}", false},
		{"empty file", map[string]string{EnvConfigFile: "empty.yaml"}, "", false},
		{"environment overrides the file", map[string]string{
			EnvConfigFile:           "custom.yaml",
			EnvNodeSPIFFEIDTemplate: "spiffe://{trust_domain}/nodes/{node_id}",
		}, "spiffe://{trust_domain}/nodes/{node_id}", false},
		{"environment only", map[string]string{EnvNodeSPIFFEIDTemplate: "spiffe://{trust_domain}/nodes/{node_id}"}, "spiffe://{trust_domain}/nodes/{node_id}", false},
		{"missing file", map[string]string{EnvConfigFile: "missing.yaml"}, "", true},
		{"misspelt key", map[string]string{EnvConfigFile: "typo.yaml"}, "", true},
		{"invalid template in the file", map[string]string{EnvConfigFile: "invalid.yaml"}, "", true},
		{"invalid template in the environment", map[string]string{EnvNodeSPIFFEIDTemplate: "https://{node_id}"}, "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := load(func(k string) string { return tt.env[k] }, readFile)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("load() = %+v, want an error", cfg)
				}
				if tt.name == "missing file" && !errors.Is(err, fs.ErrNotExist) {
					t.Errorf("err = %v, want fs.ErrNotExist", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("load() error = %v", err)
			}
			if cfg.NodeIdentity.SPIFFEIDTemplate != tt.want {
				t.Errorf("template = %q, want %q", cfg.NodeIdentity.SPIFFEIDTemplate, tt.want)
			}
		})
	}
}
