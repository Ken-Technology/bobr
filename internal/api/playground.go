// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"runtime/debug"
	"slices"
	"sync"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/prompts"
)

// The playground: up to four real calls side by side, each through the gateway's own pipeline (Call), as test
// spend. Each column is one call with the run tag "playground-<uuid>", so its rows are tagged, the test spend
// admitter caps it and it registers no operation.

// maxPlaygroundColumns is the most columns one run takes.
const maxPlaygroundColumns = 4

// playgroundBody is the body of POST /admin/v1/playground/runs (PlaygroundRunRequest in api/openapi.yaml).
type playgroundBody struct {
	Variables json.RawMessage    `json:"variables,omitempty"` // read with core.ParseVariables
	Messages  []core.Message     `json:"messages,omitempty"`
	Columns   []playgroundColumn `json:"columns"`
}

// playgroundColumn is one call of a run (PlaygroundColumn).
type playgroundColumn struct {
	Operation   string             `json:"operation,omitempty"`
	Model       string             `json:"model,omitempty"`
	Variant     string             `json:"variant,omitempty"`
	Prompt      *core.PromptRef    `json:"prompt,omitempty"`
	Draft       json.RawMessage    `json:"draft,omitempty"` // an unsaved core.PromptSpec of prompt.name
	Thinking    core.ThinkingLevel `json:"thinking,omitempty"`
	MaxTokens   int                `json:"max_tokens,omitempty"`
	Temperature *float64           `json:"temperature,omitempty"`
}

// playgroundAnswer is the 200 answer (PlaygroundRunResult).
type playgroundAnswer struct {
	Run     string             `json:"run"` // "playground-<uuid>"
	Columns []playgroundResult `json:"columns"`
}

// playgroundResult is one column's answer (PlaygroundColumnResult): its call, or its error.
type playgroundResult struct {
	CallID    string                 `json:"call_id,omitempty"`
	Operation string                 `json:"operation,omitempty"`
	Variant   string                 `json:"variant,omitempty"`
	Model     string                 `json:"model,omitempty"`
	Vendor    string                 `json:"vendor,omitempty"`
	Prompt    *core.PromptVersionRef `json:"prompt,omitempty"`   // the version filled; 0 for a draft
	Request   *core.Request          `json:"request,omitempty"`  // the request after the fill
	Response  *core.Response         `json:"response,omitempty"` // the vendor's answer, as the native route gives it
	Usage     *core.Usage            `json:"usage,omitempty"`
	CostUSD   float64                `json:"cost_usd"`
	LatencyMS int64                  `json:"latency_ms"`
	Error     *playgroundError       `json:"error,omitempty"`
}

// playgroundError is one column's error, as writeCallError writes an admin error, with its status.
type playgroundError struct {
	Status  int    `json:"status"`
	Code    string `json:"code"`
	Message string `json:"message"`
	Kind    string `json:"kind,omitempty"`
}

// createPlaygroundRun serves POST /admin/v1/playground/runs. The body is checked whole before any call, so a
// bad body makes no call and writes no row. Then each column is one Call, all at the same time, and the run
// answers 200 with every column's answer or error: one column's error never hides another's answer.
func (a *API) createPlaygroundRun(w http.ResponseWriter, r *http.Request) {
	var body playgroundBody
	if err := readJSON(w, r, 2<<20, &body); err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	values, drafts, msg := checkPlaygroundBody(&body)
	if msg != "" {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", msg)
		return
	}

	run := core.PlaygroundRunPrefix + core.NewID()
	results := make([]playgroundResult, len(body.Columns))
	var wg sync.WaitGroup
	for i := range body.Columns {
		wg.Go(func() { results[i] = a.playgroundColumnSafely(r, run, &body, i, drafts[i], values) })
	}
	wg.Wait()
	writeJSON(w, http.StatusOK, playgroundAnswer{Run: run, Columns: results})
}

// playgroundColumnSafely is playgroundColumn with a panic recovered. A column runs in its own goroutine, out of
// reach of the route's own recover, so an adapter that panics on a vendor's garbage would end the process: the
// panic is logged and the column answers 500 internal, and the other columns' answers stand.
func (a *API) playgroundColumnSafely(r *http.Request, run string, body *playgroundBody, i int, draft *core.PromptSpec, values map[string]string) (out playgroundResult) {
	defer func() {
		if recover() != nil { // the stack only: the value might hold request text
			a.p.Log.Error("playground column panicked", "run", run, "column", i+1, "stack", string(debug.Stack()))
			out = playgroundResult{Error: &playgroundError{Status: http.StatusInternalServerError, Code: "internal",
				Message: "internal error; the server log has the details"}}
		}
	}()
	return a.playgroundColumn(r, run, body, i, draft, values)
}

