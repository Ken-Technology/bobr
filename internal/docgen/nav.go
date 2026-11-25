// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package docgen

import (
	"fmt"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

// nav is docs/nav.yaml, the docs map (docs/README.md). internal/doclint reads it too, but keeps its reader
// to itself; problems in the file are the lint's to report, so this reads only what llms.txt needs.
type nav struct {
	Sections []string  `yaml:"sections"`
	Pages    []navPage `yaml:"pages"`
}

// navPage is one line of nav.yaml's pages.
type navPage struct {
	Path    string `yaml:"path"` // relative to docs/
	Section string `yaml:"section"`
	Title   string `yaml:"title"`
	Owner   string `yaml:"owner"`
}

// readNav reads root/docs/nav.yaml.
func readNav(root string) (nav, error) {
	var n nav
	data, err := os.ReadFile(filepath.Join(root, "docs", "nav.yaml"))
	if err != nil {
		return n, fmt.Errorf("docgen: %w", err)
	}
	if err := yaml.Unmarshal(data, &n); err != nil {
		return n, fmt.Errorf("docgen: docs/nav.yaml: %w", err)
	}
	return n, nil
}
