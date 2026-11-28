// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package runner runs the shared SDK test cases of sdk/testcases/cases. For each case it boots bobr on a
// fresh test database, a fake vendor fake-a, the registry of acceptance step 2 with the variant cases'
// operations (fixtures.go) and a gateway proxy it can stop and start; then it drives an SDK through the
// driver protocol (sdk/testcases/README.md) and checks what the SDK answered and what the vendor, the
// gateway and the ledger saw. A case that fails prints the tail of bobr's log (servertest.StartKeepingLog).
package runner

import (
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/otlp"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
	commonpb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/common/v1"
)

// Run runs every case of dir as a subtest, each with a fresh bobr, fake vendor, gateway and driver.
// A case whose RunCase returns problems fails with one t.Errorf line per problem.
func Run(t *testing.T, dir string, newDriver func(t *testing.T) Driver) {
	t.Helper()
	cases, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	runCases(t, cases, newDriver)
}

// parallelCases is how many cases run at once, at most. A case shares nothing with another: each has its own
// bobr, test database, fake vendor, gateway, temp dir and driver process. One after another, the cases took
// most of an SDK job. Four at once peak at about 80 connections to the test Postgres (each bobr opens up to
// about 30). A job that already runs several go test processes on one runner, as the Python job does, passes
// -parallel 1: four processes of four cases each were slower on a CI runner than four of one.
const parallelCases = 4

// runCases runs each case as a subtest, parallelCases at once, or as many as go test -parallel (GOMAXPROCS by
// default) when that is fewer: -parallel 1 runs them one after another. Each worker runs one case to its end,
// cleanups included, before it takes the next, so a case's time is its own and a timeout lists only the cases
// running.
func runCases(t *testing.T, cases []Case, newDriver func(t *testing.T) Driver) {
	t.Helper()
	next := make(chan Case)
	var wg sync.WaitGroup
	for range caseWorkers() {
		wg.Go(func() {
			for c := range next {
				t.Run(c.Name, func(t *testing.T) {
					for _, p := range RunCase(t, c, newDriver) {
						t.Errorf("%s", p)
					}
				})
			}
		})
	}
	for _, c := range cases {
		next <- c
	}
	close(next)
	wg.Wait()
}

// caseWorkers is parallelCases, or go test's -parallel when it is lower.
func caseWorkers() int {
	if f := flag.Lookup("test.parallel"); f != nil {
		if n, err := strconv.Atoi(f.Value.String()); err == nil && n >= 1 && n < parallelCases {
			return n
		}
	}
	return parallelCases
}

// RunCase runs one case on fixtures it starts under t (bobr, fake vendor, gateway, driver) and returns
// one line per problem, each starting "case <name>, step <n> (<kind>): ". It stops at the first failing step.
// The config message is step 0.
func RunCase(t *testing.T, c Case, newDriver func(t *testing.T) Driver) []string {
	t.Helper()
	srv := servertest.StartKeepingLog(t, lockResolver, fastBatchTick) // a failed case prints the log's tail
	// fake-a answers under a path of its own: a request another program sends to its port never counts.
	fakeA := fakevendor.StartIsolated(t)
	srv.RegisterSlice(t, fakeA, nil)
	registerCaseOperations(t, srv)
	gw := StartGateway(t, srv.URL)
	c, err := placeholders(c, map[string]string{
		"{{fake_a_url}}": fakeA.URL, "{{gateway_url}}": gw.URL(), "{{temp_dir}}": t.TempDir(),
	})
	if err != nil {
		return []string{fmt.Sprintf("case %s, step 0 (config): %v", c.Name, err)}
	}

	r := &caseRun{t: t, c: c, srv: srv, fakeA: fakeA, gw: gw, newDriver: newDriver}
	defer r.closeDriver()
	if problems := r.start(); len(problems) > 0 {
		return r.label(0, "config", problems)
	}
	if c.Feature != "" && !slices.Contains(r.features, c.Feature) {
		t.Skipf("driver does not list feature %q in its config answer; see sdk/testcases/README.md", c.Feature)
	}
	for _, need := range c.Needs {
		if !slices.Contains(r.features, need) {
			t.Skipf("needs %s, which this driver does not list in features", need)
		}
	}
	for i, s := range c.Steps {
		kind, _ := s.Kind()
		if problems := r.step(s); len(problems) > 0 {
			return r.label(i+1, kind, problems)
		}
	}
	return nil
}

