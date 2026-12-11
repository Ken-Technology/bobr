// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/Ken-Technology/bobr/internal/cli"
	"github.com/Ken-Technology/bobr/internal/core"
)

// priceSetModel is the stored model img-x: an image model priced per image, with one route vendor.
const priceSetModel = `{"version": 3, "spec": {"types": ["image"], "price": {"per_unit": 0.04, "unit_kind": "image"},
	"route": [{"vendors": [{"vendor": "fake-a", "vendor_model": "dall-e-3"}]}]}}`

// priceSetServer answers GET /admin/v1/objects/model/img-x with a stored model and records the body of each PUT.
type priceSetServer struct {
	url  string
	mu   sync.Mutex
	puts [][]byte
}

// priceSetPut is the body price set writes back.
type priceSetPut struct {
	Spec            core.ModelSpec `json:"spec"`
	ExpectedVersion int64          `json:"expected_version"`
}

func priceSetStart(t *testing.T, model string) *priceSetServer {
	t.Helper()
	s := &priceSetServer{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/admin/v1/objects/model/img-x" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.Method {
		case http.MethodGet:
			_, _ = io.WriteString(w, model)
		case http.MethodPut:
			body, _ := io.ReadAll(r.Body)
			s.mu.Lock()
			s.puts = append(s.puts, body)
			s.mu.Unlock()
			_, _ = io.WriteString(w, `{"object": {"version": 4}, "change": {"id": 9}}`)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	t.Cleanup(srv.Close)
	s.url = srv.URL
	return s
}

// run runs bobr price set img-x with args against the server.
func (s *priceSetServer) run(t *testing.T, args ...string) (stdout, stderr string, code int) {
	env := map[string]string{"BOBR_URL": s.url, "BOBR_KEY": "bobr_test", "HOME": t.TempDir()}
	return run(env, "", append([]string{"price", "set", "img-x"}, args...)...)
}

// put returns the PUTs sent so far and the last one, decoded.
func (s *priceSetServer) put(t *testing.T) (int, priceSetPut) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	var p priceSetPut
	if len(s.puts) == 0 {
		return 0, p
	}
	if err := json.Unmarshal(s.puts[len(s.puts)-1], &p); err != nil {
		t.Fatalf("PUT body: %v\n%s", err, s.puts[len(s.puts)-1])
	}
	return len(s.puts), p
}

func TestPriceSetRules(t *testing.T) {
	s := priceSetStart(t, priceSetModel)
	out, errOut, code := s.run(t, "--rule", "size=1024x1792:0.08", "--rule", "size=1024x1024, quality=hd:0.08")
	if code != cli.ExitOK || !strings.Contains(out, "model img-x is now version 4 (change 9)") {
		t.Fatalf("exit %d\n%s%s", code, out, errOut)
	}
	n, p := s.put(t)
	want := []core.UnitRule{
		{When: map[string]string{"size": "1024x1792"}, PerUnit: 0.08},
		{When: map[string]string{"size": "1024x1024", "quality": "hd"}, PerUnit: 0.08},
	}
	if n != 1 || !reflect.DeepEqual(p.Spec.Price.UnitRules, want) {
		t.Fatalf("%d PUTs, unit_rules %+v, want %+v", n, p.Spec.Price.UnitRules, want)
	}
	if p.Spec.Price.PerUnit != 0.04 || p.Spec.Price.UnitKind != core.UnitImage || p.ExpectedVersion != 3 {
		t.Fatalf("per_unit %v, unit_kind %q, expected_version %d; want 0.04, image, 3", p.Spec.Price.PerUnit, p.Spec.Price.UnitKind, p.ExpectedVersion)
	}
}

