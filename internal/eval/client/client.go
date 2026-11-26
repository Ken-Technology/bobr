// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package client executes a client run for bobr eval run: it proves the subscription runners the run
// names, creates or resumes the run on the server, and executes it in this process through
// eval.ExecuteClient, with a runner generator, the gateway over HTTP and the server over HTTP.
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval"
	"github.com/Ken-Technology/bobr/internal/eval/subscription"
)

// Options is where the server is and how the client reaches it.
type Options struct {
	URL, Key string
	Getenv   func(string) string
	HTTP     *http.Client // nil: a client with a 5-minute timeout
	Log      *slog.Logger
}

// APIError is an answer of the server that is not 2xx.
type APIError struct {
	Status        int
	Code, Message string
}

func (e *APIError) Error() string {
	if e.Code == "" {
		return fmt.Sprintf("bobr answered %d: %s", e.Status, e.Message)
	}
	return e.Code + ": " + e.Message
}

// Unwrap answers the core error of the status: core.ErrInvalid for 400, ErrForbidden for 403,
// ErrNotFound for 404 and ErrConflict for 409.
func (e *APIError) Unwrap() error {
	switch e.Status {
	case http.StatusBadRequest:
		return core.ErrInvalid
	case http.StatusForbidden:
		return core.ErrForbidden
	case http.StatusNotFound:
		return core.ErrNotFound
	case http.StatusConflict:
		return core.ErrConflict
	}
	return nil
}

// RunnerError is a runner that is not installed or whose proof failed. Run and Resume answer it before
// they create or resume anything.
type RunnerError struct {
	Runner string
	Err    error
}

func (e *RunnerError) Error() string { return e.Err.Error() }
func (e *RunnerError) Unwrap() error { return e.Err }

// ErrNotClientRun is what Resume answers, wrapped, for a run the server executes.
var ErrNotClientRun = errors.New("not a client run")

type notClientError struct{ id string }

func (e notClientError) Error() string        { return fmt.Sprintf("run %s is not a client run", e.id) }
func (e notClientError) Is(target error) bool { return target == ErrNotClientRun }

// goneError is a post the server refused with 409: the run was stopped elsewhere.
type goneError struct {
	id, status string
	err        error
}

func (e *goneError) Error() string { return fmt.Sprintf("run %s is %s on the server", e.id, e.status) }
func (e *goneError) Unwrap() error { return e.err }

// The kinds bobr eval run executes.
var clientKinds = []string{core.CandidateRunner, core.CandidateVariant, core.CandidateStable, core.CandidateSettings}

// Run proves every runner in.Candidates and in.Baseline name, creates a client run and executes it. It
// answers the run as the server holds it at the end; an error after the run was created comes with the
// run as it was created, so the caller can name it.
func Run(ctx context.Context, o Options, in core.StartRun) (*core.EvalRun, error) {
	c := newConn(o)
	raws := slices.Clone(in.Candidates)
	if in.Baseline != "" {
		raws = append([]string{in.Baseline}, raws...)
	}
	var cands []core.Candidate
	for _, raw := range raws {
		cand, err := core.ParseCandidate(raw)
		if err != nil {
			continue // the server refuses it
		}
		if !slices.Contains(clientKinds, cand.Kind) {
			return nil, core.Errorf(core.ErrInvalid, "candidate %s: kind %s does not run in bobr eval run", cand.Raw, cand.Kind)
		}
		cands = append(cands, cand)
	}
	runners, err := prove(ctx, cands, o.Getenv)
	if err != nil {
		return nil, err
	}
	in.Executor = core.ExecutorClient
	var run core.EvalRun
	if err := c.do(ctx, http.MethodPost, "/admin/v1/eval/runs", nil, in, &run); err != nil {
		return nil, err
	}
	if run.Status != core.RunRunning {
		return &run, nil // created paused (the daily cap): bobr eval run --resume continues it
	}
	return c.execute(ctx, &run, false, runners)
}