// placeholders replaces each key of with by its value in every string of c.
func placeholders(c Case, with map[string]string) (Case, error) {
	b, err := json.Marshal(c)
	if err != nil {
		return c, err
	}
	s := string(b)
	for k, v := range with {
		quoted, _ := json.Marshal(v) // the value as it sits inside a JSON string
		s = strings.ReplaceAll(s, k, string(quoted[1:len(quoted)-1]))
	}
	var out Case
	if err := json.Unmarshal([]byte(s), &out); err != nil {
		return c, fmt.Errorf("replace the placeholders: %v", err)
	}
	out.Feature = c.Feature // not in JSON
	return out, nil
}

// fastBatchTick is a servertest tweak: the batch scheduler runs every second instead of every BOBR_BATCH_TICK, so a
// case's job is taken within a second of its start. It changes nothing when there is no such job.
func fastBatchTick(p *api.Parts) {
	for i := range p.Jobs {
		if p.Jobs[i].Name == "batch.scheduler" {
			p.Jobs[i].Every = time.Second
		}
	}
}

// caseRun is one case being run.
type caseRun struct {
	t         *testing.T
	c         Case
	srv       *servertest.Server
	fakeA     *fakevendor.Vendor
	gw        *Gateway
	newDriver func(t *testing.T) Driver
	d         Driver
	answers   []map[string]any  // every SDK answer of this case run, oldest first, for {{answer.<key>}}
	key       string            // the key of the last sdk_key step; "" means the case's key, else the admin key
	keys      int               // how many keys sdk_key steps made
	features  []string          // the features of the driver's last config answer
	saved     map[string]string // the values save kept, by name, for {{<name>}}
}

func (r *caseRun) label(n int, kind string, problems []string) []string {
	out := make([]string, len(problems))
	for i, p := range problems {
		out[i] = fmt.Sprintf("case %s, step %d (%s): %s", r.c.Name, n, kind, p)
	}
	return out
}

// start starts a driver and sends it the config message, which it must answer {"ok": true}.
func (r *caseRun) start() []string {
	r.d = r.newDriver(r.t)
	key := cmp.Or(r.key, r.c.Key, r.srv.AdminKey)
	vendorKeys := r.c.VendorKeys
	if vendorKeys == nil {
		vendorKeys = map[string]string{"fake-a": "sk-fake-a"}
	}
	msg := map[string]any{
		"op": "config", "url": r.gw.URL(), "key": key, "vendor_keys": vendorKeys,
		"timeout_ms": 5000, "resolve_ttl_ms": 300000,
	}
	if r.c.ConfigPath != "" {
		msg["config_path"] = r.c.ConfigPath
	}
	if r.c.PromptTTLMS != nil {
		msg["prompt_ttl_ms"] = *r.c.PromptTTLMS
	}
	if r.c.PromptCacheDir != "" {
		msg["prompt_cache_dir"] = r.c.PromptCacheDir
	}
	ans, err := r.d.Send(msg)
	if err != nil {
		return []string{err.Error()}
	}
	if out := matchAnswer(map[string]any{"ok": true}, ans); len(out) > 0 {
		return out
	}
	r.features = nil
	if f := ans["features"]; f != nil { // absent means none
		list, ok := f.([]any)
		for _, v := range list {
			s, isString := v.(string)
			ok = ok && isString
			r.features = append(r.features, s)
		}
		if !ok {
			return []string{"features must be an array of strings", "the driver answered " + cut(show(ans), 2000)}
		}
	}
	return nil
}

// matchAnswer is Match, then the whole answer when it differs: it shows what went wrong, an SDK error's message included.
func matchAnswer(want any, ans map[string]any) []string {
	out := Match(want, ans)
	if len(out) > 0 {
		out = append(out, "the driver answered "+cut(show(ans), 2000))
	}
	return out
}

