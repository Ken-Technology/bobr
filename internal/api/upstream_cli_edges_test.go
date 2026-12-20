// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"bytes"
	"encoding/json"
	"maps"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

// The upstream commands' edges against a real server: a rule's write keeps the rest of the settings and of the
// vendor, is audited with the command line as its reason, writes nothing on a dry run, needs admin, and names a
// vendor the project lacks; a vendor never listed says so; a dry run of add-models adds nothing; and the
// vendor_add_models tool takes its ids as an array.
func TestUpstreamCLIEdges(t *testing.T) {
	srv := startCatalog(t, config.Config{})
	a := fakevendor.Start(t)
	srv.RegisterSlice(t, a, nil)

	type object struct {
		Version int64           `json:"version"`
		Spec    json.RawMessage `json:"spec"`
	}
	get := func(args ...string) object {
		t.Helper()
		var o object
		if err := json.Unmarshal([]byte(srv.MustCLI(t, append([]string{"get"}, append(args, "--json")...)...)), &o); err != nil {
			t.Fatal(err)
		}
		return o
	}
	// fields is a spec's top-level fields, each compacted.
	fields := func(raw json.RawMessage) map[string]string {
		t.Helper()
		var m map[string]json.RawMessage
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for k, v := range m {
			var b bytes.Buffer
			if err := json.Compact(&b, v); err != nil {
				t.Fatal(err)
			}
			out[k] = b.String()
		}
		return out
	}

	// A rule is merged in: the settings keep their members, the vendor its adapter, base URL and key.
	srv.MustCLI(t, "member", "set", "ana@example.com", "--role", "read", "--reason", "ana reads")
	srv.MustCLI(t, "upstream", "set", "price_change", "auto", "--on-behalf-of", "ops review")
	if got := fields(get("settings").Spec); got["members"] != `{"ana@example.com":"read"}` {
		t.Errorf("settings after upstream set: %s, want ana@example.com kept", got)
	}
	before := fields(get("vendor", "fake-a").Spec)
	srv.MustCLI(t, "upstream", "set", "new_model", "ignore", "--vendor", "fake-a")
	after := fields(get("vendor", "fake-a").Spec)
	if after["upstream"] != `{"new_model":"ignore"}` {
		t.Errorf("fake-a's upstream %s, want new_model ignore", after["upstream"])
	}
	delete(after, "upstream")
	if !maps.Equal(before, after) {
		t.Errorf("fake-a changed past its upstream:\nbefore %v\nafter  %v", before, after)
	}
	// Neither command was given a note, so neither change keeps one; the on-behalf-of still lands.
	if c := mcpNewestChange(t, srv.Server, core.KindVendor, "fake-a"); c.Reason != "" {
		t.Errorf("fake-a's newest change has note %q, want none", c.Reason)
	}
	if c := mcpNewestChange(t, srv.Server, core.KindSettings, "project"); c.Reason != "" || c.OnBehalfOf != "ops review" {
		t.Errorf("the settings' newest change: reason %q, on behalf of %q", c.Reason, c.OnBehalfOf)
	}

	// A dry run writes nothing.
	version := get("settings").Version
	if out := srv.MustCLI(t, "upstream", "set", "limits_change", "auto", "--dry-run"); !strings.HasPrefix(out, "dry run: settings project would be version") {
		t.Errorf("a dry run printed %q", out)
	}
	if v := get("settings").Version; v != version {
		t.Errorf("a dry run moved the settings from version %d to %d", version, v)
	}

	// A vendor the project lacks is named, and not made.
	if _, errOut, code := srv.CLI(t, "upstream", "set", "new_model", "ignore", "--vendor", "fake-z"); code == 0 ||
		!strings.Contains(errOut, "fake-z") {
		t.Errorf("an unknown vendor: exit %d, stderr %q", code, errOut)
	}
	if _, _, code := srv.CLI(t, "get", "vendor", "fake-z"); code == 0 {
		t.Error("upstream set --vendor fake-z made a vendor fake-z")
	}

	// fake-b, on the anthropic adapter with no catalog block, is never listed, and the CLI says why: a catalog
	// block would list it. A vendor the project lacks is a 404.
	if out := srv.MustCLI(t, "vendor", "models", "fake-b"); out != "bobr does not list fake-b: it has no catalog block; add one to list it.\n" {
		t.Errorf("vendor models fake-b printed %q", out)
	}
	if _, errOut, code := srv.CLI(t, "vendor", "models", "fake-z"); code == 0 || !strings.Contains(errOut, "vendor fake-z does not exist") {
		t.Errorf("vendor models fake-z: exit %d, stderr %q", code, errOut)
	}

	// A dry run of add-models prints its note and adds nothing; the tool takes the ids as an array.
	setList(a, "small-1-1214", "large-1-1214")
	srv.syncCLI(t, "vendors")
	out := upstreamLines(srv.MustCLI(t, "vendor", "add-models", "fake-a", "--id", "small-1-1214", "--dry-run"))
	if len(out) == 0 || out[len(out)-1] != "dry run: nothing was written" {
		t.Errorf("a dry run of add-models printed %q", out)
	}
	if _, _, code := srv.CLI(t, "get", "model", "small-1-1214"); code == 0 {
		t.Error("a dry run of add-models added small-1-1214")
	}
	res := mcpTool(t, srv.Server, "vendor_add_models", map[string]any{"vendor": "fake-a", "id": []any{"large-1-1214"},
		"reason": "large-1-1214 for the planner"})
	var added struct {
		Created []struct {
			Name string `json:"name"`
		} `json:"created"`
	}
	if err := json.Unmarshal([]byte(mcpText(res)), &added); err != nil || res["isError"] != false || len(added.Created) != 1 ||
		added.Created[0].Name != "large-1-1214" {
		t.Errorf("vendor_add_models: %v %s", res["isError"], mcpText(res))
	}
	srv.MustCLI(t, "get", "model", "large-1-1214")

	// A change key may add models, and may not set a rule.
	var created struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "key", "create", "changer", "--role", "change", "--json")), &created); err != nil {
		t.Fatal(err)
	}
	admin := srv.Env["BOBR_KEY"]
	srv.Env["BOBR_KEY"] = created.Key
	defer func() { srv.Env["BOBR_KEY"] = admin }()
	if stdout, _, code := srv.CLI(t, "upstream", "set", "new_model", "auto", "--on-behalf-of", "ops review", "--json"); code != 5 || !strings.Contains(stdout, `"forbidden"`) {
		t.Errorf("upstream set with a change key: exit %d, %s; want 5 and forbidden", code, stdout)
	}
	if out := upstreamLines(srv.MustCLI(t, "vendor", "add-models", "fake-a", "--id", "small-1-1214", "--on-behalf-of", "ops review")); len(out) != 2 ||
		out[1] != "small-1-1214 small-1-1214 not confirmed" {
		t.Errorf("add-models with a change key printed %q", out)
	}
}