// Resume continues a client run. An error after the run was read comes with the run as it was read.
func Resume(ctx context.Context, o Options, runID string) (*core.EvalRun, error) {
	c := newConn(o)
	var run core.EvalRun
	if err := c.do(ctx, http.MethodGet, "/admin/v1/eval/runs/"+url.PathEscape(runID), nil, nil, &run); err != nil {
		return nil, err
	}
	if run.Executor != core.ExecutorClient {
		return nil, notClientError{run.ID}
	}
	if !resumable(&run) {
		return nil, &goneError{id: run.ID, status: run.Status, err: core.Errorf(core.ErrConflict, "run %s is %s", run.ID, run.Status)}
	}
	runners, err := prove(ctx, run.Candidates, o.Getenv)
	if err != nil {
		return nil, err
	}
	return c.execute(ctx, &run, true, runners)
}

// resumable reports whether the server takes a resume of the run: running, paused, or stopped because
// its client was gone. Anything else is refused before the runners are proven.
func resumable(run *core.EvalRun) bool {
	return run.Status == core.RunRunning || run.Status == core.RunPaused ||
		run.Status == core.RunStopped && run.StopReason == core.StopClientGone
}

// prove makes each runner the candidates name and proves its subscription.
func prove(ctx context.Context, cands []core.Candidate, getenv func(string) string) (map[string]*subscription.Runner, error) {
	runners := map[string]*subscription.Runner{}
	for _, cand := range cands {
		if cand.Kind != core.CandidateRunner || runners[cand.Runner] != nil {
			continue
		}
		r, err := subscription.New(cand.Runner, getenv)
		if err != nil {
			return nil, &RunnerError{Runner: cand.Runner, Err: err}
		}
		if _, err := r.Check(ctx); err != nil {
			return nil, &RunnerError{Runner: cand.Runner, Err: err}
		}
		runners[cand.Runner] = r
	}
	return runners, nil
}

// execute runs the run in this process. A post the server refuses with 409 answers the run's status there.
// An error comes with run.
func (c *conn) execute(ctx context.Context, run *core.EvalRun, resume bool, runners map[string]*subscription.Runner) (*core.EvalRun, error) {
	rows := &rowLog{rows: map[string]core.CallRow{}}
	gw := gatewayGen{c: c}
	end, err := eval.ExecuteClient(ctx, run, eval.ClientOptions{
		Backend: &backend{c: c, rows: rows},
		Caller:  caller{c: c},
		Generators: map[string]eval.Generator{
			core.CandidateRunner:  &runnerGen{runners: runners, rows: rows},
			core.CandidateVariant: gw, core.CandidateStable: gw, core.CandidateSettings: gw,
		},
		Resume: resume,
		Log:    c.log,
	})
	if err == nil {
		return end, nil
	}
	if errors.Is(err, core.ErrConflict) && ctx.Err() == nil {
		var now core.EvalRun
		if c.do(ctx, http.MethodGet, "/admin/v1/eval/runs/"+url.PathEscape(run.ID), nil, nil, &now) == nil {
			err = &goneError{id: run.ID, status: now.Status, err: err}
		}
	}
	return run, err
}

// conn reaches the server.
type conn struct {
	url, key string
	http     *http.Client
	log      *slog.Logger
}

func newConn(o Options) *conn {
	c := &conn{url: strings.TrimRight(o.URL, "/"), key: o.Key, http: o.HTTP, log: o.Log}
	if c.http == nil {
		c.http = &http.Client{Timeout: 5 * time.Minute}
	}
	if c.log == nil {
		c.log = slog.New(slog.DiscardHandler)
	}
	return c
}

// maxAnswer bounds an answer the client reads.
const maxAnswer = 64 << 20

// Retries of a post or a finish that met a network error or a 5xx.
const (
	retries    = 3
	retryAfter = 2 * time.Second
)

// do sends one request and decodes a 2xx answer into out. Any other answer is an *APIError.
func (c *conn) do(ctx context.Context, method, path string, q url.Values, body, out any) error {
	u := c.url + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	var rd io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.key != "" {
		req.Header.Set("Authorization", "Bearer "+c.key)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer))
	if err != nil {
		return err
	}
	if resp.StatusCode/100 != 2 {
		return apiError(resp.StatusCode, data)
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("%s %s: the answer does not decode: %w", method, path, err)
	}
	return nil
}