func TestPriceSetRuleReplacesList(t *testing.T) {
	stored := strings.Replace(priceSetModel, `"unit_kind": "image"}`,
		`"unit_kind": "image", "unit_rules": [{"when": {"size": "1024x1792"}, "per_unit": 0.08}]}`, 1)
	s := priceSetStart(t, stored)
	if out, errOut, code := s.run(t, "--rule", "quality=hd:0.1"); code != cli.ExitOK {
		t.Fatalf("exit %d\n%s%s", code, out, errOut)
	}
	_, p := s.put(t)
	want := []core.UnitRule{{When: map[string]string{"quality": "hd"}, PerUnit: 0.1}}
	if !reflect.DeepEqual(p.Spec.Price.UnitRules, want) {
		t.Fatalf("unit_rules %+v, want %+v", p.Spec.Price.UnitRules, want)
	}
}

func TestPriceSetBadRule(t *testing.T) {
	for _, v := range []string{
		"size=1:x", "=1:0.1", "size:0.1", "size=1,size=2:0.1", "size=1:-1",
		"size=1", "size=:0.1", "size=1,:0.1", ":0.1", "size=1:NaN", "size=1:Inf", "size=1:",
		"size=" + strings.Repeat("x", 65) + ":0.1", strings.Repeat("k", 65) + "=1:0.1",
		"size=" + strings.Repeat("é", 65) + ":0.1", // 65 characters
		"size=a\xffb:0.1", "si\xffze=1:0.1", // not UTF-8: JSON would store U+FFFD, a rule that never matches
	} {
		s := priceSetStart(t, priceSetModel)
		out, errOut, code := s.run(t, "--rule", v)
		want := "--rule " + strconv.Quote(v) + ": want k=v[,k=v...]:<USD per unit>"
		if n, _ := s.put(t); code != cli.ExitUsage || !strings.Contains(errOut, want) || n != 0 {
			t.Errorf("--rule %q: exit %d, %d PUTs, want exit %d and %q\n%s%s", v, code, n, cli.ExitUsage, want, out, errOut)
		}
	}

	// The split is at the last ':', so a fact may hold one.
	s := priceSetStart(t, priceSetModel)
	if out, errOut, code := s.run(t, "--rule", "time=10:30:0.5"); code != cli.ExitOK {
		t.Fatalf("exit %d\n%s%s", code, out, errOut)
	}
	_, p := s.put(t)
	want := []core.UnitRule{{When: map[string]string{"time": "10:30"}, PerUnit: 0.5}}
	if !reflect.DeepEqual(p.Spec.Price.UnitRules, want) {
		t.Fatalf("unit_rules %+v, want %+v", p.Spec.Price.UnitRules, want)
	}

	// At most 32 rules.
	var args []string
	for range 33 {
		args = append(args, "--rule", "size=1:0.1")
	}
	s = priceSetStart(t, priceSetModel)
	if out, errOut, code := s.run(t, args...); code != cli.ExitUsage || !strings.Contains(errOut, "--rule: at most 32 rules") {
		t.Fatalf("33 rules: exit %d\n%s%s", code, out, errOut)
	}
	if n, _ := s.put(t); n != 0 {
		t.Fatalf("33 rules: %d PUTs, want 0", n)
	}
}

// A rule's key and value are counted in characters, as the server counts them: 64 two-byte characters fit.
func TestPriceSetRuleCountsCharacters(t *testing.T) {
	s := priceSetStart(t, priceSetModel)
	voice := strings.Repeat("é", 64)
	if out, errOut, code := s.run(t, "--rule", "voice="+voice+":0.1"); code != cli.ExitOK {
		t.Fatalf("exit %d\n%s%s", code, out, errOut)
	}
	_, p := s.put(t)
	want := []core.UnitRule{{When: map[string]string{"voice": voice}, PerUnit: 0.1}}
	if !reflect.DeepEqual(p.Spec.Price.UnitRules, want) {
		t.Fatalf("unit_rules %+v, want %+v", p.Spec.Price.UnitRules, want)
	}
}

