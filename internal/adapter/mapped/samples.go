// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package mapped

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// SampleResult is one sample run: what bobr would send, what it would answer, and whether it passed.
type SampleResult struct {
	Index     int                `json:"index"` // 1-based, over the vendor's whole samples list
	Type      core.OperationType `json:"type"`
	Passed    bool               `json:"passed"`
	Request   json.RawMessage    `json:"request,omitempty"` // the mapped body
	Answer    json.RawMessage    `json:"answer,omitempty"`  // the canonical answer
	Usage     *core.Usage        `json:"usage,omitempty"`
	ErrorKind string             `json:"error_kind,omitempty"` // a non-2xx sample: the kind bobr would answer, the error mapping's or the standard table's
	Error     string             `json:"error,omitempty"`      // why it failed: "mapping.<type>.<field>: <what>"
}

// checkTimeout bounds the samples of one check.
const checkTimeout = 10 * time.Second

// vendorKinds are the error kinds a vendor may name. bobr's own kinds (budget, circuit_open, limited, canceled,
// privacy, expired) are never taken from a vendor.
var vendorKinds = map[core.ErrorKind]bool{
	core.ErrRateLimit: true, core.ErrServer: true, core.ErrTimeout: true, core.ErrEmptyOutput: true,
	core.ErrBadOutput: true, core.ErrBilling: true, core.ErrRefused: true, core.ErrAuth: true,
	core.ErrBadRequest: true, core.ErrContextLength: true, core.ErrUnavailable: true,
}

// passed holds the hashes of the mappings and samples that passed check, so a snapshot load does not run them again.
// Only a pass is kept: a failure may have been a deadline.
var passed = struct {
	sync.Mutex
	m map[[32]byte]bool
}{m: map[[32]byte]bool{}}

// check is the mapped adapter's AdapterInfo.Check. It runs after core's validateMapping, which already refuses the
// shape problems (an empty mapping, a type that cannot be mapped, a bad method or path, a missing expression, a
// refuse with no usage, a sample of a type with no mapping, a mapped type with no sample). It compiles every
// expression and runs every sample, requires a type with a refuse to have a 2xx sample the refuse lets stand (a
// refused sample runs no response), and returns every problem joined by "; ".
func check(spec core.VendorSpec) error {
	raw, _ := json.Marshal(struct {
		Mapping map[core.OperationType]core.Mapping `json:"mapping"`
		Samples []core.Sample                       `json:"samples"`
	}{spec.Mapping, spec.Samples})
	key := sha256.Sum256(raw)
	passed.Lock()
	ok := passed.m[key]
	passed.Unlock()
	if ok {
		return nil
	}

	var problems []string
	broken := map[core.OperationType]bool{}
	for _, t := range sortedTypes(spec.Mapping) {
		m, field := spec.Mapping[t], "mapping."+string(t)
		if _, ok := kinds[t]; !ok {
			problems = append(problems, fmt.Sprintf("%s: %s needs a wire vendor or a built-in adapter", field, t))
			broken[t] = true
			continue
		}
		if p := strings.NewReplacer("{model_path}", "", "{model}", "").Replace(m.Path); strings.ContainsAny(p, "{}") {
			problems = append(problems, field+".path: the only placeholders are {model} and {model_path}")
		}
		if _, err := compileMapping(m); err != nil {
			problems = append(problems, mappingProblems(t, "", err)...)
			broken[t] = true
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), checkTimeout)
	defer cancel()
	stands := map[core.OperationType]bool{} // the types with a 2xx sample that ran past refuse to response
	for i, s := range spec.Samples {
		if broken[s.Type] {
			continue
		}
		r := runSample(ctx, spec, i+1, s)
		if !r.Passed {
			problems = append(problems, r.Error)
		}
		if (s.Status == 0 || s.Status >= 200 && s.Status <= 299) && r.ErrorKind == "" { // a 2xx sample's only kind is refused
			stands[s.Type] = true
		}
	}
	// Without such a sample, a refuse that fires on every answer would hide a broken response.
	for _, t := range sortedTypes(spec.Mapping) {
		if spec.Mapping[t].Refuse != "" && !broken[t] && !stands[t] {
			problems = append(problems, fmt.Sprintf("mapping.%s.refuse: needs a 2xx sample it does not refuse, so response "+
				"is checked on an answer that stands", t))
		}
	}
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "; "))
	}

	passed.Lock()
	defer passed.Unlock()
	if len(passed.m) >= maxCached {
		clear(passed.m)
	}
	passed.m[key] = true
	return nil
}