// doRetried is do, retried 3 times, 2 seconds apart, on a network error or a 5xx: the server writes a
// result once per item, so a repeat writes nothing twice. retried reports whether it sent more than once.
func (c *conn) doRetried(ctx context.Context, method, path string, body, out any) (retried bool, err error) {
	for attempt := 0; ; attempt++ {
		err := c.do(ctx, method, path, nil, body, out)
		var ae *APIError
		var ne net.Error
		retry := errors.As(err, &ae) && ae.Status >= 500 || !errors.As(err, &ae) && err != nil && (errors.As(err, &ne) || errors.Is(err, io.ErrUnexpectedEOF))
		if !retry || attempt == retries || ctx.Err() != nil {
			return attempt > 0, err
		}
		select {
		case <-ctx.Done():
			return true, err
		case <-time.After(retryAfter):
		}
	}
}

// apiError reads an error answer: {"error": {"code", "message"}}.
func apiError(status int, data []byte) *APIError {
	var body struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	e := &APIError{Status: status}
	if json.Unmarshal(data, &body) == nil && body.Error.Message != "" {
		e.Code, e.Message = body.Error.Code, body.Error.Message
	} else {
		e.Message = http.StatusText(status)
	}
	return e
}

// rowLog keeps each runner call's row, by call id, until its result is posted.
type rowLog struct {
	mu   sync.Mutex
	rows map[string]core.CallRow
}

func (l *rowLog) add(r core.CallRow) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.rows[r.CallID] = r
}

// backend is the server over HTTP.
type backend struct {
	c    *conn
	rows *rowLog
	mu   sync.Mutex // one post at a time
}

var _ eval.ClientBackend = (*backend)(nil)

func (b *backend) GetObject(ctx context.Context, kind core.Kind, name string) (*core.Object, error) {
	var obj core.Object
	if err := b.c.do(ctx, http.MethodGet, "/admin/v1/objects/"+url.PathEscape(string(kind))+"/"+url.PathEscape(name), nil, nil, &obj); err != nil {
		return nil, err
	}
	return &obj, nil
}

// ListCases reads the run's dataset as of its dataset time in its split, 5,000 cases a page.
func (b *backend) ListCases(ctx context.Context, run *core.EvalRun) ([]core.Case, error) {
	q := url.Values{"limit": {"5000"}, "split": {run.Split}}
	if run.DatasetAsOf != nil {
		q.Set("as_of", run.DatasetAsOf.UTC().Format(time.RFC3339Nano))
	}
	if run.Split == core.SplitHoldout || run.Split == core.SplitAll {
		q.Set("include_holdout", "true")
	}
	var all []core.Case
	for {
		var page struct {
			Cases      []core.Case `json:"cases"`
			NextCursor string      `json:"next_cursor"`
		}
		if err := b.c.do(ctx, http.MethodGet, "/admin/v1/eval/datasets/"+url.PathEscape(run.Dataset)+"/cases", q, nil, &page); err != nil {
			return nil, err
		}
		all = append(all, page.Cases...)
		if page.NextCursor == "" {
			return all, nil
		}
		q.Set("cursor", page.NextCursor)
	}
}

// ListResults reads every result the run holds, 1,000 a page.
func (b *backend) ListResults(ctx context.Context, runID string) ([]core.EvalResult, error) {
	q := url.Values{"limit": {"1000"}}
	var all []core.EvalResult
	for {
		var page struct {
			Results    []core.EvalResult `json:"results"`
			NextCursor string            `json:"next_cursor"`
		}
		if err := b.c.do(ctx, http.MethodGet, "/admin/v1/eval/runs/"+url.PathEscape(runID)+"/results", q, nil, &page); err != nil {
			return nil, err
		}
		all = append(all, page.Results...)
		if page.NextCursor == "" {
			return all, nil
		}
		q.Set("cursor", page.NextCursor)
	}
}

// postBody is PostResultsRequest.
type postBody struct {
	Results []core.EvalResult `json:"results"`
	Calls   []core.CallRow    `json:"calls,omitempty"`
	Reuse   []reuseKey        `json:"reuse,omitempty"`
	Resume  bool              `json:"resume,omitempty"`
}

// reuseKey is ReuseKey.
type reuseKey struct {
	CaseID        string     `json:"case_id"`
	CaseValidFrom *time.Time `json:"case_valid_from,omitempty"`
	ConfigHash    string     `json:"config_hash"`
	Repeat        int        `json:"repeat"`
}

