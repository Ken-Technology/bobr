// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli_test

import (
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/cli"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// cacheSetRules reads small-1 and returns its version and the prompt-cache rules of the route vendor named.
func cacheSetRules(t *testing.T, srv *servertest.Server, vendor string) (int64, *core.PromptCacheRules) {
	t.Helper()
	version, spec := laneGet(t, srv)
	for _, tier := range spec.Route {
		for _, rv := range tier.Vendors {
			if rv.Vendor == vendor {
				return version, rv.PromptCacheRules
			}
		}
	}
	t.Fatalf("small-1 has no route vendor %s: %+v", vendor, spec.Route)
	return 0, nil
}

// cacheSetDemo is the first change of TestModelCacheSetWritesRules, and the rules it writes on fake-a.
func cacheSetDemo(t *testing.T, srv *servertest.Server) core.PromptCacheRules {
	t.Helper()
	out := srv.MustCLI(t, "model", "cache", "set", "small-1", "--vendor", "fake-a", "--mode", "auto", "--block", "64",
		"--min", "256", "--ttl", "2s", "--affinity", "prompt_cache_key", "--overflow-rpm", "0", "--reason", "demo")
	if !strings.HasPrefix(out, "model small-1 is now version ") {
		t.Fatalf("model cache set: %q", out)
	}
	// What is not given comes from the openai adapter's defaults.
	return core.PromptCacheRules{Mode: core.PromptCacheAuto, BlockTokens: 64, MinTokens: 256, TTLSeconds: 2,
		ReadableAt: core.ReadableAtEnd, Affinity: core.AffinityPromptCacheKey}
}

func TestModelCacheSetWritesRules(t *testing.T) {
	srv := laneServer(t)
	want := cacheSetDemo(t, srv)
	version, got := cacheSetRules(t, srv, "fake-a")
	if version != 2 || got == nil || !reflect.DeepEqual(*got, want) {
		t.Fatalf("fake-a at version %d has rules %+v, want version 2 and %+v", version, got, want)
	}
	if _, other := cacheSetRules(t, srv, "fake-b"); other != nil {
		t.Fatalf("fake-b got rules too: %+v", other)
	}

	var changes struct {
		Changes []core.Change `json:"changes"`
	}
	if out := srv.MustCLI(t, "audit", "list", "--json"); json.Unmarshal([]byte(out), &changes) != nil {
		t.Fatalf("audit list: %s", out)
	}
	found := false
	for _, ch := range changes.Changes {
		found = found || ch.Kind == core.KindModel && ch.Name == "small-1" && ch.Version == 2 && ch.Reason == "demo"
	}
	if !found {
		t.Fatalf("audit list has no change of small-1 to version 2 with reason demo: %+v", changes.Changes)
	}
}

func TestModelCacheSetKeepsOtherFields(t *testing.T) {
	srv := laneServer(t)
	want := cacheSetDemo(t, srv)
	srv.MustCLI(t, "model", "cache", "set", "small-1", "--vendor", "fake-a", "--ttl", "3s", "--reason", "demo")
	want.TTLSeconds = 3
	if version, got := cacheSetRules(t, srv, "fake-a"); version != 3 || got == nil || !reflect.DeepEqual(*got, want) {
		t.Fatalf("fake-a at version %d has rules %+v, want version 3 and %+v", version, got, want)
	}
}

// TestModelCacheSetNote: the note is optional. With none the change has no note; --note wins over --reason.
func TestModelCacheSetNote(t *testing.T) {
	srv := laneServer(t)
	newest := func() core.Change {
		t.Helper()
		chs, err := srv.Store.ListChanges(t.Context(), srv.Project, core.KindModel, "small-1", 0, 1)
		if err != nil || len(chs) != 1 {
			t.Fatalf("changes of small-1: %+v %v", chs, err)
		}
		return chs[0]
	}
	srv.MustCLI(t, "model", "cache", "set", "small-1", "--vendor", "fake-a", "--ttl", "2s")
	if ch := newest(); ch.Version != 2 || ch.Reason != "" {
		t.Fatalf("no note: %+v, want version 2 with no note", ch)
	}
	srv.MustCLI(t, "model", "cache", "set", "small-1", "--vendor", "fake-a", "--ttl", "3s", "--note", "n", "--reason", "r")
	if ch := newest(); ch.Version != 3 || ch.Reason != "n" {
		t.Fatalf("--note and --reason: %+v, want version 3 with the note n", ch)
	}
}

func TestModelCacheSetStartsFromAdapterDefaults(t *testing.T) {
	srv := laneServer(t)
	srv.MustCLI(t, "model", "cache", "set", "small-1", "--vendor", "fake-b", "--ttl", "1s", "--long-ttl", "10s", "--reason", "demo")
	want := *core.DefaultPromptCacheRules("anthropic")
	want.TTLSeconds, want.LongTTLSeconds = 1, 10
	_, got := cacheSetRules(t, srv, "fake-b")
	if got == nil || !reflect.DeepEqual(*got, want) {
		t.Fatalf("fake-b has rules %+v, want %+v", got, want)
	}
	if got.Mode != core.PromptCacheBreakpoints || got.MinTokens != 1024 || got.MaxBreakpoints != 4 {
		t.Fatalf("fake-b did not start from the anthropic defaults: %+v", got)
	}
	if _, other := cacheSetRules(t, srv, "fake-a"); other != nil {
		t.Fatalf("fake-a got rules too: %+v", other)
	}
}

func TestModelCacheSetClear(t *testing.T) {
	srv := laneServer(t)
	cacheSetDemo(t, srv)
	srv.MustCLI(t, "model", "cache", "set", "small-1", "--vendor", "fake-a", "--clear", "--reason", "demo")
	if version, got := cacheSetRules(t, srv, "fake-a"); version != 3 || got != nil {
		t.Fatalf("after --clear, fake-a at version %d has rules %+v; want version 3 and none", version, got)
	}

	srv.MustCLI(t, "model", "cache", "set", "small-1", "--vendor", "fake-a", "--clear", "--mode", "none", "--reason", "demo")
	if _, got := cacheSetRules(t, srv, "fake-a"); got == nil || !reflect.DeepEqual(*got, core.PromptCacheRules{Mode: core.PromptCacheNone}) {
		t.Fatalf("after --clear --mode none, fake-a has rules %+v, want only mode none", got)
	}
	out := srv.MustCLI(t, "get", "model", "small-1", "--json")
	if !strings.Contains(strings.Join(strings.Fields(out), ""), `"prompt_cache_rules":{"mode":"none"}`) {
		t.Fatalf("get model small-1 --json does not hold {\"mode\": \"none\"}:\n%s", out)
	}
}

func TestModelCacheSetRefuses(t *testing.T) {
	srv := laneServer(t)
	unchanged := func(what string) {
		t.Helper()
		if version, got := cacheSetRules(t, srv, "fake-a"); version != 1 || got != nil {
			t.Fatalf("after %s small-1 is version %d with rules %+v on fake-a; want version 1 and none", what, version, got)
		}
	}

	_, stderr, code := srv.CLI(t, "model", "cache", "set", "small-1", "--vendor", "fake-a", "--affinity", "header:bad name", "--reason", "demo")
	if code != cli.ExitUsage || !strings.Contains(stderr, `prompt_cache_rules.affinity: must be prompt_cache_key, none or header:<name>, got "header:bad name"`) {
		t.Fatalf("a bad affinity: exit %d, stderr %q", code, stderr)
	}
	unchanged("a bad affinity")

	_, stderr, code = srv.CLI(t, "model", "cache", "set", "small-1", "--vendor", "nope", "--mode", "none", "--reason", "demo")
	if code != cli.ExitError || stderr != "error: vendor nope is not in the route of model small-1\n" {
		t.Fatalf("an unknown vendor: exit %d, stderr %q", code, stderr)
	}

	_, stderr, code = srv.CLI(t, "model", "cache", "set", "small-1", "--vendor", "fake-a", "--ttl", "1500ms", "--reason", "demo")
	if code != cli.ExitUsage || !strings.Contains(stderr, "--ttl must be whole seconds, got 1.5s") {
		t.Fatalf("--ttl 1500ms: exit %d, stderr %q", code, stderr)
	}

	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"--mode", "none", "--reason", "demo"}, "give --vendor: the route vendor whose rules change"},
		{[]string{"--vendor", "fake-a", "--reason", "demo"}, "give a rule flag (--mode, --ttl, ...) or --clear"},
		{[]string{"--vendor", "fake-a", "--block", "-1", "--reason", "demo"}, "--block must be >= 0, got -1"},
	} {
		args := append([]string{"model", "cache", "set", "small-1"}, c.args...)
		if _, stderr, code = srv.CLI(t, args...); code != cli.ExitUsage || !strings.Contains(stderr, c.want) {
			t.Fatalf("bobr %q: exit %d, stderr %q; want %q", args, code, stderr, c.want)
		}
	}
	unchanged("the usage errors")

	out := srv.MustCLI(t, "model", "cache", "set", "small-1", "--vendor", "fake-a", "--mode", "none", "--reason", "demo", "--dry-run")
	if !strings.HasPrefix(out, "dry run: model small-1 would be version 2") {
		t.Fatalf("--dry-run: %q", out)
	}
	unchanged("a dry run")
}

