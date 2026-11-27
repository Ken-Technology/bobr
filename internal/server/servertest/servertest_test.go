// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package servertest_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// A test server, and its second process, never fetch a public catalog: neither runs the catalog.fetch job, and a
// sync of a public source is refused as offline.
func TestServersFetchNoPublicCatalog(t *testing.T) {
	srv := servertest.Start(t)
	for i, s := range []*servertest.Server{srv, srv.Second(t)} {
		for _, j := range s.Parts.Jobs {
			if j.Name == "catalog.fetch" {
				t.Errorf("process %d runs the catalog.fetch job", i+1)
			}
		}
		resp, body := s.Do(t, "POST", "/admin/v1/catalog/sync?source=modelsdev", "", core.HeaderReason, "r")
		if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), "BOBR_CATALOG_OFFLINE is set") {
			t.Errorf("process %d: a modelsdev sync answered %d %s, want 400 offline", i+1, resp.StatusCode, body)
		}
	}
}