// mappingProblems is a compile error of type t's mapping as problems, each "mapping.<t>.<field>: <sample><what>".
func mappingProblems(t core.OperationType, sample string, err error) []string {
	var fe fieldErrors
	if !errors.As(err, &fe) {
		return []string{fmt.Sprintf("mapping.%s: %s%v", t, sample, err)}
	}
	out := make([]string, len(fe))
	for i, f := range fe {
		out[i] = fmt.Sprintf("mapping.%s.%s: %s%v", t, f.field, sample, f.err)
	}
	return out
}

// served is the types a mapped vendor serves: the keys of its mapping that are served types, sorted.
func served(spec core.VendorSpec) []core.OperationType {
	var out []core.OperationType
	for _, t := range sortedTypes(spec.Mapping) {
		if _, ok := kinds[t]; ok {
			out = append(out, t)
		}
	}
	return out
}

func sortedTypes(m map[core.OperationType]core.Mapping) []core.OperationType {
	out := make([]core.OperationType, 0, len(m))
	for t := range m {
		out = append(out, t)
	}
	slices.Sort(out)
	return out
}

// RunSamples runs the samples of typ ("" for every type) through the vendor's mappings with no vendor call, within
// the 10 seconds a check takes. Its error is for a spec it cannot run at all: not mapped, or no sample of typ.
func RunSamples(ctx context.Context, spec core.VendorSpec, typ core.OperationType) ([]SampleResult, error) {
	if spec.Adapter != core.AdapterMapped {
		return nil, fmt.Errorf("the vendor uses adapter %s; only a mapped vendor has samples to test", spec.Adapter)
	}
	if len(spec.Samples) > core.MaxSamples {
		return nil, fmt.Errorf("samples: at most %d samples", core.MaxSamples)
	}
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	var out []SampleResult
	for i, s := range spec.Samples {
		if typ == "" || s.Type == typ {
			out = append(out, runSample(ctx, spec, i+1, s))
		}
	}
	switch {
	case len(out) > 0:
		return out, nil
	case typ == "":
		return nil, errors.New("the vendor has no samples")
	}
	return nil, fmt.Errorf("the vendor has no sample of type %s", typ)
}

// runSample runs sample n (1-based) through its type's mapping.
func runSample(ctx context.Context, spec core.VendorSpec, n int, s core.Sample) SampleResult {
	res := SampleResult{Index: n, Type: s.Type}
	at := fmt.Sprintf("sample %d: ", n)
	fail := func(field, what string) SampleResult {
		res.Error = fmt.Sprintf("mapping.%s.%s: %s%s", s.Type, field, at, what)
		return res
	}
	k, ok := kinds[s.Type]
	if !ok {
		res.Error = fmt.Sprintf("mapping.%s: %s needs a wire vendor or a built-in adapter", s.Type, s.Type)
		return res
	}
	m, ok := spec.Mapping[s.Type]
	if !ok {
		res.Error = fmt.Sprintf("samples: %s%s has no mapping", at, s.Type)
		return res
	}
	p, err := compileMapping(m)
	if err != nil {
		res.Error = strings.Join(mappingProblems(s.Type, at, err), "; ")
		return res
	}
	req := k.newReq()
	if err := decodeStrictBytes(s.Request, req); err != nil {
		res.Error = fmt.Sprintf("samples: %sthe request is not a %s request: %v", at, s.Type, err)
		return res
	}
	rv, err := k.reqVar(ctx, req)
	if err != nil {
		res.Error = fmt.Sprintf("samples: %s%s", at, message(err))
		return res
	}
	vars := map[string]any{"req": rv, "model": ""}
	body, err := mapRequest(ctx, p, vars)
	if err != nil {
		return fail("request", err.Error())
	}
	res.Request = body

	status := s.Status
	if status == 0 {
		status = http.StatusOK
	}
	vars["resp"] = respVar(status, s.Headers, s.Response)
	if status < 200 || status > 299 {
		kind := statusKind(status)
		if p.error != nil {
			named, err := vendorKind(ctx, p, vars)
			if err != nil {
				return fail("error", err.Error())
			}
			if named != "" {
				kind = named
			}
		}
		res.ErrorKind, res.Passed = string(kind), true
		return res
	}

	// The answer only when the mapping built one: a failed check shows it, but a zero answer that only carries the
	// usage would show an answer the mapping never gave.
	out, built, field, err := mapAnswer(ctx, k, p, req, vars)
	res.Usage = k.usage(out)
	if built {
		res.Answer, _ = json.Marshal(out)
	}
	if refused(field, err) { // the refuse mapping named a refusal: the sample shows the kind bobr would answer
		res.ErrorKind, res.Passed = string(core.ErrRefused), true
		return res
	}
	if err != nil {
		return fail(field, message(err))
	}
	res.Passed = true
	return res
}