func TestPriceSetModalityRates(t *testing.T) {
	s := priceSetStart(t, priceSetModel)
	if out, errOut, code := s.run(t, "--image-input", "10", "--image-output", "40", "--audio-input", "1", "--audio-output", "2"); code != cli.ExitOK {
		t.Fatalf("exit %d\n%s%s", code, out, errOut)
	}
	_, p := s.put(t)
	if pr := p.Spec.Price; pr.ImageInput != 10 || pr.ImageOutput != 40 || pr.AudioInput != 1 || pr.AudioOutput != 2 || pr.PerUnit != 0.04 {
		t.Fatalf("price %+v", pr)
	}

	s = priceSetStart(t, priceSetModel)
	out, errOut, code := s.run(t, "--image-output", "2000")
	if n, _ := s.put(t); code != cli.ExitUsage || !strings.Contains(errOut, "--image-output 2000 is above") || !strings.Contains(errOut, "--force") || n != 0 {
		t.Fatalf("--image-output 2000: exit %d, %d PUTs\n%s%s", code, n, out, errOut)
	}
	if out, errOut, code = s.run(t, "--image-output", "2000", "--force"); code != cli.ExitOK {
		t.Fatalf("--image-output 2000 --force: exit %d\n%s%s", code, out, errOut)
	}
	if _, p = s.put(t); p.Spec.Price.ImageOutput != 2000 {
		t.Fatalf("image_output %v, want 2000", p.Spec.Price.ImageOutput)
	}

	for _, name := range []string{"--audio-input", "--image-input", "--audio-output", "--image-output"} {
		s = priceSetStart(t, priceSetModel)
		out, errOut, code := s.run(t, name, "-1")
		if n, _ := s.put(t); code != cli.ExitUsage || !strings.Contains(errOut, name+" must be a number >= 0") || n != 0 {
			t.Errorf("%s -1: exit %d, %d PUTs\n%s%s", name, code, n, out, errOut)
		}
	}
}

func TestPriceSetUnitName(t *testing.T) {
	s := priceSetStart(t, priceSetModel)
	if out, errOut, code := s.run(t, "--unit-kind", "vendor_unit", "--unit-name", "billable_tokens"); code != cli.ExitOK {
		t.Fatalf("exit %d\n%s%s", code, out, errOut)
	}
	if _, p := s.put(t); p.Spec.Price.UnitKind != core.UnitVendorUnit || p.Spec.Price.UnitName != "billable_tokens" {
		t.Fatalf("unit_kind %q, unit_name %q", p.Spec.Price.UnitKind, p.Spec.Price.UnitName)
	}

	// --unit-name alone is a price flag: the command runs.
	s = priceSetStart(t, priceSetModel)
	if out, errOut, code := s.run(t, "--unit-name", "credits"); code != cli.ExitOK {
		t.Fatalf("--unit-name alone: exit %d\n%s%s", code, out, errOut)
	}
	if _, p := s.put(t); p.Spec.Price.UnitName != "credits" {
		t.Fatalf("unit_name %q, want credits", p.Spec.Price.UnitName)
	}
}

// --included marks a price as paid by the operator's plan: with --clear it holds no rate, and a route vendor's
// override may be included with no rate.
func TestPriceSetIncluded(t *testing.T) {
	s := priceSetStart(t, priceSetModel)
	if out, errOut, code := s.run(t, "--clear", "--included", "--unit-kind", "vendor_unit", "--unit-name", "billable_tokens"); code != cli.ExitOK {
		t.Fatalf("exit %d\n%s%s", code, out, errOut)
	}
	if _, p := s.put(t); !p.Spec.Price.Included || p.Spec.Price.PerUnit != 0 || p.Spec.Price.UnitName != "billable_tokens" {
		t.Fatalf("price %+v", p.Spec.Price)
	}

	s = priceSetStart(t, priceSetModel)
	if out, errOut, code := s.run(t, "--vendor", "fake-a", "--clear", "--included"); code != cli.ExitOK {
		t.Fatalf("vendor --included: exit %d\n%s%s", code, out, errOut)
	}
	_, p := s.put(t)
	if got := p.Spec.Route[0].Vendors[0].Price; got == nil || !got.Included || p.Spec.Price.PerUnit != 0.04 {
		t.Fatalf("vendor price %+v, model price %+v", got, p.Spec.Price)
	}

	// --included=false clears it, so a rate can be set again.
	s = priceSetStart(t, `{"version": 3, "spec": {"types": ["image"], "price": {"included": true, "unit_kind": "image"},
	"route": [{"vendors": [{"vendor": "fake-a", "vendor_model": "dall-e-3"}]}]}}`)
	if out, errOut, code := s.run(t, "--included=false", "--per-unit", "0.04"); code != cli.ExitOK {
		t.Fatalf("--included=false: exit %d\n%s%s", code, out, errOut)
	}
	if _, p := s.put(t); p.Spec.Price.Included || p.Spec.Price.PerUnit != 0.04 || p.Spec.Price.UnitKind != core.UnitImage {
		t.Fatalf("price %+v", p.Spec.Price)
	}
}