func (r *caseRun) closeDriver() {
	if r.d == nil {
		return
	}
	if err := r.d.Close(); err != nil {
		r.t.Logf("case %s: %v", r.c.Name, err)
	}
	r.d = nil
}

// answerPlaceholder is {{answer.<key>}}: the string at <key> of the newest earlier SDK answer that has it.
var answerPlaceholder = regexp.MustCompile(`\{\{answer\.([a-z_]+)\}\}`)

// withAnswers replaces each {{answer.<key>}} in the strings of s by the string value at the top-level key <key> of
// the newest SDK answer of this case run that has it as a non-empty string. A key no answer has is a problem.
func (r *caseRun) withAnswers(s Step) (Step, []string) {
	b, err := json.Marshal(s)
	if err != nil {
		return s, []string{fmt.Sprintf("encode the step: %v", err)}
	}
	if !strings.Contains(string(b), "{{answer.") {
		return s, nil
	}
	var problems []string
	replaced := answerPlaceholder.ReplaceAllStringFunc(string(b), func(m string) string {
		key := answerPlaceholder.FindStringSubmatch(m)[1]
		for i := len(r.answers) - 1; i >= 0; i-- {
			if v, ok := r.answers[i][key].(string); ok && v != "" {
				quoted, _ := json.Marshal(v) // the value as it sits inside a JSON string
				return string(quoted[1 : len(quoted)-1])
			}
		}
		if p := "no earlier answer has " + key; !slices.Contains(problems, p) {
			problems = append(problems, p)
		}
		return m
	})
	if len(problems) > 0 {
		return s, problems
	}
	var out Step
	if err := json.Unmarshal([]byte(replaced), &out); err != nil {
		return s, []string{fmt.Sprintf("replace the answer placeholders: %v", err)}
	}
	return out, nil
}

// withSaved replaces each {{<name>}} in the strings of s by the value save kept under <name>.
func (r *caseRun) withSaved(s Step) (Step, []string) {
	if len(r.saved) == 0 {
		return s, nil
	}
	b, err := json.Marshal(s)
	if err != nil {
		return s, []string{fmt.Sprintf("encode the step: %v", err)}
	}
	text := string(b)
	for name, v := range r.saved {
		quoted, _ := json.Marshal(v) // the value as it sits inside a JSON string
		text = strings.ReplaceAll(text, "{{"+name+"}}", string(quoted[1:len(quoted)-1]))
	}
	var out Step
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		return s, []string{fmt.Sprintf("replace the saved placeholders: %v", err)}
	}
	return out, nil
}

// save keeps each field s.Save names: a string at the top level of the answer.
func (r *caseRun) save(s Step, ans map[string]any) []string {
	var out []string
	for _, name := range sortedKeys(s.Save) {
		v, ok := ans[s.Save[name]].(string)
		if !ok {
			out = append(out, fmt.Sprintf("save %s: the answer has no string %s", name, s.Save[name]))
			continue
		}
		if r.saved == nil {
			r.saved = map[string]string{}
		}
		r.saved[name] = v
	}
	if len(out) > 0 {
		out = append(out, "the driver answered "+cut(show(ans), 2000))
	}
	return out
}

// newKey makes a key of role in project demo with the admin key, then restarts the driver with it.
func (r *caseRun) newKey(role string) []string {
	r.keys++
	body, _ := json.Marshal(map[string]string{"name": fmt.Sprintf("case-%d", r.keys), "role": role})
	resp, b := r.srv.Do(r.t, "POST", "/admin/v1/keys", string(body), core.HeaderReason, "sdk case")
	if resp.StatusCode != http.StatusCreated {
		return []string{fmt.Sprintf("create a %s key: %d %s", role, resp.StatusCode, cut(string(b), 300))}
	}
	var out struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal(b, &out); err != nil || out.Key == "" {
		return []string{fmt.Sprintf("create a %s key: no key in %s", role, cut(string(b), 300))}
	}
	r.key = out.Key
	r.closeDriver()
	return r.start()
}

