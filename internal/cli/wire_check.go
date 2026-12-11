// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/adapter/wire"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/wire/conformance"
)

// bobr wire check runs the wire protocol's conformance cases (wire/conformance) against a server, so its author
// knows before connecting it that bobr accepts its answers. It calls no bobr server: a local command, CLI-only. The
// server is untrusted: each answer is capped, decoded strictly, never followed to another origin, and its text is
// printed only quoted.
func init() {
	registerLocal(localCommand{path: []string{"wire", "check"}, usage: "wire check <base-url> [--key -] [--json]",
		summary: "Run the wire protocol's conformance cases against a server; exits 0 when every case passes, 7 when one fails, 8 when the server gives no HTTP answer",
		run:     runWireCheck})
}

const (
	wireTimeout   = 10 * time.Second // per request
	wireMaxAnswer = 16 << 20         // bytes read of one answer
	wireCut       = 200              // bytes of server text in a message
)

// wireTypes are the protocol's types in the order it lists them: the order the type cases run in.
var wireTypes = []core.OperationType{core.TypeChat, core.TypeEmbedding, core.TypeRerank, core.TypeTranscription,
	core.TypeSpeech, core.TypeOCR, core.TypeImage, core.TypeEvaluation}

// wireKinds are the error kinds a wire server may name, as internal/adapter/wire's vendorKinds.
var wireKinds = []core.ErrorKind{core.ErrRateLimit, core.ErrServer, core.ErrTimeout, core.ErrEmptyOutput, core.ErrBadOutput,
	core.ErrBilling, core.ErrRefused, core.ErrAuth, core.ErrBadRequest, core.ErrContextLength, core.ErrUnavailable}

// wireUnitKinds are the unit kinds a usage may name; "" is none.
var wireUnitKinds = []string{"", core.UnitSecond, core.UnitCharacter, core.UnitImage, core.UnitPage, core.UnitRequest,
	core.UnitItem, core.UnitVendorUnit}

// wireFinish are the finish reasons a chat answer may give.
var wireFinish = []string{"stop", "length", "tool_calls", "content_filter"}

// wireCaseResult is one case's line of the report.
type wireCaseResult struct {
	Name    string `json:"name"`
	Type    string `json:"type"`
	Passed  bool   `json:"passed"`
	Message string `json:"message"`
	MS      int64  `json:"ms"`
}

// wireReport is what bobr wire check --json prints.
type wireReport struct {
	BaseURL string           `json:"base_url"`
	Passed  int              `json:"passed"`
	Total   int              `json:"total"`
	Types   []string         `json:"types"`
	Cases   []wireCaseResult `json:"cases"`
}

// wireUsage is the usage one answer carried, for usage_form: raw is nil when it carried none.
type wireUsage struct {
	answer string
	raw    json.RawMessage
}

// wireRun is one run of the check.
type wireRun struct {
	ctx    context.Context
	hc     *http.Client
	base   string
	key    string
	first  string               // the path of the first type run, for "{type}"
	listed []core.OperationType // what the last types answer listed, in protocol order
	usages []wireUsage
	spoke  bool // a speech answer passed with no usage header: bobr counts its characters itself
}