func TestPriceSetVendorRulesOnly(t *testing.T) {
	s := priceSetStart(t, priceSetModel)
	if out, errOut, code := s.run(t, "--vendor", "fake-a", "--clear", "--rule", "size=1024x1024:0.05"); code != cli.ExitOK {
		t.Fatalf("exit %d\n%s%s", code, out, errOut)
	}
	_, p := s.put(t)
	want := &core.Price{UnitRules: []core.UnitRule{{When: map[string]string{"size": "1024x1024"}, PerUnit: 0.05}}}
	if got := p.Spec.Route[0].Vendors[0].Price; !reflect.DeepEqual(got, want) {
		t.Fatalf("vendor price %+v, want %+v", got, want)
	}
	if p.Spec.Price.PerUnit != 0.04 || len(p.Spec.Price.UnitRules) != 0 {
		t.Fatalf("model price changed: %+v", p.Spec.Price)
	}
}

func TestPriceSetHelp(t *testing.T) {
	out, _, code := run(map[string]string{"HOME": t.TempDir()}, "", "price", "set", "--help")
	if code != cli.ExitOK {
		t.Fatalf("exit %d\n%s", code, out)
	}
	for _, want := range []string{
		"[--rule 'k=v,k=v:N']", "[--unit-name S]", "[--included]",
		"\n  --included ", "the operator's plan or allowance pays for these calls: they cost 0, as subscription; takes no rate (use --clear)",
		"\n  --rule value ", "a unit price rule: facts that must all match, then USD per unit; repeat for more rules, first match wins",
		"\n  --unit-name string ", "what a vendor_unit is called, for people (billable_tokens, credits); never priced",
		"\n  --audio-input float ", "USD per million audio input tokens",
		"\n  --image-input float ", "USD per million image input tokens",
		"\n  --audio-output float ", "USD per million audio output tokens",
		"\n  --image-output float ", "USD per million image output tokens",
		"what one unit is: second, character, image, page, request, item or vendor_unit",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("price set --help has no %q:\n%s", want, out)
		}
	}
}

// priceSetLaneModel is img-x with vendor fake-a in two lanes: sync at the model's price, and flex at a price of its own.
const priceSetLaneModel = `{"version": 3, "spec": {"types": ["chat"], "price": {"input": 1, "output": 2},
	"route": [{"vendors": [{"vendor": "fake-a", "vendor_model": "m"},
		{"vendor": "fake-a", "vendor_model": "m", "lane": "flex", "price": {"input": 0.5, "output": 1}}]}]}}`

