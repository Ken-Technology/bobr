// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package pricing_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/Ken-Technology/bobr/internal/cli"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// pricesCall sends one chat call on support.reply and returns its first attempt's row.
func pricesCall(t *testing.T, srv *servertest.Server) core.CallRow {
	t.Helper()
	req, err := http.NewRequest("POST", srv.URL+"/v1/chat/completions",
		strings.NewReader(`{"model":"small-1","messages":[{"role":"user","content":"hi"}]}`))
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
	_, body := srv.Do(t, "GET", "/admin/v1/calls/"+resp.Header.Get(core.HeaderCallID), "")
	var detail struct {
		Attempts []core.CallRow `json:"attempts"`
	}
	if err := json.Unmarshal(body, &detail); err != nil || len(detail.Attempts) != 1 {
		t.Fatalf("call detail %s: %v", body, err)
	}
	return detail.Attempts[0]
}

func pricesWant(t *testing.T, row core.CallRow, usd float64, src core.CostSource, version int64) {
	t.Helper()
	if math.Abs(row.CostUSD-usd) > 1e-12 || row.CostSource != src || row.ModelVersion != version {
		t.Fatalf("cost %v %s at model version %d, want %v %s at %d",
			row.CostUSD, row.CostSource, row.ModelVersion, usd, src, version)
	}
}

func TestPricesEndToEnd(t *testing.T) {
	srv := servertest.Start(t)
	fakeA := fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, nil) // small-1 at input 1, output 2 USD per million tokens, version 1
	// 12 prompt tokens, 10 of them read from the vendor's cache: input 2, cache read 10, output 5.
	fakeA.SetDefault(fakevendor.Reply{Usage: &fakevendor.Usage{Prompt: 12, Completion: 5, Cached: 10}})

	// No cache-read price yet: cache reads bill at the input price, and the cost says it is an estimate.
	row := pricesCall(t, srv)
	if row.Usage.InputTokens != 2 || row.Usage.CacheReadTokens != 10 || row.Usage.OutputTokens != 5 {
		t.Fatalf("usage %+v", row.Usage)
	}
	pricesWant(t, row, 22e-6, core.CostEstimate, 1) // (2*1 + 10*1 + 5*2) / 1e6

	out := srv.MustCLI(t, "price", "set", "small-1", "--cache-read", "0.1",
		"--as-of", "2026-11-01", "--source-url", "https://example.com/prices")
	if !strings.Contains(out, "model small-1 is now version 2") {
		t.Fatalf("price set: %q", out)
	}
	pricesWant(t, pricesCall(t, srv), 13e-6, core.CostPriceTable, 2) // (2*1 + 10*0.1 + 5*2) / 1e6

	// A route vendor's price replaces the model's whole price for the calls that vendor serves.
	srv.MustCLI(t, "price", "set", "small-1", "--vendor", "fake-a", "--input", "3", "--output", "4", "--cache-read", "0.3")
	pricesWant(t, pricesCall(t, srv), 29e-6, core.CostPriceTable, 3) // (2*3 + 10*0.3 + 5*4) / 1e6

	// The same price again writes nothing and exits 0.
	if out := srv.MustCLI(t, "price", "set", "small-1", "--cache-read", "0.1"); !strings.Contains(out, "model small-1 is unchanged") {
		t.Fatalf("second price set: %q", out)
	}

	show := srv.MustCLI(t, "price", "show", "small-1")
	for _, want := range []string{"model small-1, version 3",
		"price: input 1, cache_read 0.1, output 2; as of 2026-11-01; source https://example.com/prices",
		"fake-a: input 3, cache_read 0.3, output 4"} {
		if !strings.Contains(show, want) {
			t.Fatalf("price show lacks %q:\n%s", want, show)
		}
	}

	// A price file: the model's price whole, and fake-a's override removed.
	file := filepath.Join(t.TempDir(), "prices.yaml")
	yaml := "prices:\n" +
		"  - model: small-1\n    price: {input: 1, cache_read: 0.1, cache_write: 1.25, output: 2}\n" +
		"  - model: small-1\n    vendor: fake-a\n    price: {}\n"
	if err := os.WriteFile(file, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	if out := srv.MustCLI(t, "price", "import", file, "--dry-run"); !strings.Contains(out, "dry run: model small-1 would be version 4") {
		t.Fatalf("import dry run: %q", out)
	}
	pricesWant(t, pricesCall(t, srv), 29e-6, core.CostPriceTable, 3) // the dry run wrote nothing

	type importResult struct {
		Changed []struct {
			Model    string `json:"model"`
			Version  int64  `json:"version"`
			ChangeID int64  `json:"change_id"`
		} `json:"changed"`
		Unchanged []string `json:"unchanged"`
		DryRun    bool     `json:"dry_run"`
	}
	var first importResult
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "price", "import", file, "--json")), &first); err != nil ||
		len(first.Changed) != 1 || first.Changed[0].Model != "small-1" || first.Changed[0].Version != 4 || first.Changed[0].ChangeID == 0 {
		t.Fatalf("import: %+v, %v", first, err)
	}
	pricesWant(t, pricesCall(t, srv), 13e-6, core.CostPriceTable, 4)

	// Run it twice: the second run writes nothing.
	var second importResult
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "price", "import", file, "--json")), &second); err != nil ||
		len(second.Changed) != 0 || len(second.Unchanged) != 1 || second.Unchanged[0] != "small-1" {
		t.Fatalf("second import: %+v, %v", second, err)
	}
	if out := srv.MustCLI(t, "price", "import", file); !strings.Contains(out, "model small-1 is unchanged\n0 changed, 1 unchanged") {
		t.Fatalf("third import: %q", out)
	}

	// --clear starts from an empty price, so only output is priced, and the 12 input tokens
	// have no rate even after a fallback: that cost is an estimate. This step pins the wiring:
	// simple.Pricer calls the same cost price_table.
	fakeA.SetDefault(fakevendor.Reply{})
	srv.MustCLI(t, "price", "set", "small-1", "--clear", "--output", "2")
	if show := srv.MustCLI(t, "price", "show", "small-1"); !strings.Contains(show, "price: output 2\n") {
		t.Fatalf("price show after --clear:\n%s", show)
	}
	pricesWant(t, pricesCall(t, srv), 10e-6, core.CostEstimate, 5) // 5*2 / 1e6
}

