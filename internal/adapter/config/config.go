// SPDX-License-Identifier: GPL-3.0-or-later

// Package config loads the control plane's configuration in the adapter layer:
// an optional YAML file, then environment variables that override it. The result
// is validated once at startup and injected by cmd/omnimeshcontrol.
//
// Only some settings are here so far. The others are still read from the
// environment in main.go; moving them is roadmap task E16-10.
package config

import (
	"fmt"
	"os"
	"strings"

	"sigs.k8s.io/yaml"

	"github.com/esachser/omnimeshcontrol/internal/domain/model"
)

const (
	// EnvConfigFile names the YAML configuration file.
	EnvConfigFile = "OMNIMESH_CONFIG"
	// EnvNodeSPIFFEIDTemplate overrides nodeIdentity.spiffeIdTemplate.
	EnvNodeSPIFFEIDTemplate = "OMNIMESH_NODE_SPIFFE_ID_TEMPLATE"
)

// Config is the control plane configuration loaded by this package.
type Config struct {
	// NodeIdentity defines the SPIFFE ID each node's agent must present (RFC-0007).
	NodeIdentity NodeIdentityConfig `json:"nodeIdentity"`
}

// NodeIdentityConfig configures node identities.
type NodeIdentityConfig struct {
	// SPIFFEIDTemplate uses {trust_domain} and {node_id}. Empty means
	// model.DefaultNodeIdentityTemplate.
	SPIFFEIDTemplate string `json:"spiffeIdTemplate,omitempty"`
}

// Load reads the file named by OMNIMESH_CONFIG, if set, applies environment
// overrides, and validates the result.
func Load() (Config, error) {
	return load(os.Getenv, os.ReadFile)
}

func load(getenv func(string) string, readFile func(string) ([]byte, error)) (Config, error) {
	var cfg Config
	if path := strings.TrimSpace(getenv(EnvConfigFile)); path != "" {
		data, err := readFile(path)
		if err != nil {
			return Config{}, fmt.Errorf("config: read %q: %w", path, err)
		}
		// Strict, so that a misspelt key is an error instead of a silent default.
		if err := yaml.UnmarshalStrict(data, &cfg); err != nil {
			return Config{}, fmt.Errorf("config: parse %q: %w", path, err)
		}
	}
	if v := strings.TrimSpace(getenv(EnvNodeSPIFFEIDTemplate)); v != "" {
		cfg.NodeIdentity.SPIFFEIDTemplate = v
	}
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// Validate checks the configuration.
func (c Config) Validate() error {
	// The trust domain is only known later; any valid one checks the template.
	if _, err := model.NewNodeIdentity(c.NodeIdentity.SPIFFEIDTemplate, "example.org"); err != nil {
		return fmt.Errorf("config: nodeIdentity.spiffeIdTemplate: %w", err)
	}
	return nil
}
