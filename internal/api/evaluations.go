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
		out, won = resp, t
		return resp.Usage, nil
	}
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