// Post sends one batch with the runner call rows of its results, and drops those rows from the log once
// the server took them.
func (b *backend) Post(ctx context.Context, runID string, batch eval.ClientBatch) (eval.ClientAnswer, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	body := postBody{Results: batch.Results, Resume: batch.Resume}
	if body.Results == nil {
		body.Results = []core.EvalResult{}
	}
	for _, k := range batch.Reuse {
		w := reuseKey{CaseID: k.CaseID, ConfigHash: k.ConfigHash, Repeat: k.Repeat}
		if !k.CaseValidFrom.IsZero() {
			t := k.CaseValidFrom
			w.CaseValidFrom = &t
		}
		body.Reuse = append(body.Reuse, w)
	}
	b.rows.mu.Lock()
	for _, r := range batch.Results {
		if row, ok := b.rows.rows[r.GenCallID]; ok && r.GenCallID != "" {
			body.Calls = append(body.Calls, row)
		}
	}
	b.rows.mu.Unlock()
	var ans struct {
		Inserted int               `json:"inserted"`
		Reused   []core.EvalResult `json:"reused"`
	}
	if _, err := b.c.doRetried(ctx, http.MethodPost, "/admin/v1/eval/runs/"+url.PathEscape(runID)+"/results", body, &ans); err != nil {
		return eval.ClientAnswer{}, err
	}
	b.rows.mu.Lock()
	for _, row := range body.Calls {
		delete(b.rows.rows, row.CallID)
	}
	b.rows.mu.Unlock()
	return eval.ClientAnswer{Inserted: ans.Inserted, Reused: ans.Reused}, nil
}

// Finish ends the run on the server. A retry answered 409 may follow a finish the server made whose
// answer was lost: when the run is now as asked, that is the answer.
func (b *backend) Finish(ctx context.Context, runID string, s eval.Stop) (*core.EvalRun, error) {
	body := struct {
		Status     string     `json:"status"`
		StopReason string     `json:"stop_reason,omitempty"`
		ResumeAt   *time.Time `json:"resume_at,omitempty"`
	}{s.Status, s.Reason, s.ResumeAt}
	path := "/admin/v1/eval/runs/" + url.PathEscape(runID)
	var run core.EvalRun
	retried, err := b.c.doRetried(ctx, http.MethodPost, path+"/finish", body, &run)
	if err != nil && retried && errors.Is(err, core.ErrConflict) {
		var now core.EvalRun
		if b.c.do(ctx, http.MethodGet, path, nil, nil, &now) == nil && now.Status == s.Status {
			return &now, nil
		}
	}
	if err != nil {
		return nil, err
	}
	return &run, nil
}

// caller is the gateway over HTTP: POST /v1/calls with the CLI's key.
type caller struct{ c *conn }

var _ eval.Caller = caller{}

// callBody is NativeCallRequest.
type callBody struct {
	Operation  string         `json:"operation"`
	Model      string         `json:"model,omitempty"`
	Request    *core.Request  `json:"request"`
	Tenant     string         `json:"tenant,omitempty"`
	Entity     string         `json:"entity,omitempty"`
	Unit       string         `json:"unit,omitempty"`
	DeadlineMS int64          `json:"deadline_ms,omitempty"`
	Variant    string         `json:"variant,omitempty"`
	Run        string         `json:"run,omitempty"`
	Settings   *core.Settings `json:"settings,omitempty"`
}

