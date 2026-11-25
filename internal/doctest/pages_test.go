// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package doctest

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// The tests in this file check plain blocks of docs pages that make docs-test cannot run, because
// they need Docker or a second server, against the files they copy from.

// composeFile is the part of a Compose file the tests read.
type composeFile struct {
	Services map[string]struct {
		Environment map[string]string `yaml:"environment"`
		Volumes     []string          `yaml:"volumes"`
	} `yaml:"services"`
}

// readPage parses one docs page of the repo.
func readPage(t *testing.T, root, rel string) *Page {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil {
		t.Fatal(err)
	}
	p, err := Parse(rel, data)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// TestTwoProcessesComposeCarriesTheRelease checks that each bobr service of the Compose example in
// docs/run/two-processes.md passes every variable of the release compose.yaml the same way, so every
// line of the reader's .env applies (BOBR_OUTBOUND_PRIVATE among them), and mounts the catalog folder.
func TestTwoProcessesComposeCarriesTheRelease(t *testing.T) {
	root := repoRoot(t)
	data, err := os.ReadFile(filepath.Join(root, "compose.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var release composeFile
	if err := yaml.Unmarshal(data, &release); err != nil {
		t.Fatalf("compose.yaml: %v", err)
	}
	want, ok := release.Services["bobr"]
	if !ok || len(want.Environment) == 0 {
		t.Fatal("compose.yaml has no bobr service with an environment")
	}

	const rel = "docs/run/two-processes.md"
	var example *composeFile
	for _, b := range readPage(t, root, rel).Blocks {
		if b.Lang != "yaml" || !strings.Contains(b.Body, "services:") {
			continue
		}
		if example != nil {
			t.Fatalf("%s has more than one Compose example", rel)
		}
		example = &composeFile{}
		if err := yaml.Unmarshal([]byte(b.Body), example); err != nil {
			t.Fatalf("%s:%d: %v", rel, b.Line, err)
		}
	}
	if example == nil {
		t.Fatalf("%s has no Compose example", rel)
	}

	for _, name := range []string{"bobr-a", "bobr-b"} {
		got, ok := example.Services[name]
		if !ok {
			t.Errorf("%s: no service %s", rel, name)
			continue
		}
		for k, v := range want.Environment {
			if g, ok := got.Environment[k]; !ok || g != v {
				t.Errorf("%s: %s sets %s to %q, the release compose.yaml to %q", rel, name, k, g, v)
			}
		}
		for _, v := range want.Volumes {
			if strings.HasSuffix(v, ":/home/nonroot") {
				continue // each service has a home volume of its own
			}
			if !slices.Contains(got.Volumes, v) {
				t.Errorf("%s: %s does not mount %s as the release compose.yaml does", rel, name, v)
			}
		}
	}
}

// TestRestoreWaitsAndIsWholeOrNothing checks the restore block of docs/run/backup-and-restore.md:
// Postgres on a new volume is up before pg_restore runs (docker compose up --wait), and pg_restore
// restores all of the dump or nothing, so a failed restore leaves the empty database it needs to try
// again, not a half-restored one that bobr then migrates.
func TestRestoreWaitsAndIsWholeOrNothing(t *testing.T) {
	const rel = "docs/run/backup-and-restore.md"
	restores := 0
	for _, b := range readPage(t, repoRoot(t), rel).Blocks {
		if b.Lang != "sh" || !strings.Contains(b.Body, "pg_restore") {
			continue
		}
		started := false
		for i, line := range strings.Split(b.Body, "\n") {
			n := b.Line + 1 + i
			if strings.Contains(line, "docker compose up") && strings.Contains(line, "postgres") {
				started = true
				if !strings.Contains(line, "--wait") {
					t.Errorf("%s:%d: Postgres starts without --wait, so pg_restore may find no server: %s", rel, n, line)
				}
			}
			if !strings.Contains(line, "pg_restore") {
				continue
			}
			restores++
			if !started {
				t.Errorf("%s:%d: pg_restore runs before the block starts Postgres", rel, n)
			}
			for _, flag := range []string{"--single-transaction", "--exit-on-error"} {
				if !strings.Contains(line, flag) {
					t.Errorf("%s:%d: pg_restore without %s can leave a half-restored database: %s", rel, n, flag, line)
				}
			}
		}
	}
	if restores == 0 {
		t.Fatalf("%s has no pg_restore block", rel)
	}
}