// step runs one step and returns its problems.
func (r *caseRun) step(s Step) []string {
	s, problems := r.withSaved(s)
	if len(problems) > 0 {
		return problems
	}
	s, problems = r.withAnswers(s)
	if len(problems) > 0 {
		return problems
	}
	switch {
	case s.SDK != nil:
		ans, err := r.d.Send(s.SDK)
		if err != nil {
			return []string{err.Error()}
		}
		r.answers = append(r.answers, ans)
		if s.Expect != nil {
			if out := matchAnswer(s.Expect, ans); len(out) > 0 {
				return out
			}
		}
		return r.save(s, ans)
	case s.Gateway != "":
		switch s.Gateway {
		case "stop":
			r.gw.Stop()
		case "start":
			r.gw.Start()
		case "unavailable":
			r.gw.Unavailable()
		}
	case s.SDKRestart:
		r.closeDriver()
		return r.start()
	case s.SDKKey != "":
		return r.newKey(s.SDKKey)
	case s.VendorScript != nil:
		replies := make([]fakevendor.Reply, len(s.VendorScript))
		for i, rs := range s.VendorScript {
			replies[i] = fakevendor.Reply{Status: rs.Status, RetryAfter: rs.RetryAfter, Body: rs.Body, Text: rs.Text,
				Delay: time.Duration(rs.DelayMS) * time.Millisecond}
		}
		r.fakeA.Script(replies...)
	case s.ExpectVendor != nil:
		return r.expectVendor(s.ExpectVendor)
	case s.ExpectGateway != nil:
		return r.expectGateway(s.ExpectGateway)
	case s.ExpectLedger != nil:
		return r.expectLedger(s.ExpectLedger)
	case s.Admin != nil:
		return r.admin(s.Admin)
	case s.ExpectScores != nil:
		return r.expectScores(s.ExpectScores)
	case s.ExpectTrace != nil:
		return r.expectTrace(s.ExpectTrace)
	case s.ExpectOTLP != nil:
		return r.expectOTLP(s.ExpectOTLP)
	case s.WaitBudgetState:
		r.srv.WaitBudgetState(r.t)
	}
	return nil
}

// expectScores reads the scores on one call of project demo with the admin key, or with e.TraceID those on one trace,
// and checks their count and, oldest first, each pattern of e.Scores.
func (r *caseRun) expectScores(e *ScoresExpect) []string {
	path := "/admin/v1/calls/" + e.CallID + "/scores"
	if e.TraceID != "" {
		path = "/admin/v1/traces/" + e.TraceID + "/scores"
	}
	resp, b := r.srv.Do(r.t, "GET", path, "")
	if resp.StatusCode != http.StatusOK {
		return []string{fmt.Sprintf("GET %s answered %d, want 200: %s", path, resp.StatusCode, cut(string(b), 500))}
	}
	var ans struct {
		Scores []any `json:"scores"`
	}
	if err := json.Unmarshal(b, &ans); err != nil {
		return []string{fmt.Sprintf("GET %s: the answer is not a score list (%v): %s", path, err, cut(string(b), 500))}
	}
	var out []string
	if len(ans.Scores) != e.Count {
		out = append(out, fmt.Sprintf("the call holds %d scores, want %d", len(ans.Scores), e.Count))
	}
	want := make([]any, 0, len(e.Scores))
	for _, p := range e.Scores {
		want = append(want, p)
	}
	got := ans.Scores
	if len(got) > len(want) {
		got = got[:len(want)]
	}
	for _, p := range Match(want, got) {
		out = append(out, "scores (oldest first) "+p)
	}
	return out
}

// admin sends one request to bobr with the admin key and X-Bobr-Reason. An answer other than the status asked
// (any 2xx when 0) is a problem.
func (r *caseRun) admin(a *AdminStep) []string {
	body := ""
	if a.Body != nil {
		b, err := json.Marshal(a.Body)
		if err != nil {
			return []string{fmt.Sprintf("encode the admin body: %v", err)}
		}
		body = string(b)
	}
	resp, b := r.srv.Do(r.t, a.Method, a.Path, body, core.HeaderReason, "sdk cases")
	if ok := resp.StatusCode == a.Status || a.Status == 0 && resp.StatusCode >= 200 && resp.StatusCode < 300; !ok {
		want := "a 2xx"
		if a.Status != 0 {
			want = fmt.Sprint(a.Status)
		}
		return []string{fmt.Sprintf("%s %s answered %d, want %s: %s", a.Method, a.Path, resp.StatusCode, want, cut(string(b), 500))}
	}
	return nil
}

