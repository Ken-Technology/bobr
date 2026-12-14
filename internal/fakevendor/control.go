// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package fakevendor

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// The control routes under /_fake/ let a test in another process script the fake: they take no key, are not
// recorded and never take a scripted reply. docs/fake-vendor.md describes each one.

// controls holds every control route by name.
var controls = map[string]func(v *Vendor, w http.ResponseWriter, r *http.Request){}

// addControl serves /_fake/<name> and every path under it with h, on every vendor New starts. Call it in init().
func addControl(name string, h func(v *Vendor, w http.ResponseWriter, r *http.Request)) {
	if _, dup := controls[name]; dup || name == "" || strings.ContainsAny(name, "/{}") {
		panic("fakevendor: bad or duplicate control " + name)
	}
	controls[name] = h
}

func init() {
	addControl("script", only("POST", controlScript))
	addControl("default", only("PUT", controlDefault))
	addControl("requests", only("GET", controlRequests))
	addControl("reset", only("POST", controlReset))
	addControl("models", only("PUT", controlModels))
	addControl("missing", only("PUT", controlMissing))
}

// Model is one model GET /v1/models lists.
type Model struct {
	ID          string `json:"id"`
	Created     int64  `json:"created"`      // unix seconds
	OwnedBy     string `json:"owned_by"`     // "" means "fake"
	DisplayName string `json:"display_name"` // "" means the id
}

// SetModels sets the list GET /v1/models answers, which starts empty.
func (v *Vendor) SetModels(models ...Model) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.models = slices.Clone(models)
}

// SetMissing makes every request naming one of the models answer 404 model not found, on each format that
// checks models (chat, messages and embeddings). No ids clears it.
func (v *Vendor) SetMissing(ids ...string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.missing = slices.Clone(ids)
}

// Reset clears the queue, the default, the request and stray logs, the model list, the missing models and the
// rate-limit counts, then runs each OnReset func.
func (v *Vendor) Reset() {
	v.mu.Lock()
	v.queue, v.def, v.reqs, v.strays, v.models, v.missing, v.rate = nil, Reply{}, nil, nil, nil, nil, rateWindow{}
	hooks := slices.Clone(v.OnReset)
	v.mu.Unlock()
	for _, f := range hooks {
		f()
	}
}

// entry is a Reply as the control routes take it in JSON.
type entry struct {
	Status       int               `json:"status"`
	RetryAfter   string            `json:"retry_after"`
	Delay        string            `json:"delay"`
	Headers      map[string]string `json:"headers"`
	Body         string            `json:"body"`
	Text         string            `json:"text"`
	FinishReason string            `json:"finish_reason"`
	Usage        *Usage            `json:"usage"`
	Stream       *struct {
		Pieces     []string `json:"pieces"`
		Reasoning  []string `json:"reasoning"`
		Gap        string   `json:"gap"`
		BreakAfter int      `json:"break_after"`
	} `json:"stream"`
	Count *int   `json:"count"`
	Path  string `json:"path"`
}

// reply checks e and makes it a Reply. script allows count and path, which only POST /_fake/script takes.
func (e entry) reply(script bool) (Reply, error) {
	if !script && (e.Count != nil || e.Path != "") {
		return Reply{}, errors.New("count and path are for POST /_fake/script only")
	}
	if e.Count != nil && (*e.Count < 1 || *e.Count > 10000) {
		return Reply{}, fmt.Errorf("count %d is not 1 to 10000", *e.Count)
	}
	if e.Status != 0 && (e.Status < 200 || e.Status > 599) {
		return Reply{}, fmt.Errorf("status %d is not 200 to 599", e.Status)
	}
	for name, value := range e.Headers {
		if !validHeader(name, value) {
			return Reply{}, fmt.Errorf("header %q is not a valid header", name)
		}
	}
	if e.Usage != nil {
		if err := e.Usage.check(); err != nil {
			return Reply{}, err
		}
	}
	delay, err := duration("delay", e.Delay)
	if err != nil {
		return Reply{}, err
	}
	r := Reply{Status: e.Status, RetryAfter: e.RetryAfter, Delay: delay, Headers: e.Headers, Body: e.Body,
		Text: e.Text, FinishReason: e.FinishReason, Usage: e.Usage, Path: e.Path}
	if e.Stream != nil {
		gap, err := duration("stream.gap", e.Stream.Gap)
		if err != nil {
			return Reply{}, err
		}
		r.Stream = &StreamReply{Pieces: e.Stream.Pieces, Reasoning: e.Stream.Reasoning, Gap: gap, BreakAfter: e.Stream.BreakAfter}
	}
	return r, nil
}

