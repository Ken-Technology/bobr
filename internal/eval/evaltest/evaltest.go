// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package evaltest starts bobr in process with one fake vendor and builds models, datasets, suites and
// runs, for the evals tests. It never imports internal/eval: servertest imports the server, which does.
package evaltest

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// Env is bobr in process with one fake vendor: project demo, vendor fake-a (openai) on the fake vendor,
// model small-1 (price 1 and 2 USD per million tokens), group support, operation support.reply on small-1.
type Env struct {
	Srv  *servertest.Server
	Fake *fakevendor.Vendor
}

// poll is how long Wait sleeps between two reads of a run.
const poll = 20 * time.Millisecond

// Start starts the fake vendor and bobr with tweaks, and writes the vendor, model, group and operation.
func Start(t testing.TB, tweaks ...func(*api.Parts)) *Env {
	t.Helper()
	fake := fakevendor.Start(t)
	e := &Env{Srv: servertest.Start(t, tweaks...), Fake: fake}
	e.Put(t, core.KindVendor, "fake-a", core.VendorSpec{Adapter: "openai", BaseURL: fake.URL + "/v1"})
	e.Model(t, "small-1", 1, 2, core.Capabilities{})
	e.Put(t, core.KindGroup, "support", map[string]any{})
	e.Put(t, core.KindOperation, "support.reply", map[string]any{"group": "support", "type": "chat", "settings": map[string]any{"model": "small-1"}})
	return e
}

// Rules replaces the fake vendor's rules.
func (e *Env) Rules(rules ...fakevendor.Rule) { e.Fake.SetRules(rules) }

// Model adds a model routed to fake-a with its vendor model id equal to its name.
func (e *Env) Model(t testing.TB, name string, priceIn, priceOut float64, caps core.Capabilities) {
	t.Helper()
	e.Put(t, core.KindModel, name, core.ModelSpec{
		Types: []core.OperationType{core.TypeChat}, Capabilities: caps, Price: core.Price{Input: priceIn, Output: priceOut},
		Route: []core.Tier{{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: name}}}},
	})
}

// Put writes a registry object as JSON with the admin key (PUT /admin/v1/objects/{kind}/{name}).
func (e *Env) Put(t testing.TB, kind core.Kind, name string, spec any) {
	t.Helper()
	body, err := json.Marshal(map[string]any{"spec": spec})
	if err != nil {
		t.Fatalf("evaltest: put %s %s: %v", kind, name, err)
	}
	resp, out := e.Srv.Do(t, "PUT", "/admin/v1/objects/"+string(kind)+"/"+url.PathEscape(name), string(body), core.HeaderReason, "evaltest")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("evaltest: put %s %s: %d %s", kind, name, resp.StatusCode, out)
	}
}

// Case is a case with one user message.
func Case(id, text string) core.Case {
	return core.Case{ID: id, Input: core.Request{Messages: []core.Message{
		{Role: "user", Content: []core.ContentPart{{Type: core.PartText, Text: text}}},
	}}}
}

// Cases is c01..cNN, case cNN asking "[qNN] question NN".
func Cases(n int) []core.Case {
	out := make([]core.Case, n)
	for i := range out {
		out[i] = Case(fmt.Sprintf("c%02d", i+1), fmt.Sprintf("[q%02d] question %02d", i+1, i+1))
	}
	return out
}

// Dataset creates a cases dataset on operation op and puts the cases, through the routes.
func (e *Env) Dataset(t testing.TB, name, op string, cases ...core.Case) {
	t.Helper()
	path := "/admin/v1/eval/datasets/" + url.PathEscape(name)
	resp, out := e.Srv.Do(t, "PUT", path, `{"kind":"cases","operation":`+quote(op)+`}`, core.HeaderReason, "evaltest")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("evaltest: create dataset %s: %d %s", name, resp.StatusCode, out)
	}
	if len(cases) == 0 {
		return
	}
	body, err := json.Marshal(cases)
	if err != nil {
		t.Fatalf("evaltest: cases of %s: %v", name, err)
	}
	resp, out = e.Srv.Do(t, "POST", path+"/cases", string(body), core.HeaderReason, "evaltest")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("evaltest: put the cases of %s: %d %s", name, resp.StatusCode, out)
	}
}

func quote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// Suite writes a suite on support.reply over dataset with the scorers.
func (e *Env) Suite(t testing.TB, name, dataset string, scorers ...core.ScorerSpec) {
	t.Helper()
	e.Put(t, core.KindSuite, name, core.SuiteSpec{Operation: "support.reply", Dataset: dataset, Scorers: scorers})
}

// StartRun starts a run through POST /admin/v1/eval/runs with the admin key and answers it.
func (e *Env) StartRun(t testing.TB, in core.StartRun) *core.EvalRun {
	t.Helper()
	body, err := json.Marshal(in)
	if err != nil {
		t.Fatalf("evaltest: start run: %v", err)
	}
	resp, out := e.Srv.Do(t, "POST", "/admin/v1/eval/runs", string(body))
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("evaltest: start run: %d %s", resp.StatusCode, out)
	}
	var run core.EvalRun
	if err := json.Unmarshal(out, &run); err != nil {
		t.Fatalf("evaltest: start run: %v: %s", err, out)
	}
	return &run
}

// Wait polls the run until it is not running (at most 30 seconds) and answers it.
func (e *Env) Wait(t testing.TB, runID string) *core.EvalRun {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		run, err := e.Srv.Store.GetEvalRun(context.Background(), e.Srv.Project, runID)
		if err != nil {
			t.Fatalf("evaltest: wait for run %s: %v", runID, err)
		}
		if run.Status != core.RunRunning {
			return run
		}
		if time.Now().After(deadline) {
			t.Fatalf("evaltest: run %s is still running after 30 seconds", runID)
		}
		time.Sleep(poll)
	}
}

// Run is StartRun then Wait.
func (e *Env) Run(t testing.TB, in core.StartRun) *core.EvalRun {
	t.Helper()
	return e.Wait(t, e.StartRun(t, in).ID)
}

// Results answers every result of the run with its scores and output, through the store.
func (e *Env) Results(t testing.TB, runID string) []core.EvalResult {
	t.Helper()
	ctx := context.Background()
	list, _, err := e.Srv.Store.ListResults(ctx, e.Srv.Project, core.EvalResultFilter{RunID: runID})
	if err != nil {
		t.Fatalf("evaltest: results of run %s: %v", runID, err)
	}
	out := make([]core.EvalResult, 0, len(list))
	for _, r := range list {
		full, err := e.Srv.Store.GetResult(ctx, e.Keys(), e.Srv.Project, r.ID)
		if err != nil {
			t.Fatalf("evaltest: result %s: %v", r.ID, err)
		}
		out = append(out, *full)
	}
	return out
}

// Keys answers the server's eval keys (Srv.Parts.EvalKeys).
func (e *Env) Keys() core.EvalKeys { return e.Srv.Parts.EvalKeys }