func runWireCheck(ctx context.Context, env Env, args []string) int {
	c, _, _ := findLocal([]string{"wire", "check"})
	fs := flag.NewFlagSet("bobr wire check", flag.ContinueOnError)
	key := fs.String("key", "", "give - to read the server's key from standard input (its first line), sent as Authorization: Bearer <key>")
	jsonOut := fs.Bool("json", false, "print the result as JSON")
	pos, code, ok := localParse(env, c, fs, args)
	if !ok {
		return code
	}
	if len(pos) != 1 {
		return localUsageError(env, c, fs, "want one base URL: bobr wire check <base-url>")
	}
	base, problem := wireBaseURL(pos[0])
	if problem != "" {
		return localUsageError(env, c, fs, problem)
	}
	r := &wireRun{ctx: ctx, base: base}
	if localGiven(fs)["key"] {
		if *key != "-" {
			return localUsageError(env, c, fs, "--key takes - and reads the key from standard input")
		}
		if r.key, problem = wireReadKey(env.Stdin); problem != "" {
			return fail(env, *jsonOut, ExitError, CodeLocal, problem, "")
		}
	}
	cases, err := conformance.Load()
	i := slices.IndexFunc(cases, func(c conformance.Case) bool { return c.Name == "types" })
	if err == nil && i < 0 {
		err = errors.New("no case is named types")
	}
	if err != nil {
		return fail(env, *jsonOut, ExitError, CodeLocal, "bobr: the conformance cases are broken: "+err.Error(), "")
	}
	tr := &http.Transport{Proxy: http.ProxyFromEnvironment}
	if dt, ok := http.DefaultTransport.(*http.Transport); ok {
		tr = dt.Clone()
	}
	defer tr.CloseIdleConnections()
	r.hc = &http.Client{Transport: tr, Timeout: wireTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

	rep := wireReport{BaseURL: base, Types: []string{}}
	res, noAnswer := r.runCase(cases[i])
	if ctx.Err() != nil { // Ctrl-C: a local stop, not the server's failure
		return fail(env, *jsonOut, ExitError, CodeLocal, "interrupted", "")
	}
	if noAnswer != nil {
		return fail(env, *jsonOut, ExitUndecided, CodeUnreachable,
			fmt.Sprintf("no HTTP answer from %s%s: %s", base, cases[i].Path, wireReason(noAnswer)), "")
	}
	rep.Cases = append(rep.Cases, res)
	types := wireTypes
	if res.Passed {
		types = r.listed
	}
	for _, t := range types {
		rep.Types = append(rep.Types, string(t))
	}
	r.first = wire.Paths[types[0]]
	for _, c := range cases { // the cases of the types run, then the ones every server runs
		if c.Type != "" && slices.Contains(types, c.Type) {
			res, _ := r.runCase(c)
			rep.Cases = append(rep.Cases, res)
		}
	}
	for j, c := range cases {
		if c.Type == "" && j != i {
			res, _ := r.runCase(c)
			rep.Cases = append(rep.Cases, res)
		}
	}
	if ctx.Err() != nil { // the cases after Ctrl-C failed at once, with no request sent
		return fail(env, *jsonOut, ExitError, CodeLocal, "interrupted", "")
	}

	for _, c := range rep.Cases {
		if c.Passed {
			rep.Passed++
		}
	}
	rep.Total = len(rep.Cases)
	if *jsonOut {
		writeJSONValue(env.Stdout, rep)
	} else {
		for _, c := range rep.Cases {
			if c.Passed {
				fmt.Fprintf(env.Stdout, "PASS  %s  %d ms\n", c.Name, c.MS)
			} else {
				fmt.Fprintf(env.Stdout, "FAIL  %s  %s\n", c.Name, c.Message)
			}
		}
		fmt.Fprintf(env.Stdout, "%d of %d cases passed\n", rep.Passed, rep.Total)
	}
	if rep.Passed != rep.Total {
		return ExitCheckFailed
	}
	return ExitOK
}

// wireBaseURL is s without trailing slashes, or the problem with it. s is echoed only when it parses with no
// user info, so a password typed into it is never printed.
func wireBaseURL(s string) (string, string) {
	u, err := url.Parse(s)
	switch {
	case err != nil:
		return "", "the base URL must be an http or https URL with a host"
	case u.User != nil:
		return "", "the base URL must not hold a user name or password: give the key with --key -"
	case u.Scheme != "http" && u.Scheme != "https" || u.Hostname() == "":
		return "", fmt.Sprintf("the base URL must be an http or https URL with a host, got %q", s)
	case strings.ContainsAny(s, "?#"): // an empty fragment sets no field of u
		return "", fmt.Sprintf("the base URL must have no query and no fragment, got %q", s)
	}
	return strings.TrimRight(s, "/"), ""
}

// wireReadKey reads the key from the first line of standard input, spaces trimmed, or the problem with it.
func wireReadKey(in io.Reader) (string, string) {
	var line string
	if in != nil {
		var err error
		line, err = bufio.NewReader(io.LimitReader(in, 64<<10)).ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return "", "the key could not be read from standard input: " + err.Error()
		}
	}
	key := strings.TrimSpace(line)
	switch {
	case key == "":
		return "", "the key on standard input is empty"
	case strings.ContainsFunc(key, unicode.IsControl):
		return "", "the key on standard input holds a control character"
	}
	return key, ""
}