// --lane changes only the vendor's entry in that lane; without it, every lane's entry of the vendor changes.
func TestPriceSetVendorLane(t *testing.T) {
	s := priceSetStart(t, priceSetLaneModel)
	if out, errOut, code := s.run(t, "--vendor", "fake-a", "--lane", "flex", "--input", "0.4"); code != cli.ExitOK {
		t.Fatalf("--lane flex: exit %d\n%s%s", code, out, errOut)
	}
	_, p := s.put(t)
	if vs := p.Spec.Route[0].Vendors; vs[0].Price != nil || !reflect.DeepEqual(vs[1].Price, &core.Price{Input: 0.4, Output: 1}) {
		t.Fatalf("--lane flex: sync price %+v, flex price %+v; want the sync entry left alone and flex input 0.4", vs[0].Price, vs[1].Price)
	}
	if out, errOut, code := s.run(t, "--vendor", "fake-a", "--lane", "sync", "--output", "3"); code != cli.ExitOK {
		t.Fatalf("--lane sync: exit %d\n%s%s", code, out, errOut)
	}
	_, p = s.put(t)
	if vs := p.Spec.Route[0].Vendors; !reflect.DeepEqual(vs[0].Price, &core.Price{Input: 1, Output: 3}) ||
		!reflect.DeepEqual(vs[1].Price, &core.Price{Input: 0.5, Output: 1}) {
		t.Fatalf("--lane sync: sync price %+v, flex price %+v; want sync output 3 and flex left alone", vs[0].Price, vs[1].Price)
	}
	if out, errOut, code := s.run(t, "--vendor", "fake-a", "--output", "3"); code != cli.ExitOK {
		t.Fatalf("no --lane: exit %d\n%s%s", code, out, errOut)
	}
	_, p = s.put(t)
	if vs := p.Spec.Route[0].Vendors; !reflect.DeepEqual(vs[0].Price, &core.Price{Input: 1, Output: 3}) ||
		!reflect.DeepEqual(vs[1].Price, &core.Price{Input: 0.5, Output: 3}) {
		t.Fatalf("no --lane: sync price %+v, flex price %+v; want output 3 on both", vs[0].Price, vs[1].Price)
	}

	n, _ := s.put(t)
	_, errOut, code := s.run(t, "--vendor", "fake-a", "--lane", "batch", "--input", "1")
	if code != cli.ExitError || errOut != "error: vendor fake-a has no batch entry in the route of model img-x\n" {
		t.Fatalf("--lane batch: exit %d, stderr %q", code, errOut)
	}
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"--lane", "flex", "--input", "1"}, "--lane picks one of a route vendor's entries: give --vendor too"},
		{[]string{"--vendor", "fake-a", "--lane", "fast", "--input", "1"}, `--lane must be sync, flex or batch, got "fast"`},
	} {
		_, errOut, code := s.run(t, c.args...)
		if code != cli.ExitUsage || !strings.Contains(errOut, c.want) {
			t.Errorf("price set %s: exit %d, stderr %q; want 2 and %q", strings.Join(c.args, " "), code, errOut, c.want)
		}
	}
	if after, _ := s.put(t); after != n {
		t.Fatalf("a refusal wrote: %d PUTs, want %d", after, n)
	}
}

// TestPriceReasonWithALineBreak checks that a reason HTTP cannot carry is a usage error that names the command
// and the flags, as a catalog command's is, and that price import then does not say running it again finishes it.
func TestPriceReasonWithALineBreak(t *testing.T) {
	const problem = "X-Bobr-Reason cannot hold a line break or another control character: " +
		"check --reason, --on-behalf-of, and the name, which a default reason repeats"
	s := priceSetStart(t, priceSetModel)
	_, errOut, code := s.run(t, "--per-unit", "0.05", "--reason", "a\nb")
	if n, _ := s.put(t); code != cli.ExitUsage || errOut != "bobr price set: "+problem+"\n" || n != 0 {
		t.Errorf("price set: exit %d, %d PUTs, stderr %q; want exit %d and only the problem", code, n, errOut, cli.ExitUsage)
	}

	file := filepath.Join(t.TempDir(), "prices.yaml")
	if err := os.WriteFile(file, []byte("prices:\n  - model: img-x\n    price: {per_unit: 0.05, unit_kind: image}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"BOBR_URL": s.url, "BOBR_KEY": "bobr_test", "HOME": t.TempDir()}
	_, errOut, code = run(env, "", "price", "import", file, "--reason", "a\nb")
	if n, _ := s.put(t); code != cli.ExitUsage || errOut != "bobr price import: "+problem+"\n" || n != 0 {
		t.Errorf("price import: exit %d, %d PUTs, stderr %q; want exit %d and only the problem", code, n, errOut, cli.ExitUsage)
	}
}