// checkPlaygroundBody checks a run's body and answers its variables and each column's decoded draft (nil for
// none), or the message of the first refusal. N in a message is a 1-based number.
func checkPlaygroundBody(body *playgroundBody) (values map[string]string, drafts []*core.PromptSpec, msg string) {
	if len(body.Columns) == 0 || len(body.Columns) > maxPlaygroundColumns {
		return nil, nil, fmt.Sprintf("a run takes 1 to %d columns", maxPlaygroundColumns)
	}
	for i, m := range body.Messages {
		switch m.Role {
		case core.RoleSystem, core.RoleUser, core.RoleAssistant:
		default:
			return nil, nil, fmt.Sprintf("message %d has role %s; use system, user or assistant", i+1, m.Role)
		}
	}
	values, err := core.ParseVariables(body.Variables) // its message names variables, never their values
	if err != nil {
		return nil, nil, err.Error()
	}
	drafts = make([]*core.PromptSpec, len(body.Columns))
	for i, c := range body.Columns {
		n := i + 1
		switch {
		case c.Operation == "" && c.Model == "":
			return nil, nil, fmt.Sprintf("column %d names no operation and no model", n)
		case c.Variant != "" && c.Operation == "":
			return nil, nil, fmt.Sprintf("column %d names a variant but no operation", n)
		}
		if p := c.Prompt; p != nil {
			switch {
			case p.Label != "" && p.Version != 0:
				return nil, nil, fmt.Sprintf("column %d: set prompt.label or prompt.version, not both", n)
			case p.Version < 0:
				return nil, nil, fmt.Sprintf("column %d: prompt.version must be 1 or more", n)
			case !core.ValidObjectName(core.KindPrompt, p.Name):
				return nil, nil, fmt.Sprintf("column %d: %s is not a valid prompt name", n, p.Name)
			}
		}
		raw := bytes.TrimSpace(c.Draft)
		if len(raw) == 0 || string(raw) == "null" {
			continue
		}
		if c.Prompt == nil || c.Prompt.Label != "" || c.Prompt.Version != 0 {
			return nil, nil, fmt.Sprintf("column %d: a draft needs prompt.name and no label or version", n)
		}
		v, err := core.DecodeSpec(core.KindPrompt, raw)
		if err != nil {
			return nil, nil, fmt.Sprintf("column %d: %s", n, err.Error())
		}
		switch s := v.(type) {
		case *core.PromptSpec:
			drafts[i] = s
		case core.PromptSpec:
			drafts[i] = &s
		default: // never run the saved prompt of that name in the draft's place
			return nil, nil, fmt.Sprintf("column %d: the draft is not a prompt spec", n)
		}
	}
	return values, drafts, ""
}

// playgroundColumn runs column i of body as one Call and answers its result. draft is the column's decoded
// draft, nil for none. values are never logged.
func (a *API) playgroundColumn(r *http.Request, run string, body *playgroundBody, i int, draft *core.PromptSpec, values map[string]string) playgroundResult {
	col := body.Columns[i]
	ctx := r.Context()
	project := principal(r).Project

	// The column's prompt, which the fill step uses in place of any the operation binds.
	if col.Prompt != nil {
		var rp *core.ResolvedPrompt
		var err error
		if draft != nil {
			rp, err = prompts.LoadDraft(ctx, a.p.Store, project, col.Prompt.Name, *draft)
		} else {
			rp, err = prompts.Load(ctx, a.p.Store, project, *col.Prompt)
		}
		if err != nil {
			return playgroundResult{Error: a.columnError("", err, nil)}
		}
		ctx = prompts.WithDraft(ctx, rp)
	}

	var override *core.Settings
	if col.Model != "" || col.Thinking != core.ThinkingUnset || col.MaxTokens != 0 || col.Temperature != nil {
		override = &core.Settings{Model: col.Model, Thinking: col.Thinking, MaxTokens: col.MaxTokens, Temperature: col.Temperature}
	}
	req := &core.Request{Format: "native", Messages: playgroundMessages(body.Messages), Variables: maps.Clone(values)}

	start := time.Now()
	res := a.Call(ctx, CallInput{Principal: principal(r), Operation: col.Operation, Model: col.Model, Variant: col.Variant,
		Request: req, Run: run, Source: core.SourcePlayground, Override: override})
	out := playgroundResult{CallID: res.CallID, CostUSD: res.CostUSD, LatencyMS: time.Since(start).Milliseconds()}
	if n := len(res.Rows); n > 0 {
		row := res.Rows[n-1]
		out.Operation, out.Variant, out.Model, out.Vendor = row.Operation, row.Variant, row.Model, row.Vendor
	}
	if res.Prompt.Name != "" {
		out.Prompt = &core.PromptVersionRef{Name: res.Prompt.Name, Version: res.Prompt.Version}
	}
	if res.Err != nil {
		out.Error = a.columnError(res.CallID, res.Err, res)
	} else if res.Response != nil {
		// Extra holds answer fields of the vendor's own format, which only a route of that format writes back.
		resp := *res.Response
		resp.Extra = nil
		out.Response, out.Usage = &resp, &resp.Usage
	}
	if res.Resolved != nil {
		out.Request = a.playgroundShown(ctx, res.Resolved, body.Messages, values, res.lastSent)
	}
	return out
}