// mapRequest runs the request mapping: the body to send, which must be a JSON object.
func mapRequest(ctx context.Context, p *programs, vars map[string]any) ([]byte, error) {
	v, err := eval(ctx, p.request, vars)
	if err != nil {
		return nil, err
	}
	if _, ok := v.(map[string]any); !ok {
		return nil, errors.New("must give a JSON object")
	}
	return json.Marshal(v)
}

// mapAnswer builds the canonical answer of a 2xx vendor answer: the usage mapping first, so a later failure keeps
// what the vendor billed, then the refuse mapping, then the response mapping and the type's decode and check. It
// always returns an answer that carries the usage; built says the response mapping's output decoded into it, and
// is false for the zero answer it returns when none did. On a failure it also returns the field that failed and
// the error. A refusal the refuse mapping names is field "refuse" with a refused *core.VendorError whose message is
// the mapping's text, cleaned and cut to 200 bytes.
func mapAnswer(ctx context.Context, k kind, p *programs, req any, vars map[string]any) (any, bool, string, error) {
	var usage *core.Usage
	if p.usage != nil {
		v, err := eval(ctx, p.usage, vars)
		if err != nil {
			return k.zero(core.Usage{}), false, "usage", err
		}
		u, err := decodeUsage(v)
		if err != nil {
			return k.zero(core.Usage{}), false, "usage", err
		}
		usage = &u
	}
	u := core.Usage{}
	if usage != nil {
		u = *usage
	}
	if p.refuse != nil {
		v, err := eval(ctx, p.refuse, vars)
		if err != nil {
			return k.zero(u), false, "refuse", err
		}
		s, ok := v.(string)
		if !ok {
			return k.zero(u), false, "refuse", errors.New("must give a string")
		}
		if s != "" { // the vendor refused in a 2xx answer; the attempt keeps what it billed
			msg := cleanText(s, 200)
			if strings.TrimSpace(msg) == "" {
				msg = "the vendor refused"
			}
			return k.zero(u), false, "refuse", &core.VendorError{Kind: core.ErrRefused, Message: msg}
		}
	}
	v, err := eval(ctx, p.response, vars)
	if err != nil {
		return k.zero(u), false, "response", err
	}
	out, err := k.decode(req, v, usage)
	if out == nil {
		return k.zero(u), false, "response", err
	}
	return out, true, "response", err
}

// refused says mapAnswer's failure is a refusal the refuse mapping named, not a mapping that failed.
func refused(field string, err error) bool {
	var ve *core.VendorError
	return field == "refuse" && errors.As(err, &ve) && ve.Kind == core.ErrRefused
}

// vendorKind runs the error mapping: the kind it names, or "" for the standard table. A failure, a value that is
// not a string, and a kind a vendor may not name are errors.
func vendorKind(ctx context.Context, p *programs, vars map[string]any) (core.ErrorKind, error) {
	v, err := eval(ctx, p.error, vars)
	if err != nil {
		return "", err
	}
	s, ok := v.(string)
	if !ok {
		return "", errors.New("must give a string")
	}
	if k := core.ErrorKind(s); s == "" || vendorKinds[k] {
		return k, nil
	}
	return "", fmt.Errorf("gave %q, which is not a kind a vendor may name; the kinds are rate_limit, server_error, "+
		"timeout, empty_output, bad_output, billing, refused, auth, bad_request, context_length and unavailable, or \"\"", cut(s, 32))
}

// statusKind is the kind of a non-2xx status by the standard table: 429 rate_limit, 408 and 504 timeout, other 5xx
// server_error, 401 and 403 auth, 404 unavailable, every other 4xx bad_request. Any other status is server_error.
func statusKind(status int) core.ErrorKind {
	switch {
	case status == http.StatusTooManyRequests:
		return core.ErrRateLimit
	case status == http.StatusRequestTimeout, status == http.StatusGatewayTimeout:
		return core.ErrTimeout
	case status == http.StatusUnauthorized, status == http.StatusForbidden:
		return core.ErrAuth
	case status == http.StatusNotFound:
		return core.ErrUnavailable
	case status >= 400 && status < 500:
		return core.ErrBadRequest
	}
	return core.ErrServer
}

// message is an error's text without the VendorError wrapping: the message alone.
func message(err error) string {
	var ve *core.VendorError
	if errors.As(err, &ve) {
		return ve.Message
	}
	return err.Error()
}