// Call makes one call. The principal and the source of in are not sent: the key is the CLI's.
func (cl caller) Call(ctx context.Context, in api.CallInput) *api.CallResult {
	res := &api.CallResult{}
	raw, err := json.Marshal(callBody{Operation: in.Operation, Model: in.Model, Request: in.Request, Tenant: in.Tenant,
		Entity: in.Entity, Unit: in.Unit, DeadlineMS: in.DeadlineMS, Variant: in.Variant, Run: in.Run, Settings: in.Override})
	if err != nil {
		res.Err = core.Errorf(core.ErrInvalid, "the call does not encode")
		return res
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cl.c.url+"/v1/calls", bytes.NewReader(raw))
	if err != nil {
		res.Err = &core.VendorError{Kind: core.ErrUnavailable, Message: "cannot reach bobr"}
		return res
	}
	req.Header.Set("Content-Type", "application/json")
	if cl.c.key != "" {
		req.Header.Set("Authorization", "Bearer "+cl.c.key)
	}
	if cc := cacheControl(in.CacheControl); cc != "" {
		req.Header.Set(core.HeaderCacheControl, cc)
	}
	resp, err := cl.c.http.Do(req)
	if err != nil {
		res.Err = &core.VendorError{Kind: core.ErrUnavailable, Message: "cannot reach bobr"}
		return res
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer))
	res.CallID = resp.Header.Get(core.HeaderCallID)
	if err != nil {
		res.Err = &core.VendorError{Kind: core.ErrUnavailable, HTTPStatus: resp.StatusCode, Message: "the answer could not be read"}
		return res
	}
	if resp.StatusCode == http.StatusOK {
		var ans struct {
			CallID   string         `json:"call_id"`
			Response *core.Response `json:"response"`
			Vendor   string         `json:"vendor"`
			CostUSD  float64        `json:"cost_usd"`
			Attempts []struct {
				FellBack bool `json:"fell_back"`
			} `json:"attempts"`
		}
		if err := json.Unmarshal(data, &ans); err != nil {
			res.Err = &core.VendorError{Kind: core.ErrUnavailable, HTTPStatus: resp.StatusCode, Message: "the answer does not decode"}
			return res
		}
		if ans.CallID != "" {
			res.CallID = ans.CallID
		}
		res.Response, res.Vendor, res.CostUSD = ans.Response, ans.Vendor, ans.CostUSD
		for _, a := range ans.Attempts {
			res.FellBack = res.FellBack || a.FellBack
		}
		return res
	}
	var body struct {
		Error struct {
			Code    string         `json:"code"`
			Message string         `json:"message"`
			Kind    core.ErrorKind `json:"kind"`
		} `json:"error"`
	}
	_ = json.Unmarshal(data, &body)
	e := body.Error
	switch {
	case e.Kind != "":
		res.Err = &core.VendorError{Kind: e.Kind, HTTPStatus: resp.StatusCode, Message: e.Message}
		if e.Code == "budget_exceeded" {
			res.Budget = &core.BudgetMark{Action: core.BudgetBlocked, Budget: budgetName(resp.Header.Get(core.HeaderBudget))}
		}
	case resp.StatusCode == http.StatusBadRequest:
		res.Err = core.Errorf(core.ErrInvalid, "%s", e.Message)
	case resp.StatusCode == http.StatusNotFound:
		res.Err = core.Errorf(core.ErrNotFound, "%s", e.Message)
	default:
		res.Err = apiError(resp.StatusCode, data)
	}
	return res
}

// cacheControl writes X-Bobr-Cache-Control; "" for none.
func cacheControl(cc core.CacheControl) string {
	var parts []string
	if cc.NoCache {
		parts = append(parts, "no-cache")
	}
	if cc.NoStore {
		parts = append(parts, "no-store")
	}
	if cc.MaxAge > 0 {
		parts = append(parts, "max-age="+strconv.FormatInt(int64(cc.MaxAge/time.Second), 10))
	}
	return strings.Join(parts, ", ")
}

// budgetName reads name="..." from an X-Bobr-Budget dictionary; "" when it has none.
func budgetName(h string) string {
	i := strings.Index(h, `name="`)
	if i < 0 || (i > 0 && !strings.ContainsRune(", ", rune(h[i-1]))) {
		return ""
	}
	var b strings.Builder
	for j := i + len(`name="`); j < len(h); j++ {
		switch h[j] {
		case '\\':
			if j+1 < len(h) {
				j++
				b.WriteByte(h[j])
			}
		case '"':
			return b.String()
		default:
			b.WriteByte(h[j])
		}
	}
	return ""
}

// errorKind is a call error's kind, as the server's gateway generator reads it.
func errorKind(err error) string {
	var ve *core.VendorError
	switch {
	case err == nil:
		return ""
	case errors.As(err, &ve):
		return string(ve.Kind)
	case errors.Is(err, core.ErrNotFound):
		return "not_found"
	case errors.Is(err, core.ErrInvalid):
		return "invalid"
	}
	return "error"
}

// gatewayGen makes the call of a variant, stable or settings candidate through the gateway over HTTP.
// Its output is never reused on the client.
type gatewayGen struct{ c *conn }

func (gatewayGen) ConfigHash(context.Context, *eval.Exec, *eval.Item) (string, error) { return "", nil }