// playgroundShown replays the fill on a fresh copy of the column's request: Fill is a pure function of the
// resolved settings, the prompt on ctx and the request, so it gives what the pipeline sent, with the registry's
// max tokens, temperature and thinking level applied as Call applies them. The max tokens and thinking level are
// then those sent, the last attempt's (sent; nil when none ran): its route entry's caps, the capabilities' map and
// any step down applied. It writes no row. A fill that fails (a missing variable) shows the messages with no
// system. The variables are left out.
func (a *API) playgroundShown(ctx context.Context, rs *core.Resolved, messages []core.Message, values map[string]string,
	sent *core.Request) *core.Request {
	shown := core.Request{Format: "native", Messages: playgroundMessages(messages), Variables: maps.Clone(values)}
	if rs.Settings.MaxTokens > 0 {
		shown.MaxTokens = rs.Settings.MaxTokens
	}
	if t := rs.Settings.Temperature; t != nil {
		temp := *t
		shown.Temperature = &temp
	}
	if _, err := a.p.Prompts.Fill(ctx, rs, &shown, ""); err != nil {
		return &core.Request{Format: "native", Messages: playgroundMessages(messages)}
	}
	if rs.Settings.Thinking != core.ThinkingUnset {
		shown.Thinking = rs.Settings.Thinking // the registry wins over a level the fill set
	}
	if sent != nil {
		shown.MaxTokens, shown.Thinking = sent.MaxTokens, sent.Thinking
	}
	shown.Variables = nil
	return &shown
}

// playgroundMessages is a copy of the run's messages, an empty list for none. Fill replaces a slice instead of
// writing into it, so the copies may share their parts.
func playgroundMessages(messages []core.Message) []core.Message {
	if messages == nil {
		return []core.Message{}
	}
	return slices.Clone(messages)
}

// columnError writes one column's error the way writeCallError writes an admin error: a refusal with its own
// status, code, kind and message; a tenant's rejected key as 502 tenant_key_rejected; a 500 logged and answered
// with fixed text; a vendor error as vendor_error with its kind, except budget and privacy, which keep their own
// code. res is nil for an error before any call.
func (a *API) columnError(callID string, err error, res *CallResult) *playgroundError {
	if rf := refusalOf(err); rf != nil {
		return &playgroundError{Status: rf.Status, Code: rf.Code, Message: rf.Message, Kind: string(rf.Kind)}
	}
	if res != nil {
		if msg, kind, ok := tenantKeyRejected(res); ok {
			return &playgroundError{Status: http.StatusBadGateway, Code: core.CodeTenantKeyRejected, Message: msg, Kind: string(kind)}
		}
	}
	status, code := callErrorStatus(err)
	out := &playgroundError{Status: status, Code: code, Message: err.Error()}
	var ve *core.VendorError
	switch {
	case status == http.StatusInternalServerError:
		a.p.Log.Error("playground call failed", "call_id", callID, "err", err)
		out.Message = "internal error; the server log has the details"
	case errors.As(err, &ve):
		if res != nil {
			out.Message = callErrorMessage(res)
		}
		out.Kind = string(ve.Kind)
		if ve.Kind != core.ErrBudget && ve.Kind != core.ErrPrivacy {
			out.Code = "vendor_error"
		}
	}
	if out.Kind == "" && out.Code == codeBudget {
		out.Kind = string(core.ErrBudget)
	}
	return out
}