// runCase runs one case. noAnswer is set when the server gave no HTTP answer at all.
func (r *wireRun) runCase(c conformance.Case) (res wireCaseResult, noAnswer error) {
	res = wireCaseResult{Name: c.Name, Type: string(c.Type)}
	var problem string
	if c.Expect.Answer == "usage_form" {
		problem = r.usageForm()
	} else {
		status, header, body, ms, err := r.send(c, strings.ReplaceAll(c.Path, "{type}", r.first))
		res.MS = ms
		switch {
		case status == 0:
			noAnswer, problem = err, "no HTTP answer: "+wireReason(err)
		case err != nil:
			problem = err.Error()
		case status != c.Expect.Status:
			problem = fmt.Sprintf("status %d, want %d: %s", status, c.Expect.Status, wireQuote(body))
		case ms < int64(c.Expect.MinMS):
			problem = fmt.Sprintf("answered in %d ms, want at least %d ms", ms, c.Expect.MinMS)
		default:
			problem = r.checkAnswer(c, header, body)
		}
	}
	res.Passed, res.Message = problem == "", problem
	return res, noAnswer
}

// send sends one case's request. status is 0 when the server gave no HTTP answer; err with a status is an answer
// that could not be read whole or is over the cap.
func (r *wireRun) send(c conformance.Case, path string) (status int, header http.Header, body []byte, ms int64, err error) {
	var rd io.Reader
	if c.Body != nil {
		rd = bytes.NewReader(c.Body)
	} else if c.RawBody != "" {
		rd = strings.NewReader(c.RawBody)
	}
	req, err := http.NewRequestWithContext(r.ctx, c.Method, r.base+path, rd)
	if err != nil {
		return 0, nil, nil, 0, err
	}
	accept := "application/json"
	switch c.Expect.Answer {
	case "chat_stream":
		accept = "text/event-stream"
	case "speech":
		accept = "*/*" // what the adapter sends for audio
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("X-Bobr-Wire", wire.Version)
	if rd != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range c.Headers {
		req.Header.Set(k, v)
	}
	if r.key != "" { // last, so a case header cannot replace it
		req.Header.Set("Authorization", "Bearer "+r.key)
	}
	start := time.Now()
	resp, err := r.hc.Do(req)
	if err != nil {
		return 0, nil, nil, time.Since(start).Milliseconds(), err
	}
	defer resp.Body.Close()
	body, err = io.ReadAll(io.LimitReader(resp.Body, wireMaxAnswer+1))
	ms = time.Since(start).Milliseconds()
	switch {
	case err != nil:
		err = errors.New("the answer could not be read whole: " + wireReason(err))
	case len(body) > wireMaxAnswer:
		err = errors.New("the answer is larger than 16 MiB")
	}
	return resp.StatusCode, resp.Header, body, ms, err
}

// The answers as internal/adapter/wire decodes them: the canonical type, its usage kept raw for usage_form.
type (
	wireChat struct {
		ID           string             `json:"id"`
		VendorModel  string             `json:"vendor_model"`
		Content      []core.ContentPart `json:"content"`
		ToolCalls    []core.ToolCall    `json:"tool_calls"`
		FinishReason string             `json:"finish_reason"`
		Usage        json.RawMessage    `json:"usage"`
	}
	wireChunk struct {
		core.Chunk
		Usage json.RawMessage `json:"usage"`
	}
	wireEmbed struct {
		core.EmbedResponse
		Usage json.RawMessage `json:"usage"`
	}
	wireRerank struct {
		core.RerankResponse
		Usage json.RawMessage `json:"usage"`
	}
	wireTranscribe struct {
		core.TranscribeResponse
		Usage json.RawMessage `json:"usage"`
	}
	wireOCR struct {
		core.OCRResponse
		Usage json.RawMessage `json:"usage"`
	}
	wireImage struct {
		core.ImageResponse
		Usage json.RawMessage `json:"usage"`
	}
	wireEval struct {
		core.EvalResponse
		Usage json.RawMessage `json:"usage"`
	}
)

// checkAnswer is the problem with a 200 answer of the expected status, or "".
func (r *wireRun) checkAnswer(c conformance.Case, header http.Header, body []byte) string {
	// The request the case sent, for the answer checks that depend on it.
	var sent struct {
		Input     []string `json:"input"`
		Documents []string `json:"documents"`
		N         int      `json:"n"`
		core.EvalRequest
	}
	_ = json.Unmarshal(c.Body, &sent)
	decode := func(out any, usage *json.RawMessage) string {
		if err := wireDecode(body, out); err != nil {
			return "the answer does not match the protocol: " + err.Error()
		}
		if usage != nil {
			r.usages = append(r.usages, wireUsage{answer: c.Expect.Answer, raw: *usage})
		}
		return ""
	}
	switch c.Expect.Answer {
	case "types":
		var ans wire.TypeList
		if p := decode(&ans, nil); p != "" {
			return p
		}
		return r.checkTypes(ans.Types)
	case "chat":
		var ans wireChat
		if p := decode(&ans, &ans.Usage); p != "" {
			return p
		}
		if !slices.Contains(wireFinish, ans.FinishReason) {
			return fmt.Sprintf("finish_reason %s is not stop, length, tool_calls or content_filter", wireQuote([]byte(ans.FinishReason)))
		}
		if len(ans.ToolCalls) == 0 && !wireHasText(ans.Content) {
			return "the answer has no text and no tool call"
		}
	case "chat_stream":
		return r.checkStream(header, body)
	case "embedding":
		var ans wireEmbed
		if p := decode(&ans, &ans.Usage); p != "" {
			return p
		}
		if len(ans.Vectors) != len(sent.Input) {
			return fmt.Sprintf("%d vectors for %d inputs", len(ans.Vectors), len(sent.Input))
		}
		for _, v := range ans.Vectors {
			if len(v) == 0 || len(v) != len(ans.Vectors[0]) {
				return "the vectors are not all of one length above 0"
			}
		}
	case "rerank":
		var ans wireRerank
		if p := decode(&ans, &ans.Usage); p != "" {
			return p
		}
		seen := map[int]bool{}
		for _, res := range ans.Results {
			if res.Index < 0 || res.Index >= len(sent.Documents) || seen[res.Index] {
				return fmt.Sprintf("result index %d is outside the %d documents or repeated", res.Index, len(sent.Documents))
			}
			seen[res.Index] = true
		}
	case "transcription":
		var ans wireTranscribe
		if p := decode(&ans, &ans.Usage); p != "" {
			return p
		}
		if ans.Duration < 0 {
			return "the duration is below 0"
		}
		// Multichannel is not part of the protocol yet; the wire adapter answers such a transcript bad_output.
		if len(ans.Channels) > 0 || slices.ContainsFunc(ans.Segments, func(s core.TranscribeSegment) bool { return s.Channel != nil }) {
			return "the answer holds channels, which the protocol does not have"
		}
	case "speech":
		h := header.Get(wire.UsageHeader)
		if h != "" {
			r.usages = append(r.usages, wireUsage{answer: "speech", raw: json.RawMessage(h)})
		}
		mt, _, _ := mime.ParseMediaType(header.Get("Content-Type"))
		if !strings.HasPrefix(mt, "audio/") && mt != "application/octet-stream" {
			return fmt.Sprintf("Content-Type %s, want audio/* or application/octet-stream", wireQuote([]byte(header.Get("Content-Type"))))
		}
		if len(body) == 0 {
			return "the answer has no audio"
		}
		if h == "" {
			r.spoke = true
		}
	case "ocr":
		var ans wireOCR
		if p := decode(&ans, &ans.Usage); p != "" {
			return p
		}
		if len(ans.Pages) == 0 {
			return "the answer has no page"
		}
		for i, p := range ans.Pages {
			if p.Index < 0 {
				return fmt.Sprintf("page %d has index %d, below 0", i+1, p.Index)
			}
		}
	case "image":
		var ans wireImage
		if p := decode(&ans, &ans.Usage); p != "" {
			return p
		}
		if len(ans.Images) != max(sent.N, 1) {
			return fmt.Sprintf("%d images, want %d", len(ans.Images), max(sent.N, 1))
		}
		for i, img := range ans.Images {
			if _, err := base64.StdEncoding.DecodeString(img.B64JSON); img.B64JSON == "" || err != nil {
				return fmt.Sprintf("image %d has no b64_json that decodes as base64", i+1)
			}
		}
	case "evaluation":
		var ans wireEval
		if p := decode(&ans, &ans.Usage); p != "" {
			return p
		}
		if err := core.CheckEval(&sent.EvalRequest, &ans.EvalResponse); err != nil {
			return "the verdicts do not match the request: " + wireQuote([]byte(err.Error()))
		}
	case "error":
		return wireCheckError(c.Expect, header, body)
	default:
		return fmt.Sprintf("bobr: the case expects the unknown answer %q", c.Expect.Answer)
	}
	return ""
}

// checkTypes checks a types answer and keeps what it lists, in protocol order.
func (r *wireRun) checkTypes(types []core.OperationType) string {
	if len(types) == 0 {
		return "lists no type"
	}
	for i, t := range types {
		if _, ok := wire.Paths[t]; !ok {
			return fmt.Sprintf("lists a type the protocol does not define: %s", wireQuote([]byte(t)))
		}
		if slices.Contains(types[:i], t) {
			return fmt.Sprintf("lists %s twice", t)
		}
	}
	r.listed = nil
	for _, t := range wireTypes {
		if slices.Contains(types, t) {
			r.listed = append(r.listed, t)
		}
	}
	return ""
}

// checkStream reads a stream answer as the adapter does: server-sent events of canonical chunks, ending with
// data: [DONE]. Every usage a chunk carried is kept for usage_form.
func (r *wireRun) checkStream(header http.Header, body []byte) string {
	if ct := header.Get("Content-Type"); !strings.HasPrefix(strings.ToLower(strings.TrimSpace(ct)), "text/event-stream") {
		return fmt.Sprintf("Content-Type %s, want text/event-stream", wireQuote([]byte(ct)))
	}
	var data bytes.Buffer
	var usages []wireUsage
	has, kind, text, chunks := false, "", false, 0
	// The adapter's line scanner gives no empty line after a final \n, so neither does this: data: [DONE]\n with no
	// blank line after it ends no event.
	for _, line := range bytes.Split(bytes.TrimSuffix(body, []byte("\n")), []byte("\n")) {
		line = bytes.TrimSuffix(line, []byte("\r"))
		if len(line) > 0 {
			if line[0] != ':' {
				field, value, _ := bytes.Cut(line, []byte(":"))
				value = bytes.TrimPrefix(value, []byte(" "))
				switch string(field) {
				case "event":
					kind = string(value)
				case "data":
					if has {
						data.WriteByte('\n')
					}
					data.Write(value)
					has = true
				}
			}
			continue
		}
		if !has { // a blank line ends an event; one with no data is skipped
			kind = ""
			continue
		}
		switch {
		case kind == "error":
			return "the stream sent an error event: " + wireQuote(data.Bytes())
		case data.String() == "[DONE]":
			if chunks == 0 {
				return "the stream ended with no chunk"
			}
			if len(usages) == 0 {
				usages = []wireUsage{{answer: "chat_stream"}} // no usage: usage_form fails it
			}
			r.usages = append(r.usages, usages...)
			if !text {
				return "no chunk holds text"
			}
			return ""
		case data.Len() > 1<<20:
			return "an event is larger than 1 MiB"
		}
		var ch wireChunk
		if err := wireDecode(data.Bytes(), &ch); err != nil {
			return fmt.Sprintf("event %d does not match the protocol: %s", chunks+1, err)
		}
		if ch.FinishReason != "" && !slices.Contains(wireFinish, ch.FinishReason) {
			return fmt.Sprintf("event %d: finish_reason %s is not stop, length, tool_calls or content_filter", chunks+1, wireQuote([]byte(ch.FinishReason)))
		}
		if len(ch.Usage) > 0 && string(ch.Usage) != "null" {
			usages = append(usages, wireUsage{answer: fmt.Sprintf("chat_stream event %d", chunks+1), raw: ch.Usage})
		}
		text = text || wireHasText(ch.Content)
		chunks++
		data.Reset()
		has, kind = false, ""
	}
	return "the stream ended before data: [DONE]"
}

// wireCheckError checks an error answer: the envelope, a kind a wire server may send, and the expected kind and
// Retry-After. The envelope is read as leniently as the adapter's classify reads it.
func wireCheckError(want conformance.Expect, header http.Header, body []byte) string {
	var envelope struct {
		Error *struct {
			Kind string `json:"kind"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil || envelope.Error == nil {
		return `the answer is not the error envelope {"error": {"kind", "message"}}: ` + wireQuote(body)
	}
	kind := core.ErrorKind(envelope.Error.Kind)
	switch {
	case !slices.Contains(wireKinds, kind):
		return fmt.Sprintf("kind %s is not an error kind a wire server may send", wireQuote([]byte(kind)))
	case want.ErrorKind != "" && string(kind) != want.ErrorKind:
		return fmt.Sprintf("kind %s, want %s", kind, want.ErrorKind)
	}
	if v := strings.TrimSpace(header.Get("Retry-After")); want.RetryAfter &&
		(v == "" || strings.ContainsFunc(v, func(r rune) bool { return r < '0' || r > '9' })) {
		return fmt.Sprintf("Retry-After %s is not whole seconds", wireQuote([]byte(v)))
	}
	return ""
}

// usageForm checks every usage the type cases' answers carried, as the adapter's readUsage does, and more
// strictly: a usage must be there, and units_counted is never the server's to set.
func (r *wireRun) usageForm() string {
	if len(r.usages) == 0 {
		if r.spoke { // a speech answer with no usage header is valid: bobr counts the characters itself
			return ""
		}
		return "no answer had a usage to check"
	}
	var problems []string
	for _, u := range r.usages {
		if p := wireUsageProblem(u.raw); p != "" {
			problems = append(problems, u.answer+": "+p)
		}
	}
	return strings.Join(problems, "; ")
}

// wireUsageProblem is the problem with one usage object, or "".
func wireUsageProblem(raw json.RawMessage) string {
	if t := bytes.TrimSpace(raw); len(t) == 0 || string(t) == "null" {
		return "no usage"
	}
	var u core.Usage
	if err := wireDecode(raw, &u); err != nil {
		return "the usage does not match the protocol: " + err.Error()
	}
	for _, n := range []struct {
		name string
		v    int64
	}{{"input_tokens", u.InputTokens}, {"cache_read_tokens", u.CacheReadTokens}, {"cache_write_tokens", u.CacheWriteTokens},
		{"cache_write_long_tokens", u.CacheWriteLongTokens}, {"reasoning_tokens", u.ReasoningTokens}, {"output_tokens", u.OutputTokens},
		{"audio_input_tokens", u.AudioInputTokens}, {"image_input_tokens", u.ImageInputTokens},
		{"audio_output_tokens", u.AudioOutputTokens}, {"image_output_tokens", u.ImageOutputTokens}} {
		if n.v < 0 {
			return fmt.Sprintf("%s is %d, below 0", n.name, n.v)
		}
	}
	switch c := u.VendorCostUSD; {
	case u.Units < 0:
		return "units is below 0"
	case c != nil && !(*c >= 0 && *c < 1e9):
		return "vendor_cost_usd is below 0 or 1,000,000,000 or more"
	case !slices.Contains(wireUnitKinds, u.UnitKind):
		return fmt.Sprintf("unit_kind %s is not second, character, image, page, request, item or vendor_unit", wireQuote([]byte(u.UnitKind)))
	case u.UnitsCounted:
		return "units_counted is set: only bobr counts units"
	}
	if err := core.ValidFacts(u.Facts); err != nil {
		return wireQuote([]byte(err.Error()))
	}
	return ""
}

// wireDecode decodes one JSON object from data into out strictly, as the adapter does: an unknown field, a value
// that is not an object and data after it are errors.
func wireDecode(data []byte, out any) error {
	if t := bytes.TrimLeft(data, " \t\r\n"); len(t) == 0 || t[0] != '{' {
		return errors.New("not a JSON object")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	err := dec.Decode(out)
	if err == nil && dec.Decode(&struct{}{}) != io.EOF {
		err = errors.New("data after the JSON value")
	}
	if err != nil {
		return errors.New(wireClean(err.Error()))
	}
	return nil
}

// wireHasText reports whether a text part holds any text.
func wireHasText(parts []core.ContentPart) bool {
	return slices.ContainsFunc(parts, func(p core.ContentPart) bool { return p.Type == core.PartText && p.Text != "" })
}

// wireQuote is server text cut to wireCut bytes, on a character boundary, and quoted.
func wireQuote(b []byte) string {
	if len(b) > wireCut {
		n := wireCut
		for n > 0 && !utf8.RuneStart(b[n]) {
			n--
		}
		b = b[:n]
	}
	return fmt.Sprintf("%q", b)
}

// wireReason is why a request got no answer or lost it: Go's error without the URL, which the line names already.
func wireReason(err error) string {
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	return wireClean(err.Error())
}

// wireClean is an error text with no control character, cut to wireCut bytes: Go's errors may hold server text.
func wireClean(s string) string {
	var b strings.Builder
	for _, r := range s {
		if unicode.IsControl(r) || r == utf8.RuneError {
			continue
		}
		if b.Len()+utf8.RuneLen(r) > wireCut {
			break
		}
		b.WriteRune(r)
	}
	return b.String()
}