func (r *caseRun) expectVendor(e *VendorExpect) []string {
	reqs := r.fakeA.Requests()
	var out []string
	if len(reqs) != e.Count {
		out = append(out, fmt.Sprintf("fake-a received %d requests, want %d", len(reqs), e.Count))
		out = append(out, requestsSeen(reqs, len(r.fakeA.Strays())))
	}
	if e.LastHeader == nil && e.LastBody == nil {
		return out
	}
	if len(reqs) == 0 {
		return append(out, "fake-a received no request, so there is no last one to check")
	}
	last := reqs[len(reqs)-1]
	out = append(out, headerProblems("last request", last.Header, e.LastHeader)...)
	if e.LastBody != nil {
		var body any
		if err := json.Unmarshal(last.Body, &body); err != nil {
			return append(out, fmt.Sprintf("the last request's body is not JSON (%v): %q", err, cut(string(last.Body), 300)))
		}
		for _, p := range Match(e.LastBody, body) {
			out = append(out, "last body "+p)
		}
	}
	return out
}

// requestsSeen lists fake-a's requests for a count that differs, oldest first: method, path, user agent and when each
// came, so the message names who sent them. strays is how many came to its port outside its path, which never count.
func requestsSeen(reqs []fakevendor.Request, strays int) string {
	seen := make([]string, len(reqs))
	for i, q := range reqs {
		seen[i] = fmt.Sprintf("%s %s from %q at %s", q.Method, q.Path, q.Header.Get("User-Agent"), q.ReceivedAt.Format("15:04:05.000"))
	}
	return fmt.Sprintf("fake-a's requests: [%s]; %d more came to its port outside its path and do not count", strings.Join(seen, "; "), strays)
}

func (r *caseRun) expectGateway(e *GatewayExpect) []string {
	var hits []SeenRequest
	for _, s := range r.gw.Seen() {
		if s.Route == e.Route {
			hits = append(hits, s)
		}
	}
	var out []string
	if len(hits) != e.Count {
		out = append(out, fmt.Sprintf("the gateway received %d requests on %s, want %d", len(hits), e.Route, e.Count))
	}
	if e.LastHeader == nil && e.LastQuery == nil && e.LastStatus == 0 {
		return out
	}
	if len(hits) == 0 {
		return append(out, fmt.Sprintf("the gateway received no request on %s, so there is no last one to check", e.Route))
	}
	last := hits[len(hits)-1]
	out = append(out, headerProblems("last request", last.Header, e.LastHeader)...)
	if e.LastStatus != 0 && last.Status != e.LastStatus {
		out = append(out, fmt.Sprintf("last request status: want %d, got %d", e.LastStatus, last.Status))
	}
	for _, k := range sortedKeys(e.LastQuery) {
		if got := last.Query.Get(k); got != e.LastQuery[k] {
			out = append(out, fmt.Sprintf("last request query %s: want %q, got %q", k, e.LastQuery[k], got))
		}
	}
	return out
}

