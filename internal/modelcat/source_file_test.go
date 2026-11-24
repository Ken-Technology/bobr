// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/core"
)

// demoFile reads one of the demo catalogs in testdata/catalog.
func demoFile(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "catalog", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// fileService is a service whose BOBR_CATALOG_DIR is dir.
func fileService(t *testing.T, dir string) *Service {
	t.Helper()
	s, _ := newTestService(t)
	s.cfg = config.Config{CatalogDir: dir}
	return s
}

func TestFileSourceStaysInDir(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "catalog")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(root, "x.yaml")
	if err := os.WriteFile(outside, demoFile(t, "demo-v1.yaml"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "link.yaml")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "demo.yaml"), demoFile(t, "demo-v1.yaml"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := fileService(t, dir)
	for _, loc := range []string{"../x.yaml", "link.yaml", "sub/../../x.yaml", outside} {
		_, err := (&fileSource{s: s, name: "demo", location: loc}).Fetch(context.Background(), core.SourceState{})
		if !errors.Is(err, core.ErrInvalid) || !strings.Contains(err.Error(), "leaves BOBR_CATALOG_DIR") {
			t.Errorf("location %s: %v, want refused as leaving BOBR_CATALOG_DIR", loc, err)
		}
	}
	if _, err := (&fileSource{s: s, name: "demo", location: "demo.yaml"}).Fetch(context.Background(), core.SourceState{}); err != nil {
		t.Fatalf("a file inside the folder: %v", err)
	}
	_, err := (&fileSource{s: fileService(t, ""), name: "demo", location: "demo.yaml"}).Fetch(context.Background(), core.SourceState{})
	if !errors.Is(err, core.ErrInvalid) || !strings.Contains(err.Error(), "BOBR_CATALOG_DIR is not set") {
		t.Errorf("BOBR_CATALOG_DIR unset: %v", err)
	}
}

func TestFileSourceParsesDemo(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "demo.yaml"), demoFile(t, "demo-v1.yaml"), 0o644); err != nil {
		t.Fatal(err)
	}
	src := &fileSource{s: fileService(t, dir), name: "demo", location: "demo.yaml"}
	b, err := src.Fetch(context.Background(), core.SourceState{})
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Models) != 2 || len(b.Offers) != 4 || b.URL != "file:demo.yaml" || len(b.SHA256) != 64 || b.ETag != b.SHA256 {
		t.Fatalf("batch: %d models, %d offers, URL %q, sha %q, etag %q", len(b.Models), len(b.Offers), b.URL, b.SHA256, b.ETag)
	}
	if m := b.Models[1]; m.ID != "acme/swift-2" || m.Lab != "acme" || m.Name != "swift-2" || m.Family != "acme/swift" ||
		m.ReleaseDate != "2026-06-01" || m.Status != "ga" || m.Source != "file" {
		t.Errorf("model 1 = %+v", m)
	}
	for _, o := range b.Offers {
		if o.LinkedBy != "file" || o.Price.SourceURL != "https://example.com/acme/catalog" || o.Price.AsOf != "2026-11-20" ||
			o.ContextWindow != 128000 || o.Capabilities.ContextWindow != 128000 || o.Status != "ga" {
			t.Errorf("offer %+v", o)
		}
		if o.ProviderModel == "swift-2" && (o.Price.Input != 2 || o.Price.Output != 8 || o.ModelID != "acme/swift-2") {
			t.Errorf("swift-2 offer %+v, want input 2 and output 8 on acme/swift-2", o)
		}
	}
	again, err := src.Fetch(context.Background(), core.SourceState{ETag: b.ETag})
	if err != nil || !again.NotModified {
		t.Errorf("the same file again: %+v %v, want not modified", again, err)
	}

	v6, err := parseCatalogFile(demoFile(t, "demo-v6.yaml"), now)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range v6.Offers {
		if o.ProviderModel == "swift-2" && (o.RetiresAt != "2026-12-10" || o.Successor != "acme/swift-3") {
			t.Errorf("demo-v6 %s/swift-2: retires %q, successor %q; want 20 days after 2026-11-20", o.Provider, o.RetiresAt, o.Successor)
		}
	}

	v1 := string(demoFile(t, "demo-v1.yaml"))
	for _, c := range []struct{ name, data, want string }{
		{"unknown field", strings.Replace(v1, "status: ga\n", "status: ga\n    colour: blue\n", 1), "models[0].colour: unknown field"},
		{"unknown offer field", strings.Replace(v1, "id: swift-1\n", "id: swift-1\n        region: north\n", 1),
			"models[0].offers[0].region: unknown field"},
		{"wrong type", strings.Replace(v1, "max_output: 8192", "max_output: lots", 1), "models[0].offers[0].max_output: cannot unmarshal !!str `lots` into int"},
		{"a number for a mapping", strings.Replace(v1, "price: {input: 1, output: 4}", "price: 5", 1),
			"models[0].offers[0].price: cannot unmarshal !!int `5` into a mapping"},
		{"negative price", strings.Replace(v1, "price: {input: 2, output: 8}", "price: {input: -2, output: 8}", 1),
			"models[1].offers[0].price.input: must be >= 0"},
		{"bad thinking level", strings.Replace(v1, "[low, medium, high]", "[low, loud]", 1),
			"models[0].offers[0].capabilities.thinking_levels[1]"},
		{"bad identity", strings.Replace(v1, "id: acme/swift-1", "id: swift-1", 1), "models[0].id"},
		{"bad date", strings.Replace(v1, `"2026-06-01"`, `"June 2026"`, 1), "models[1].release_date"},
		{"version", strings.Replace(v1, "version: 1", "version: 2", 1), "version: must be 1"},
		{"twice", strings.Replace(v1, "id: acme/swift-2", "id: acme/swift-1", 1), "models[1].id: acme/swift-1 is listed twice"},
	} {
		_, err := parseCatalogFile([]byte(c.data), now)
		if !errors.Is(err, core.ErrInvalid) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want it refused naming %q", c.name, err, c.want)
		}
		if err != nil && (strings.Contains(err.Error(), "modelcat.") || strings.Contains(err.Error(), "line ")) {
			t.Errorf("%s: %v names a Go type or a line, not the field's path", c.name, err)
		}
	}
}
