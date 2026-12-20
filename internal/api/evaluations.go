// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sync"

	"github.com/Ken-Technology/bobr/internal/adapter/bridge"
	"github.com/Ken-Technology/bobr/internal/core"
)

// evaluationResponse is the 200 body of POST /v1/evaluations (EvaluationResponse in api/openapi.yaml).
type evaluationResponse struct {
	ID       string             `json:"id"` // the call id
	Verdicts []core.EvalVerdict `json:"verdicts"`
	Usage    core.Usage         `json:"usage"` // without raw: the vendor's own object stays on the row
}

// evaluationBody is the body of POST /v1/evaluations: the request and the model it may name.
type evaluationBody struct {
	core.EvalRequest
	Model string `json:"model"`
}

// evaluations is POST /v1/evaluations: one verdict per (item, question) pair. bobr checks every answer before
// it accepts the attempt; a bad answer is bad_output, keeps the usage the vendor billed, and falls back.
func (a *API) evaluations(w http.ResponseWriter, r *http.Request) {
	body, ok := a.readCallBody(w, r, FormatAdmin, core.TypeEvaluation)
	if !ok {
		return
	}
	in := callInputFrom(r)
	in.Type = core.TypeEvaluation // first, so a refused body leaves an evaluation row
	var b evaluationBody
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	err := dec.Decode(&b)
	if err == io.EOF {
		err = errors.New("the body is empty")
	}
	if err == nil && dec.Decode(&struct{}{}) != io.EOF {
		err = errors.New("data after the JSON value")
	}
	if err != nil {
		a.refuse(w, FormatAdmin, in, http.StatusBadRequest, "invalid", "the body is not an evaluation request: "+err.Error())
		return
	}
	req := &b.EvalRequest
	if err := core.CheckEvalRequest(req); err != nil {
		a.refuse(w, FormatAdmin, in, http.StatusBadRequest, "invalid", err.Error())
		return
	}

	var out *core.EvalResponse // the answer that passed the check
	var won core.Target        // the target that gave it
	in.Model = b.Model
	in.Do = func(ctx context.Context, ad core.Adapter, t core.Target) (core.Usage, error) {
		var resp *core.EvalResponse
		var err error
		switch ev, ok := core.AdapterAs[core.Evaluator](ad); {
		case t.Via == core.TypeChat:
			resp, err = bridge.Evaluate(ctx, ad, t, req)
		case ok:
			resp, err = ev.Evaluate(ctx, t, req)
		default:
			err = core.ErrUnsupported
		}
		if errors.Is(err, core.ErrUnsupported) {
			return core.Usage{}, &core.VendorError{Kind: core.ErrBadRequest, Message: "bobr: vendor " + t.Vendor + " cannot serve evaluation"}
		}
		if resp == nil {
			if err == nil {
				err = errors.New("the adapter returned no answer") // the pipeline makes it server_error "bobr: ..."
			}
			return core.Usage{}, err
		}
		if err != nil {
			return resp.Usage, err
		}
		if err := core.CheckEval(req, resp); err != nil {
			return resp.Usage, &core.VendorError{Kind: core.ErrBadOutput, Message: "bobr: the answer failed the check: " + err.Error()}
		}
		resp.Verdicts = evaluationVerdicts(req, resp)
		out, won = resp, t
		return resp.Usage, nil
	}
	in.InputSize = evalInputSize(req)
	in.Capture = func() (request, response []byte) {
		answer, _ := json.Marshal(struct {
			Verdicts []core.EvalVerdict `json:"verdicts"`
			Usage    core.Usage         `json:"usage"`
		}{out.Verdicts, evaluationUsage(out)})
		return evaluationCapture(b.Model, req), answer
	}

	res := a.Call(r.Context(), in)
	setCallHeaders(w, res)
	if res.Err != nil {
		a.writeCallError(w, FormatAdmin, res)
		return
	}
	if res.Resolved != nil && !res.Resolved.Sensitive {
		source := out.ProbabilitySource
		if source == "" {
			source = core.ProbabilityVendor
		}
		a.p.Verdicts.Add(core.VerdictBatch{CallID: res.CallID, Project: won.Project, Operation: res.Resolved.Operation,
			Vendor: won.Vendor, VendorModel: won.VendorModel, At: a.p.Clock.Now(), Source: source,
			Rows: core.EvalVerdictRows(req, out)})
	}
	writeJSON(w, http.StatusOK, evaluationResponse{ID: res.CallID, Verdicts: out.Verdicts, Usage: evaluationUsage(out)})
}