// pricesVersion is the version of a model, read with price show.
func pricesVersion(t *testing.T, srv *servertest.Server, model string) int64 {
	t.Helper()
	var obj struct {
		Version int64 `json:"version"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "price", "show", model, "--json")), &obj); err != nil {
		t.Fatalf("price show %s --json: %v", model, err)
	}
	return obj.Version
}

// pricesFile writes a price file and returns its path.
func pricesFile(t *testing.T, content string) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "prices.yaml")
	if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return file
}

// price set: --dry-run writes nothing, --clear with --vendor and no other price flag removes the
// override, and the reason defaults to the command.
func TestPriceSetDryRunClearAndReason(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)

	if out := srv.MustCLI(t, "price", "set", "small-1", "--input", "1.5", "--dry-run"); !strings.Contains(out,
		"dry run: model small-1 would be version 2; nothing was written") {
		t.Fatalf("dry run: %q", out)
	}
	if v := pricesVersion(t, srv, "small-1"); v != 1 {
		t.Fatalf("after a dry run small-1 is version %d, want 1", v)
	}

	srv.MustCLI(t, "price", "set", "small-1", "--vendor", "fake-a", "--input", "3")
	if show := srv.MustCLI(t, "price", "show", "small-1"); !strings.Contains(show, "fake-a: input 3, output 2\n") {
		t.Fatalf("an override starts from a copy of the model's price:\n%s", show)
	}
	changes, err := srv.Store.ListChanges(context.Background(), srv.Project, core.KindModel, "small-1", 0, 1)
	if err != nil || len(changes) != 1 || changes[0].Version != 2 || changes[0].Reason != "bobr price set small-1" {
		t.Fatalf("the newest change of small-1: %+v, %v; want version 2 with reason %q", changes, err, "bobr price set small-1")
	}

	if out := srv.MustCLI(t, "price", "set", "small-1", "--vendor", "fake-a", "--clear"); !strings.Contains(out, "model small-1 is now version 3") {
		t.Fatalf("--vendor --clear: %q", out)
	}
	if show := srv.MustCLI(t, "price", "show", "small-1"); strings.Contains(show, "fake-a:") || !strings.Contains(show, "price: input 1, output 2\n") {
		t.Fatalf("--vendor --clear keeps the override:\n%s", show)
	}
}

// On a 409 price set prints the server's error, then says the model changed while it ran.
func TestPriceSetConflict(t *testing.T) {
	var mu sync.Mutex
	var reason string
	var put struct {
		ExpectedVersion int64 `json:"expected_version"`
	}
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			_, _ = io.WriteString(w, `{"kind":"model","name":"small-1","version":2,"spec":{"types":["chat"],`+
				`"price":{"input":1,"output":2},"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"m"}]}]}}`)
			return
		}
		mu.Lock()
		reason = r.Header.Get(core.HeaderReason)
		_ = json.NewDecoder(r.Body).Decode(&put)
		mu.Unlock()
		w.WriteHeader(http.StatusConflict)
		_, _ = io.WriteString(w, `{"error":{"code":"conflict","message":"model small-1 is at version 3, not 2"}}`)
	}))
	defer front.Close()
	env := map[string]string{"BOBR_URL": front.URL, "BOBR_KEY": "bobr_test", "HOME": t.TempDir()}
	run := func(args ...string) (string, string, int) {
		var stdout, stderr bytes.Buffer
		code := cli.Main(context.Background(), cli.Env{Args: args, Getenv: func(k string) string { return env[k] },
			Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr, Version: "test"})
		return stdout.String(), stderr.String(), code
	}

	_, stderr, code := run("price", "set", "small-1", "--output", "2.5")
	if code == 0 || !strings.Contains(stderr, "conflict") ||
		!strings.HasSuffix(stderr, "model small-1 changed while this command ran; run it again\n") {
		t.Fatalf("price set on a 409: exit %d, stderr %q", code, stderr)
	}
	mu.Lock()
	if reason != "bobr price set small-1" || put.ExpectedVersion != 2 {
		t.Errorf("the PUT: reason %q, expected_version %d; want %q and 2", reason, put.ExpectedVersion, "bobr price set small-1")
	}
	mu.Unlock()

	stdout, stderr, code := run("price", "set", "small-1", "--output", "2.5", "--json")
	if code == 0 || !strings.Contains(stdout, `"conflict"`) || strings.Contains(stderr, "changed while") {
		t.Fatalf("price set --json on a 409: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
}

// A price file means what it says: an unquoted date is a date and a name like 2026-11-01 is a name,
// although YAML reads them as a timestamp; .nan or .inf is not a price, and an empty file has no prices.
func TestPriceImportReadsYAMLAsWritten(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)

	file := pricesFile(t, "prices:\n  - model: small-1\n    price: {input: 1, output: 2, as_of: 2026-11-01}\n")
	srv.MustCLI(t, "price", "import", file)
	var obj struct {
		Version int64          `json:"version"`
		Spec    core.ModelSpec `json:"spec"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "price", "show", "small-1", "--json")), &obj); err != nil ||
		obj.Version != 2 || obj.Spec.Price.AsOf != "2026-11-01" {
		t.Fatalf("an unquoted as_of: version %d, price %+v, %v", obj.Version, obj.Spec.Price, err)
	}

	for _, c := range []struct{ content, want string }{
		{"prices:\n  - model: 2026-11-01\n    price: {input: 1}\n", "entry 1: model 2026-11-01 does not exist"},
		{"prices:\n  - model: small-1\n    price: {input: .nan}\n", "finite"},
		{"prices:\n  - model: small-1\n    price: {input: -.inf}\n", "finite"},
		{"", "must be a mapping with one key, prices"},
	} {
		stdout, stderr, code := srv.CLI(t, "price", "import", pricesFile(t, c.content))
		if code == 0 || stdout != "" || !strings.Contains(stderr, c.want) {
			t.Errorf("import of %q: exit %d, stdout %q, stderr %q; want an error with %q", c.content, code, stdout, stderr, c.want)
		}
	}
	if v := pricesVersion(t, srv, "small-1"); v != 2 {
		t.Fatalf("after refused imports small-1 is version %d, want 2", v)
	}
}

// A vendor price with no rate would make that vendor's calls free: price: {} removes an override,
// and a price with only a date or a source is refused, by import and by set.
func TestPriceVendorPriceNeedsARate(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)

	file := pricesFile(t, "prices:\n  - model: small-1\n    vendor: fake-a\n    price: {as_of: \"2026-11-03\"}\n")
	stdout, stderr, code := srv.CLI(t, "price", "import", file)
	if code == 0 || stdout != "" || !strings.Contains(stderr, "entry 1: a vendor price needs a rate; price: {} removes the override") {
		t.Fatalf("import of a vendor price with no rate: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	for _, args := range [][]string{
		{"price", "set", "small-1", "--vendor", "fake-a", "--clear", "--as-of", "2026-11-03"},
		{"price", "set", "small-1", "--vendor", "fake-a", "--input", "0", "--output", "0"},
	} {
		if _, stderr, code := srv.CLI(t, args...); code != cli.ExitUsage || !strings.Contains(stderr, "needs a rate") {
			t.Errorf("bobr %q: exit %d, stderr %q; want a usage error saying it needs a rate", args, code, stderr)
		}
	}
	if v := pricesVersion(t, srv, "small-1"); v != 1 {
		t.Fatalf("small-1 is version %d, want 1: nothing should be written", v)
	}
}

// The price history is the model's change history, filtered to the changes of its prices.
func TestPriceHistory(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	srv.MustCLI(t, "price", "set", "small-1", "--input", "1.5", "--reason", "cheaper input")
	resp, body := srv.Do(t, "GET", "/admin/v1/changes?kind=model&name=small-1", "")
	if resp.StatusCode == http.StatusNotFound && strings.Contains(string(body), "not built yet") {
		// Until then the command prints the server's error and exits with a code other than 0.
		if _, stderr, code := srv.CLI(t, "price", "history", "small-1"); code == 0 || !strings.Contains(stderr, "not built yet") {
			t.Fatalf("price history before the changes route: exit %d, stderr %q", code, stderr)
		}
		t.Skip("GET /admin/v1/changes is built by the audit task, not on main yet")
	}
	out := srv.MustCLI(t, "price", "history", "small-1")
	v2, v1 := strings.Index(out, "version 2 "), strings.Index(out, "version 1 ")
	if v2 < 0 || v1 < v2 {
		t.Fatalf("price history wants version 2 before version 1:\n%s", out)
	}
	if line, _, _ := strings.Cut(out[v2:], "\n"); !strings.Contains(line, "cheaper input") {
		t.Fatalf("the version 2 line lacks its reason: %q", line)
	}
	if !strings.Contains(out[v2:v1], "  price: input 1.5, output 2\n") {
		t.Fatalf("the prices after version 2 are missing:\n%s", out)
	}
}

// A price file with problems names every one of them and writes nothing.
func TestPriceImportRefusesBadFile(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	file := filepath.Join(t.TempDir(), "bad.yaml")
	bad := "prices:\n" +
		"  - model: small-9\n    price: {input: 1}\n" + // does not exist
		"  - model: small-1\n    vendor: fake-z\n    price: {input: 1}\n" + // not in the route
		"  - model: small-1\n    price: {output: -1}\n" +
		"  - model: small-1\n    price: {input: 2}\n" + // the same model and vendor as entry 3
		"  - model: small-1\n    vendor: fake-a\n    price: {input: 15000}\n"
	if err := os.WriteFile(file, []byte(bad), 0o600); err != nil {
		t.Fatal(err)
	}
	stdout, stderr, code := srv.CLI(t, "price", "import", file)
	if code == 0 || stdout != "" {
		t.Fatalf("import of a bad file: exit %d, stdout %q", code, stdout)
	}
	for _, want := range []string{"entry 1:", "does not exist", "is not in the route", ">= 0", "same model and vendor", "above 1000"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr lacks %q:\n%s", want, stderr)
		}
	}
	var obj struct {
		Version int64 `json:"version"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "price", "show", "small-1", "--json")), &obj); err != nil || obj.Version != 1 {
		t.Fatalf("small-1 after a refused import: version %d, %v", obj.Version, err)
	}

	stdout, _, code = srv.CLI(t, "price", "import", file, "--json")
	var ans struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
		Problems []string `json:"problems"`
	}
	if err := json.Unmarshal([]byte(stdout), &ans); err != nil || code == 0 || ans.Error.Code != "local" || len(ans.Problems) != 5 {
		t.Fatalf("import --json of a bad file: exit %d, %+v, %v\n%s", code, ans, err, stdout)
	}
}

