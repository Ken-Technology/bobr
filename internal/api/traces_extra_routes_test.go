// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// The traces' second part's routes stay behind their roles. Each of them is built now (task 78 filled the last four,
// the Langfuse score and current observation reads), so no route answers "is not built yet".
func TestTraceExtraRoutesNotBuilt(t *testing.T) {
	srv := servertest.Start(t)
	keys := rolesKeys(t, srv)
	const trace = "0af7651916cd43dd8448eb211c80319c"

	resp, body := srv.Do(t, "POST", "/admin/v1/eval/datasets/d/from-traces", "{}", core.HeaderReason, "test",
		"Authorization", "Bearer "+keys[core.RoleRead])
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("from-traces with a read key: %d %s, want 403", resp.StatusCode, body)
	}
}

// observability.traces.search_text is a bool: "yes" is refused by name, true is written and read back.
func TestTraceSearchTextWrite(t *testing.T) {
	srv := servertest.Start(t)
	out, errOut, code := srv.CLI(t, "set", "settings", "project", "--patch",
		`{"observability":{"traces":{"search_text":"yes"}}}`, "--reason", "test")
	if code == 0 || !strings.Contains(out+errOut, "search_text") {
		t.Fatalf("search_text \"yes\": exit %d, stdout %q, stderr %q; want a refusal naming search_text", code, out, errOut)
	}
	srv.MustCLI(t, "set", "settings", "project", "--patch", `{"observability":{"traces":{"search_text":true}}}`, "--reason", "test")
	var settings struct {
		Spec core.SettingsSpec `json:"spec"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "get", "settings", "project", "--json")), &settings); err != nil {
		t.Fatal(err)
	}
	if o := settings.Spec.Observability; o == nil || o.Traces == nil || !o.Traces.SearchText {
		t.Fatalf("settings after the write: %+v, want search_text true", o)
	}
}