// evalInputSize is an evaluation's CallInput.InputSize, for a route entry's max_input_tokens: at a via chat entry, the
// estimate of the chat request the bridge sends (bridge.EvalChat), made once; at any other, the estimate of the body
// the entry's adapter would send (core.EvalEncoder): a wire vendor's whole request, a mapped vendor's what its
// evaluation mapping builds from it, which may leave fields out. An adapter that cannot build its body, or a request
// it cannot encode, says nothing, and the entry stays: its attempt answers as before.
//
// A body costs time and memory in proportion to the request, to build and then to count, before the rate limits: for
// a request near bobr's 32 MiB body limit, about half a second and 460 MB of allocations to build a mapped body
// (BenchmarkEncodeEvalLarge), and a quarter of a second to count it when its text is in the alphabets most text uses,
// up to about a second for random bytes (BenchmarkJSONEstimate, BenchmarkTokenTally); a request of a few KB costs
// about a millisecond or less. A body depends only on its vendor (the adapter, and a mapped vendor's mapping) and
// the vendor model, so each pair is built at most once a call, however many entries share it, on any tier or tenant
// key. The attempt that sends builds its body again.
func evalInputSize(req *core.EvalRequest) func(context.Context, core.Adapter, core.Target) (int, bool) {
	chat := sync.OnceValues(func() (int, bool) {
		c, err := bridge.EvalChat(req)
		if err != nil {
			return 0, false // the schema cannot be built: the attempt refuses it
		}
		return inputEstimate(c), true
	})
	type estimate struct {
		n  int
		ok bool
	}
	var mu sync.Mutex
	made := map[[2]string]estimate{} // by vendor and vendor model
	return func(ctx context.Context, ad core.Adapter, t core.Target) (int, bool) {
		if t.Via == core.TypeChat {
			return chat()
		}
		key := [2]string{t.Vendor, t.VendorModel}
		mu.Lock()
		defer mu.Unlock()
		if e, ok := made[key]; ok {
			return e.n, e.ok
		}
		var e estimate
		if enc, ok := core.AdapterAs[core.EvalEncoder](ad); ok {
			if body, err := enc.EncodeEval(ctx, t, req); err == nil {
				e = estimate{jsonEstimate(body), true}
			}
		}
		made[key] = e
		return e.n, e.ok
	}
}

// evaluationVerdicts is resp's verdicts rebuilt in request order: one verdict per item, its answers in question
// order, each answer with only its own kind's fields and the reason. An abstained answer keeps no values. A
// vendor may split, reorder or pad its answer; the caller always gets this shape. CheckEval has passed, so every
// pair has exactly one answer.
func evaluationVerdicts(req *core.EvalRequest, resp *core.EvalResponse) []core.EvalVerdict {
	type pair struct{ item, question string }
	answers := make(map[pair]*core.EvalAnswer, len(req.Items)*len(req.Questions))
	for i := range resp.Verdicts {
		v := &resp.Verdicts[i]
		for k := range v.Answers {
			answers[pair{v.Item, v.Answers[k].Question}] = &v.Answers[k]
		}
	}
	verdicts := make([]core.EvalVerdict, len(req.Items))
	for i, it := range req.Items {
		verdicts[i] = core.EvalVerdict{Item: it.ID, Answers: make([]core.EvalAnswer, len(req.Questions))}
		for j, q := range req.Questions {
			a := answers[pair{it.ID, q.ID}]
			kept := core.EvalAnswer{Question: q.ID, Kind: q.Kind, Abstained: a.Abstained, Reason: a.Reason}
			switch {
			case a.Abstained:
			case q.Kind == core.EvalBoolean:
				kept.Boolean, kept.Probability = a.Boolean, a.Probability
			case q.Kind == core.EvalChoice:
				kept.Choice, kept.Probabilities, kept.Confidence = a.Choice, a.Probabilities, a.Confidence
			case q.Kind == core.EvalScore:
				kept.Score, kept.Level, kept.Probabilities = a.Score, a.Level, a.Probabilities
			}
			verdicts[i].Answers[j] = kept
		}
	}
	return verdicts
}

// evaluationCapture is the request side of an evaluation's capture: the model and the request as sent, with
// each item's text parts only, and a media list with one descriptor per image part, in request order.
func evaluationCapture(model string, req *core.EvalRequest) []byte {
	c := struct {
		Model string `json:"model,omitempty"`
		core.EvalRequest
		Media []core.CapturedMedia `json:"media,omitempty"`
	}{Model: model, EvalRequest: *req}
	c.Items = make([]core.EvalItem, len(req.Items))
	for i, it := range req.Items {
		it.Parts = nil
		for _, p := range req.Items[i].Parts {
			if p.Type == core.PartImage {
				c.Media = append(c.Media, core.DescribeMedia("input", core.MediaInput{URL: p.ImageURL}))
				continue
			}
			it.Parts = append(it.Parts, core.ContentPart{Type: p.Type, Text: p.Text})
		}
		c.Items[i] = it
	}
	b, _ := json.Marshal(c)
	return b
}

// evaluationUsage is the answer's usage without raw: the vendor's own object stays on the row.
func evaluationUsage(out *core.EvalResponse) core.Usage {
	u := out.Usage
	u.Raw = nil
	return u
}