func (g gatewayGen) Generate(ctx context.Context, x *eval.Exec, it *eval.Item) (eval.Generation, error) {
	run := x.Run
	suite := run.Specs.Suite
	if suite == nil {
		return eval.Generation{}, fmt.Errorf("run %s has no suite", run.ID)
	}
	if x.Caller == nil {
		return eval.Generation{}, errors.New("the client run has no gateway")
	}
	meta := it.Case.Meta
	variant := it.Candidate.Variant
	if it.Candidate.Kind != core.CandidateVariant {
		// The stable variant, resolved as the server's gateway generator resolves it.
		q := url.Values{"operation": {suite.Operation}, "fallback": {"true"}}
		for k, v := range map[string]string{"tenant": meta.Tenant, "entity": meta.Entity, "unit": meta.Unit} {
			if v != "" {
				q.Set(k, v)
			}
		}
		var rs core.Resolved
		if err := g.c.do(ctx, http.MethodGet, "/admin/v1/resolve", q, nil, &rs); err != nil {
			if kind := errorKind(err); kind != "error" {
				return eval.Generation{ErrorKind: kind}, nil
			}
			return eval.Generation{}, err
		}
		variant = rs.Variant
	}
	req := it.Case.Input
	start := time.Now()
	res := x.Caller.Call(ctx, api.CallInput{
		Principal: eval.RunPrincipal(run), Operation: suite.Operation,
		Tenant: meta.Tenant, Entity: meta.Entity, Unit: meta.Unit, Request: &req,
		Run: run.ID, Source: core.SourceEval, CacheControl: core.CacheControl{NoCache: true, NoStore: true},
		Variant: variant, Override: it.Candidate.Override,
	})
	return eval.Generation{
		Output: res.Response, GenCallID: res.CallID, CostUSD: res.CostUSD, LatencyMS: time.Since(start).Milliseconds(),
		ErrorKind: errorKind(res.Err), Budget: res.Budget, NoStore: res.Resolved != nil && res.Resolved.Sensitive,
	}, nil
}

// runnerGen answers a runner candidate's items on its subscription runner, one Runner per name, and logs
// each call's row until its result is posted.
type runnerGen struct {
	runners map[string]*subscription.Runner
	rows    *rowLog
}

func (g *runnerGen) ConfigHash(_ context.Context, _ *eval.Exec, it *eval.Item) (string, error) {
	p, err := subscription.PromptFrom(it.Candidate.Model, it.Case.Input)
	if err != nil {
		return "", err
	}
	return subscription.ConfigHash(it.Candidate.Runner, it.Candidate.Model, p.System, p.User, it.Repeat), nil
}

func (g *runnerGen) Generate(ctx context.Context, _ *eval.Exec, it *eval.Item) (eval.Generation, error) {
	cand := it.Candidate
	r := g.runners[cand.Runner]
	if r == nil {
		return eval.Generation{}, fmt.Errorf("runner %s was not proven", cand.Runner)
	}
	p, err := subscription.PromptFrom(cand.Model, it.Case.Input)
	if err != nil {
		return eval.Generation{ErrorKind: "invalid"}, nil
	}
	started := time.Now().UTC()
	ans, err := r.Run(ctx, p)
	switch {
	case errors.Is(err, subscription.ErrProof):
		return eval.Generation{}, fmt.Errorf("%w: %w", eval.ErrStopRun, err)
	case err != nil && ctx.Err() != nil:
		return eval.Generation{}, err
	}
	id := core.NewID()
	row := core.CallRow{ID: id, CallID: id, StartedAt: started, Vendor: "runner." + cand.Runner, Model: cand.Model}
	if err != nil {
		row.Status, row.ErrorKind, row.LatencyMS = "error", core.ErrServer, time.Since(started).Milliseconds()
		g.rows.add(row)
		return eval.Generation{ErrorKind: "error", GenCallID: id, LatencyMS: row.LatencyMS}, nil
	}
	row.Status, row.VendorModel, row.Usage, row.LatencyMS, row.FinishReason = "ok", ans.VendorModel, ans.Usage, ans.LatencyMS, "stop"
	g.rows.add(row)
	return eval.Generation{
		Output: &core.Response{VendorModel: ans.VendorModel, Content: []core.ContentPart{{Type: core.PartText, Text: ans.Text}},
			FinishReason: "stop", Usage: ans.Usage},
		GenCallID: id, LatencyMS: ans.LatencyMS,
	}, nil
}