// expectLedger first waits until the ledger writer has written every row it was given (Settle), so a
// row still queued counts and a case that expects N rows cannot pass before row N+1 lands. Then it
// polls project demo's ledger every 50 ms for up to 5 seconds and returns the last poll's problems
// when time runs out.
func (r *caseRun) expectLedger(e *LedgerExpect) []string {
	r.srv.Settle(r.t)
	deadline := time.Now().Add(5 * time.Second)
	for {
		out := r.ledgerProblems(e)
		if len(out) == 0 || time.Now().After(deadline) {
			return out
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func (r *caseRun) ledgerProblems(e *LedgerExpect) []string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	rows, _, err := r.srv.Store.ListCalls(ctx, r.srv.Project, core.CallFilter{Limit: 500})
	if err != nil {
		return []string{fmt.Sprintf("list the ledger: %v", err)}
	}
	var out []string
	if len(rows) != e.Count {
		out = append(out, fmt.Sprintf("the ledger holds %d rows, want %d", len(rows), e.Count))
	}
	got := make([]any, 0, len(e.Rows))
	for i := 0; i < len(rows) && i < len(e.Rows); i++ {
		b, err := json.Marshal(rows[i])
		if err != nil {
			return append(out, fmt.Sprintf("encode row %d: %v", i, err))
		}
		var v any
		_ = json.Unmarshal(b, &v)
		got = append(got, v)
	}
	for _, p := range Match(e.Rows, got) {
		out = append(out, "rows (newest first) "+p)
	}
	return out
}

// headerProblems checks that h holds each value of want; names are compared without case. The value "<any>"
// wants the header present with any value, "<absent>" wants it missing.
func headerProblems(what string, h http.Header, want map[string]string) []string {
	var out []string
	for _, k := range sortedKeys(want) {
		switch present := len(h.Values(k)) > 0; want[k] {
		case AnyValue:
			if !present {
				out = append(out, fmt.Sprintf("%s header %s: want a value, got none", what, k))
			}
			continue
		case AbsentValue:
			if present {
				out = append(out, fmt.Sprintf("%s header %s: want none, got %q", what, k, h.Get(k)))
			}
			continue
		}
		if got := h.Get(k); got != want[k] {
			out = append(out, fmt.Sprintf("%s header %s: want %q, got %q", what, k, want[k], got))
		}
	}
	return out
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// traceWait is how long expect_trace and expect_otlp poll before they fail: 10 seconds, since an app's exporter and
// bobr's ingest may still be at work after the driver answered. Tests shorten it.
var traceWait = 10 * time.Second

// poll runs check every 100 ms until it finds no problem or traceWait has passed, and returns its last problems.
func poll(check func() []string) []string {
	deadline := time.Now().Add(traceWait)
	for {
		out := check()
		if len(out) == 0 || time.Now().After(deadline) {
			return out
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// expectTrace polls GET /admin/v1/traces/{trace_id} with the admin key (Do settles the server first) until the trace
// holds exactly e.Spans spans and each pattern of e.Match matches one of them.
func (r *caseRun) expectTrace(e *TraceExpect) []string {
	path := "/admin/v1/traces/" + e.TraceID
	return poll(func() []string {
		resp, b := r.srv.Do(r.t, "GET", path, "")
		if resp.StatusCode != http.StatusOK {
			return []string{fmt.Sprintf("GET %s answered %d, want 200: %s", path, resp.StatusCode, cut(string(b), 500))}
		}
		var ans struct {
			Spans []map[string]any `json:"spans"`
		}
		if err := json.Unmarshal(b, &ans); err != nil {
			return []string{fmt.Sprintf("GET %s: the answer is not a trace (%v): %s", path, err, cut(string(b), 500))}
		}
		out := spanProblems("bobr stores", e.TraceID, e.Spans, e.Match, ans.Spans)
		if len(out) > 0 {
			out = append(out, "the stored spans: "+cut(show(ans.Spans), 2000))
		}
		return out
	})
}

// expectOTLP polls the OTLP exports the gateway kept until the spans of e.TraceID in them (one per span id) are
// exactly e.Spans, each pattern of e.Match matches one, and none holds an attribute e.Absent names.
func (r *caseRun) expectOTLP(e *OTLPExpect) []string {
	return poll(func() []string {
		spans, out := otlpSpans(r.gw.OTLPBodies(), e.TraceID)
		out = append(out, spanProblems("the exporter sent", e.TraceID, e.Spans, e.Match, spans)...)
		for _, s := range spans {
			attrs, _ := s["attributes"].(map[string]any)
			for _, k := range e.Absent {
				if _, ok := attrs[k]; ok { // the span and the attribute, never the value
					out = append(out, fmt.Sprintf("span %s (%v) holds %s, which must be absent", s["span_id"], s["name"], k))
				}
			}
		}
		if len(out) > 0 {
			var keys []string
			for _, s := range spans {
				attrs, _ := s["attributes"].(map[string]any)
				keys = append(keys, fmt.Sprintf("%s parent %q %q %v", s["span_id"], s["parent_span_id"], s["name"], slices.Sorted(maps.Keys(attrs))))
			}
			out = append(out, "the exported spans (attribute names only): "+cut(strings.Join(keys, "; "), 2000))
		}
		return out
	})
}

// spanProblems checks that spans are exactly want and that each pattern matches one of them.
func spanProblems(who, traceID string, want int, patterns []map[string]any, spans []map[string]any) []string {
	var out []string
	if len(spans) != want {
		out = append(out, fmt.Sprintf("%s %d spans of trace %s, want %d", who, len(spans), traceID, want))
	}
	for i, p := range patterns {
		if !slices.ContainsFunc(spans, func(s map[string]any) bool { return len(Match(p, s)) == 0 }) {
			out = append(out, fmt.Sprintf("match[%d] matches no span: %s", i, cut(show(p), 500)))
		}
	}
	return out
}

// otlpSpans decodes the kept bodies (gzip when Content-Encoding says so; protobuf for application/x-protobuf, else
// OTLP JSON) and returns the spans of traceID, one per span id in span id order, each as {"span_id",
// "parent_span_id", "name", "attributes": {key: value as a string}}. A body that does not decode is a problem.
func otlpSpans(bodies []OTLPBody, traceID string) ([]map[string]any, []string) {
	byID := map[string]map[string]any{}
	var out []string
	for i, b := range bodies {
		body := b.Body
		if strings.EqualFold(strings.TrimSpace(b.ContentEncoding), "gzip") {
			zr, err := gzip.NewReader(bytes.NewReader(body))
			if err == nil {
				body, err = io.ReadAll(io.LimitReader(zr, 64<<20))
			}
			if err != nil {
				out = append(out, fmt.Sprintf("OTLP body %d does not gunzip: %v", i, err))
				continue
			}
		}
		req, err := otlp.Decode(body, !strings.HasPrefix(strings.ToLower(b.ContentType), "application/x-protobuf"))
		if err != nil {
			out = append(out, fmt.Sprintf("OTLP body %d (%s) does not decode: %v", i, b.ContentType, err))
			continue
		}
		for _, rs := range req.GetResourceSpans() {
			for _, ss := range rs.GetScopeSpans() {
				for _, sp := range ss.GetSpans() {
					if hex.EncodeToString(sp.GetTraceId()) != traceID {
						continue
					}
					attrs := map[string]any{}
					for _, kv := range sp.GetAttributes() {
						attrs[kv.GetKey()] = attrString(kv.GetValue())
					}
					id := hex.EncodeToString(sp.GetSpanId())
					byID[id] = map[string]any{"span_id": id, "parent_span_id": hex.EncodeToString(sp.GetParentSpanId()),
						"name": sp.GetName(), "attributes": attrs}
				}
			}
		}
	}
	spans := make([]map[string]any, 0, len(byID))
	for _, id := range slices.Sorted(maps.Keys(byID)) {
		spans = append(spans, byID[id])
	}
	return spans, out
}

// attrString is an attribute value as a string: a string as is, a bool true or false, an int in decimal, a double in
// its shortest form, an array as the JSON of its items' strings.
func attrString(v *commonpb.AnyValue) string {
	switch x := v.GetValue().(type) {
	case *commonpb.AnyValue_StringValue:
		return x.StringValue
	case *commonpb.AnyValue_BoolValue:
		return strconv.FormatBool(x.BoolValue)
	case *commonpb.AnyValue_IntValue:
		return strconv.FormatInt(x.IntValue, 10)
	case *commonpb.AnyValue_DoubleValue:
		return strconv.FormatFloat(x.DoubleValue, 'g', -1, 64)
	case *commonpb.AnyValue_ArrayValue:
		items := []string{}
		for _, it := range x.ArrayValue.GetValues() {
			items = append(items, attrString(it))
		}
		b, _ := json.Marshal(items)
		return string(b)
	case *commonpb.AnyValue_BytesValue:
		return hex.EncodeToString(x.BytesValue)
	}
	return ""
}