// check refuses a usage with a negative token count, or with more cache reads and writes than prompt tokens.
func (u Usage) check() error {
	for _, n := range []struct {
		name  string
		count int
	}{{"prompt", u.Prompt}, {"completion", u.Completion}, {"cached", u.Cached}, {"reasoning", u.Reasoning},
		{"cache_write", u.CacheWrite}, {"cache_write_long", u.CacheWriteLong}} {
		if n.count < 0 {
			return fmt.Errorf("usage.%s %d is negative", n.name, n.count)
		}
	}
	if sum := u.Cached + u.CacheWrite + u.CacheWriteLong; sum > u.Prompt {
		return fmt.Errorf("usage.cached + cache_write + cache_write_long is %d, above prompt %d", sum, u.Prompt)
	}
	return nil
}

// duration parses a Go duration such as "300ms"; "" is 0.
func duration(field, s string) (time.Duration, error) {
	if s == "" {
		return 0, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil || d < 0 {
		return 0, fmt.Errorf("%s %q is not a duration such as \"300ms\"", field, s)
	}
	return d, nil
}

// validHeader reports whether name is an HTTP token and value holds no line break.
func validHeader(name, value string) bool {
	if name == "" || strings.ContainsAny(value, "\r\n\x00") {
		return false
	}
	for _, c := range name {
		if !('a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || strings.ContainsRune("!#$%&'*+-.^_`|~", c)) {
			return false
		}
	}
	return true
}

// controlScript is POST /_fake/script: it queues a JSON array of entries.
func controlScript(v *Vendor, w http.ResponseWriter, r *http.Request) {
	var entries []entry
	if !decode(w, r, &entries) {
		return
	}
	var replies []Reply
	for i, e := range entries {
		reply, err := e.reply(true)
		if err != nil {
			badRequest(w, fmt.Sprintf("entry %d: %v", i, err))
			return
		}
		n := 1
		if e.Count != nil {
			n = *e.Count
		}
		for range n {
			replies = append(replies, reply)
		}
	}
	v.mu.Lock()
	v.queue = append(v.queue, replies...)
	queued := len(v.queue)
	v.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]int{"queued": queued})
}

// controlDefault is PUT /_fake/default: one entry replaces the default reply; {} restores the built-in one.
func controlDefault(v *Vendor, w http.ResponseWriter, r *http.Request) {
	var e entry
	if !decode(w, r, &e) {
		return
	}
	reply, err := e.reply(false)
	if err != nil {
		badRequest(w, err.Error())
		return
	}
	v.SetDefault(reply)
	writeJSON(w, http.StatusOK, struct{}{})
}

// loggedRequest is a Request as GET /_fake/requests lists it.
type loggedRequest struct {
	Method     string            `json:"method"`
	Path       string            `json:"path"`
	Query      string            `json:"query"`
	Headers    map[string]string `json:"headers"`
	Body       any               `json:"body"`
	ReceivedAt string            `json:"received_at"`
	AnsweredAt string            `json:"answered_at,omitempty"`
}

// controlRequests is GET /_fake/requests: the request log, oldest first, only ?path=<path> when given.
func controlRequests(v *Vendor, w http.ResponseWriter, r *http.Request) {
	path := r.URL.Query().Get("path")
	list := []loggedRequest{}
	for _, q := range v.Requests() {
		if path != "" && q.Path != path {
			continue
		}
		l := loggedRequest{Method: q.Method, Path: q.Path, Query: q.Query, Headers: map[string]string{},
			Body: string(q.Body), ReceivedAt: q.ReceivedAt.UTC().Format(time.RFC3339Nano)}
		for name, values := range q.Header {
			l.Headers[name] = strings.Join(values, ", ")
		}
		if utf8.Valid(q.Body) && json.Valid(q.Body) { // json.Valid passes bad UTF-8 in a string; as text it becomes U+FFFD
			l.Body = json.RawMessage(q.Body)
		}
		if !q.AnsweredAt.IsZero() {
			l.AnsweredAt = q.AnsweredAt.UTC().Format(time.RFC3339Nano)
		}
		list = append(list, l)
	}
	writeJSON(w, http.StatusOK, map[string]any{"count": len(list), "requests": list})
}

// controlReset is POST /_fake/reset.
func controlReset(v *Vendor, w http.ResponseWriter, _ *http.Request) {
	v.Reset()
	writeJSON(w, http.StatusOK, struct{}{})
}

// controlModels is PUT /_fake/models: a JSON array of models sets the list GET /v1/models answers.
func controlModels(v *Vendor, w http.ResponseWriter, r *http.Request) {
	var models []Model
	if !decode(w, r, &models) {
		return
	}
	for i, m := range models {
		if m.ID == "" {
			badRequest(w, fmt.Sprintf("model %d has no id", i))
			return
		}
	}
	v.SetModels(models...)
	writeJSON(w, http.StatusOK, struct{}{})
}

// controlMissing is PUT /_fake/missing: a JSON array of model ids that answer 404; [] clears it.
func controlMissing(v *Vendor, w http.ResponseWriter, r *http.Request) {
	var ids []string
	if !decode(w, r, &ids) {
		return
	}
	v.SetMissing(ids...)
	writeJSON(w, http.StatusOK, struct{}{})
}

// serveModels is GET /v1/models: the list PUT /_fake/models set, in Anthropic's shape when the request carries
// an anthropic-version header and in OpenAI's otherwise. It checks the key, is recorded and takes no reply.
func (v *Vendor) serveModels(w http.ResponseWriter, r *http.Request) {
	req := receive(r)
	anthropic := r.Header.Get("anthropic-version") != ""
	v.mu.Lock()
	v.reqs = append(v.reqs, req)
	refused := !v.keyOK(r, nil)
	models := slices.Clone(v.models)
	v.mu.Unlock()
	defer v.answered(req)
	switch {
	case refused && anthropic:
		anthropicFail(w, http.StatusUnauthorized)
	case refused:
		openAIFail(w, http.StatusUnauthorized)
	case anthropic:
		data := make([]map[string]any, 0, len(models))
		var first, last any
		for _, m := range models {
			data = append(data, map[string]any{"id": m.ID, "type": "model", "display_name": cmp.Or(m.DisplayName, m.ID),
				"created_at": time.Unix(m.Created, 0).UTC().Format(time.RFC3339)})
		}
		if len(models) > 0 {
			first, last = models[0].ID, models[len(models)-1].ID
		}
		writeJSON(w, http.StatusOK, map[string]any{"data": data, "has_more": false, "first_id": first, "last_id": last})
	default:
		data := make([]map[string]any, 0, len(models))
		for _, m := range models {
			data = append(data, map[string]any{"id": m.ID, "object": "model", "created": m.Created, "owned_by": cmp.Or(m.OwnedBy, "fake")})
		}
		writeJSON(w, http.StatusOK, map[string]any{"object": "list", "data": data})
	}
}

// only answers 405 to any method but method.
func only(method string, h func(v *Vendor, w http.ResponseWriter, r *http.Request)) func(v *Vendor, w http.ResponseWriter, r *http.Request) {
	return func(v *Vendor, w http.ResponseWriter, r *http.Request) {
		if r.Method != method {
			w.Header().Set("Allow", method)
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "use " + method + " " + r.URL.Path})
			return
		}
		h(v, w, r)
	}
}

// decode reads r's body as exactly one JSON value into dst, refusing unknown fields. On an error it answers 400
// and returns false.
func decode(w http.ResponseWriter, r *http.Request, dst any) bool {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	err := dec.Decode(dst)
	switch {
	case errors.Is(err, io.EOF):
		err = errors.New("the body is empty")
	case err == nil:
		if _, more := dec.Token(); more != io.EOF {
			err = errors.New("the body holds more than one JSON value")
		}
	}
	if err != nil {
		badRequest(w, err.Error())
		return false
	}
	return true
}

func badRequest(w http.ResponseWriter, msg string) {
	writeJSON(w, http.StatusBadRequest, map[string]string{"error": msg})
}

// lastUserText is the text of the last message whose role is "user" in a chat or messages body: its string
// content, or its text parts joined.
func lastUserText(body []byte) string {
	var in struct {
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	_ = json.Unmarshal(body, &in)
	for _, m := range slices.Backward(in.Messages) {
		if m.Role != "user" {
			continue
		}
		var s string
		if json.Unmarshal(m.Content, &s) == nil {
			return s
		}
		var parts []struct {
			Text string `json:"text"`
		}
		_ = json.Unmarshal(m.Content, &parts)
		var b strings.Builder
		for _, p := range parts {
			b.WriteString(p.Text)
		}
		return b.String()
	}
	return ""
}