// price set refuses bad flags before any request, and leaves the rest to the server.
func TestPriceSetRefusesBadFlags(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	for _, args := range [][]string{
		{"price", "set", "small-1"},
		{"price", "set", "small-1", "--input", "-1"},
		{"price", "set", "small-1", "--vendor", "", "--input", "1"}, // not the model's own price
		{"price", "set", "small-1", "--input", "15000"},
	} {
		_, stderr, code := srv.CLI(t, args...)
		if code != cli.ExitUsage {
			t.Errorf("bobr %q: exit %d, want %d\n%s", args, code, cli.ExitUsage, stderr)
		}
		if args[len(args)-1] == "15000" && (!strings.Contains(stderr, "1000") || !strings.Contains(stderr, "--force")) {
			t.Errorf("bobr %q: stderr %q, want it to name 1000 and --force", args, stderr)
		}
	}
	for _, c := range []struct {
		args       []string
		name, code string
	}{
		{[]string{"price", "set", "small-1", "--unit-kind", "week"}, "unit_kind", "invalid"},
		{[]string{"price", "set", "small-1", "--as-of", "2026-13-01"}, "as_of", "invalid"},
		{[]string{"price", "set", "small-1", "--vendor", "fake-z", "--input", "1"}, "fake-z", "local"},
	} {
		_, stderr, code := srv.CLI(t, c.args...)
		if code == 0 || code == cli.ExitUsage || !strings.Contains(stderr, c.name) {
			t.Errorf("bobr %q: exit %d, stderr %q, want an error naming %s", c.args, code, stderr, c.name)
		}
		stdout, _, code := srv.CLI(t, append(c.args, "--json")...)
		var ans struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		if err := json.Unmarshal([]byte(stdout), &ans); err != nil || code == 0 || ans.Error.Code != c.code {
			t.Errorf("bobr %q --json: exit %d, %q, want error.code %s", c.args, code, stdout, c.code)
		}
	}
	if _, stderr, code := srv.CLI(t, "price", "set", "small-1", "--input", "15000", "--force"); code != cli.ExitOK {
		t.Fatalf("--force: exit %d\n%s", code, stderr)
	}
}