func TestModelCacheSetHelp(t *testing.T) {
	out, _, code := run(map[string]string{"HOME": t.TempDir()}, "", "model", "cache", "set", "--help")
	if code != cli.ExitOK {
		t.Fatalf("model cache set --help: exit %d\n%s", code, out)
	}
	for _, want := range []string{"Usage: bobr model cache set <model> --vendor V ", "\n  --vendor string ", "\n  --mode string ",
		"\n  --ttl duration ", "\n  --clear ", "\n  --json ", "\n  --note string ", "\n  --reason string "} {
		if !strings.Contains(out, want) {
			t.Errorf("model cache set --help has no %q:\n%s", want, out)
		}
	}
	// A rule flag left out leaves its rule as it is, so the help shows no default for --ttl and --long-ttl.
	if strings.Contains(out, "(default 0s)") {
		t.Errorf("model cache set --help shows a default of 0s:\n%s", out)
	}
}

// The rules the command writes reach the wire: with affinity header:x-affinity on fake-a, a call that carries a
// prompt_cache_key sends it in that header too, through the wrapper the server wires around each adapter.
func TestModelCacheSetAffinityHeaderOnTheWire(t *testing.T) {
	srv := servertest.Start(t)
	fakeA := fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, nil)
	call := func() http.Header {
		t.Helper()
		req, err := http.NewRequest("POST", srv.URL+"/v1/chat/completions", strings.NewReader(
			`{"model":"small-1","messages":[{"role":"user","content":"hi"}],"prompt_cache_key":"k1"}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+srv.AdminKey)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(core.HeaderOperation, "support.reply")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("call: status %d", resp.StatusCode)
		}
		got := fakeA.Requests()
		return got[len(got)-1].Header
	}

	if h := call().Get("x-affinity"); h != "" {
		t.Fatalf("the openai defaults sent x-affinity %q", h)
	}
	srv.MustCLI(t, "model", "cache", "set", "small-1", "--vendor", "fake-a", "--affinity", "header:x-affinity", "--reason", "demo")
	if h := call().Get("x-affinity"); h != "k1" {
		t.Fatalf("x-affinity %q, want k1", h)
	}
}
