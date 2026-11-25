// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package runner_test

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/sdk/testcases/runner"
)

// The reference driver: an in-process SDK that implements the rules R1 to R17 of sdk/testcases/README.md
// and the driver protocol, with net/http and nothing else of bobr but core.NewID for UUIDv7 ids. It must
// not call bobr's packages for behavior, so it stays an honest model of an SDK in another language.

type refDriver struct{ c *refClient }

func newRefDriver(*testing.T) runner.Driver { return &refDriver{} }

func (d *refDriver) Close() error { return nil }

// msg is one protocol message.
type msg struct {
	Op           string            `json:"op"`
	URL          string            `json:"url"`
	Key          string            `json:"key"`
	VendorKeys   map[string]string `json:"vendor_keys"`
	TimeoutMS    int               `json:"timeout_ms"`
	ResolveTTLMS int               `json:"resolve_ttl_ms"`
	ConfigPath   string            `json:"config_path"`
	Operation    string            `json:"operation"`
	Messages     []chatMessage     `json:"messages"`
	Model        string            `json:"model"`
	MaxTokens    int               `json:"max_tokens"`
	Temperature  *float64          `json:"temperature"`
	Thinking     string            `json:"thinking"`
	Tenant       string            `json:"tenant"`
	Entity       string            `json:"entity"`
	Unit         string            `json:"unit"`
	Session      string            `json:"session"`
	Run          string            `json:"run"`
	Variant      string            `json:"variant"`
	TraceParent  string            `json:"traceparent"`
	Rows         []map[string]any  `json:"rows"`
	TraceState   string            `json:"tracestate"`
	ActiveSpan   *struct {
		TraceParent string `json:"traceparent"`
		TraceState  string `json:"tracestate"`
	} `json:"active_span"` // the driver runs the call inside a child of this span
	Pick    string      `json:"pick"`    // sent as X-Bobr-Pick
	Privacy *privacyMsg `json:"privacy"` // sent as X-Bobr-Privacy, in its header form
	Cache   *struct {
		NoCache       bool `json:"no_cache"`
		NoStore       bool `json:"no_store"`
		MaxAgeSeconds *int `json:"max_age_seconds"`
	} `json:"cache"` // the call's response cache options, sent as X-Bobr-Cache-Control
	Name       string   `json:"name"`
	CallID     string   `json:"call_id"`
	Value      *float64 `json:"value"` // a pointer, so a 0 is kept
	At         string   `json:"at"`
	ExternalID string   `json:"external_id"`
	// The batch ops (R17). The job spec's fields keep their wire names; a pointer or a zero value is left out.
	Within         string   `json:"within"`
	Deadline       string   `json:"deadline"`
	Lanes          []string `json:"lanes"`
	Escalate       string   `json:"escalate"`
	MaxCostUSD     *float64 `json:"max_cost_usd"`
	Confidence     *float64 `json:"confidence"`
	MaxConcurrency int      `json:"max_concurrency"`
	PageRows       int      `json:"page_rows"`
	Wait           bool     `json:"wait"`
	JobID          string   `json:"job_id"`
	State          string   `json:"state"`
	Limit          int      `json:"limit"`
}

// privacyMsg is a call's privacy requirement in the driver protocol.
type privacyMsg struct {
	ZDR        bool     `json:"zdr"`
	NoTraining bool     `json:"no_training"`
	Regions    []string `json:"regions"`
}

// regionLabel is a region an SDK sends: 1 to 64 characters of a-z, 0-9 and -, starting with a letter or digit. A comma
// or = in a label would change the header's meaning; bobr checks the rest.
var regionLabel = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)

// privacyHeader is the header form of p: zdr, no-training, then region=<label> for each region in the order given,
// joined by ", "; "" for nil or no item. A bad region is the SDK's own error, before anything is sent.
func privacyHeader(p *privacyMsg) (string, *sdkError) {
	if p == nil {
		return "", nil
	}
	var items []string
	if p.ZDR {
		items = append(items, "zdr")
	}
	if p.NoTraining {
		items = append(items, "no-training")
	}
	for _, r := range p.Regions {
		if !regionLabel.MatchString(r) {
			return "", &sdkError{Code: "invalid", Message: fmt.Sprintf("privacy region %q must be lowercase letters, digits and dashes", r)}
		}
		items = append(items, "region="+r)
	}
	return strings.Join(items, ", "), nil
}

// finalCodes are bobr's error codes that are never retryable and never the gateway being down: falling back on one
// would send the prompt to a vendor that does not meet the call's requirement, or on the app's key.
var finalCodes = map[string]bool{"privacy_unmet": true, "pick_not_allowed": true, "tenant_key_required": true, "tenant_key_rejected": true}

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// Send goes through JSON both ways, so the driver sees and answers what an external one would.
func (d *refDriver) Send(in map[string]any) (map[string]any, error) {
	b, _ := json.Marshal(in)
	var m msg
	var ans any
	if err := json.Unmarshal(b, &m); err != nil {
		ans = fail(&sdkError{Code: "driver", Message: err.Error()})
	} else {
		ans = d.dispatch(m)
	}
	b, _ = json.Marshal(ans)
	var out map[string]any
	return out, json.Unmarshal(b, &out)
}

func (d *refDriver) dispatch(m msg) any {
	if m.Op == "config" {
		d.c = newRefClient(m)
		return map[string]any{"ok": true, "features": []string{"batch"}}
	}
	if d.c == nil {
		return fail(&sdkError{Code: "driver", Message: "send config first"})
	}
	switch m.Op {
	case "call", "stream":
		m, childID, err := withTrace(m)
		if err != nil {
			return fail(err)
		}
		res, events, err := d.c.call(m, m.Op == "stream")
		if err != nil {
			return fail(err)
		}
		ans := res
		if m.Op == "stream" {
			ans = map[string]any{"events": len(events), "text": strings.Join(events, ""), "result": res}
		}
		ans["ok"] = true
		if childID != "" {
			ans["active_span_id"] = childID
		}
		return ans
	case "resolve":
		raw, err := d.c.resolve(m)
		if err != nil {
			return fail(err)
		}
		return map[string]any{"ok": true, "resolved": raw}
	case "report":
		out, err := d.c.report(m.Rows)
		if err != nil {
			return fail(err)
		}
		out["ok"] = true
		return out
	case "flush":
		return map[string]any{"ok": true, "pending": d.c.flush()}
	case "batch_submit":
		out, err := d.c.batchSubmit(m)
		if err != nil {
			return fail(err)
		}
		out["ok"] = true
		return out
	case "batch_show":
		job, err := d.c.batch("GET", jobPath(m.JobID, ""), nil, nil)
		if err != nil {
			return fail(err)
		}
		return map[string]any{"ok": true, "job_id": job["id"], "job": job}
	case "batch_results":
		results, err := d.c.batchResults(m.JobID, m.State, m.Limit)
		if err != nil {
			return fail(err)
		}
		slices.SortStableFunc(results, func(a, b map[string]any) int {
			x, _ := a["custom_id"].(string)
			y, _ := b["custom_id"].(string)
			return strings.Compare(x, y)
		})
		return map[string]any{"ok": true, "results": results}
	case "outcome":
		out, err := d.c.outcome(m)
		if err != nil {
			return fail(err)
		}
		out["ok"] = true
		return out
	}
	return fail(&sdkError{Code: "driver", Message: "unknown op " + strconv.Quote(m.Op)})
}

// withTrace is R15's trace context, as an SDK takes it from the span active when a call starts. With active_span, the
// driver makes a child of that span (its trace id and flags, a new span id) and returns the child's span id. When the
// caller set no traceparent, the child's goes, with the active span's trace state when it is one that may travel. A
// caller's traceparent goes as given, with the caller's tracestate; a tracestate never goes without a traceparent.
func withTrace(m msg) (msg, string, *sdkError) {
	if m.TraceParent == "" {
		m.TraceState = ""
	}
	if m.ActiveSpan == nil {
		return m, "", nil
	}
	p := traceParent.FindStringSubmatch(m.ActiveSpan.TraceParent)
	if p == nil {
		return m, "", &sdkError{Code: "driver", Message: "active_span.traceparent is not a valid version-00 traceparent"}
	}
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	spanID := hex.EncodeToString(b)
	if m.TraceParent == "" {
		m.TraceParent = "00-" + p[1] + "-" + spanID + "-" + p[3]
		if ts := m.ActiveSpan.TraceState; len(ts) <= 512 && strings.IndexFunc(ts, func(r rune) bool { return r < 0x20 || r > 0x7e }) < 0 {
			m.TraceState = ts
		}
	}
	return m, spanID, nil
}

// sdkError is R4's error.
type sdkError struct {
	Code         string `json:"code"`
	Message      string `json:"message"`
	Status       int    `json:"status"`
	RetryAfterMS int64  `json:"retry_after_ms"`
	CallID       string `json:"call_id"`
	Retryable    bool   `json:"retryable"`
}

func fail(e *sdkError) map[string]any { return map[string]any{"ok": false, "error": e} }

// refClient is one SDK client (R1).
type refClient struct {
	url, key, configPath string
	vendorKeys           map[string]string
	ttl                  time.Duration
	http                 *http.Client
	cache                map[string]cached
	queue                []map[string]any
}

type cached struct {
	Resolved json.RawMessage `json:"resolved"`
	At       time.Time       `json:"at"`
}

func newRefClient(m msg) *refClient {
	timeout := time.Duration(m.TimeoutMS) * time.Millisecond
	c := &refClient{
		url: strings.TrimRight(m.URL, "/"), key: m.Key, configPath: m.ConfigPath, vendorKeys: m.VendorKeys,
		ttl: time.Duration(m.ResolveTTLMS) * time.Millisecond, cache: map[string]cached{},
		// R6: the timeout bounds the wait for the response headers. R13: one connection per request,
		// so the transport never resends a request on a reused connection.
		http: &http.Client{Transport: &http.Transport{
			DialContext: (&net.Dialer{Timeout: timeout}).DialContext, ResponseHeaderTimeout: timeout, DisableKeepAlives: true,
		}},
	}
	if c.configPath != "" { // R12: a file that is missing or invalid is ignored
		if b, err := os.ReadFile(c.configPath); err == nil {
			var file map[string]cached
			if json.Unmarshal(b, &file) == nil && file != nil {
				c.cache = file
			}
		}
		if b, err := os.ReadFile(c.configPath + ".queue"); err == nil {
			var rows []map[string]any
			if json.Unmarshal(b, &rows) == nil {
				for _, r := range rows {
					if r != nil {
						c.enqueue(r)
					}
				}
			}
		}
	}
	return c
}

// cacheKey is R7's key: the four whole values joined by a separator none of them can hold, and the pick and the
// privacy requirement's header form after them only when either is set, so a four-value key keeps working.
func cacheKey(operation, tenant, entity, variant, pick, privacy string) string {
	key := operation + "\x00" + tenant + "\x00" + entity + "\x00" + variant
	if pick != "" || privacy != "" {
		key += "\x00" + pick + "\x00" + privacy
	}
	return key
}

// do sends one request. down is R5: no HTTP answer, or a 502, 503 or 504 without X-Bobr-Call-Id.
// A timeout is an error and never down (R6), and so is a request that failed before it went out (a header
// value with a newline): bobr never saw it. The caller closes resp.Body.
func (c *refClient) do(req *http.Request) (resp *http.Response, down bool, err *sdkError) {
	sent := false // set when the transport starts connecting, after it has checked the request
	req = req.WithContext(httptrace.WithClientTrace(req.Context(), &httptrace.ClientTrace{GetConn: func(string) { sent = true }}))
	resp, e := c.http.Do(req)
	if e != nil {
		var ne net.Error
		switch {
		case !sent:
			return nil, false, &sdkError{Code: "driver", Message: "the request was not sent: " + e.Error()}
		case errors.As(e, &ne) && ne.Timeout():
			return nil, false, &sdkError{Code: "timeout", Message: e.Error()}
		}
		return nil, true, &sdkError{Code: "gateway_unreachable", Message: e.Error()}
	}
	switch resp.StatusCode {
	case http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		if resp.Header.Get(core.HeaderCallID) == "" {
			// A body with a final code is bobr's own answer, an error and never down. Keep the bytes for readError.
			b, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			resp.Body = io.NopCloser(bytes.NewReader(b))
			var body struct {
				Error struct {
					Code any `json:"code"`
				} `json:"error"`
			}
			_ = json.Unmarshal(b, &body)
			if code, _ := body.Error.Code.(string); finalCodes[code] {
				return resp, false, nil
			}
			return resp, true, nil
		}
	}
	return resp, false, nil
}

// newRequest builds a request to bobr. A URL it cannot build a request from is the driver's own error.
func (c *refClient) newRequest(method, path string, body any) (*http.Request, *sdkError) {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, c.url+path, rd)
	if err != nil {
		return nil, &sdkError{Code: "driver", Message: "the request was not sent: " + err.Error()}
	}
	req.Header.Set("Authorization", "Bearer "+c.key)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return req, nil
}

// readError is R4.
func readError(resp *http.Response) *sdkError {
	b, _ := io.ReadAll(resp.Body)
	var body struct {
		Error struct {
			Code    any    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.Unmarshal(b, &body)
	e := &sdkError{Code: fmt.Sprintf("http_%d", resp.StatusCode), Message: resp.Status, Status: resp.StatusCode,
		CallID: resp.Header.Get(core.HeaderCallID), Retryable: resp.Header.Get(core.HeaderShouldRetry) == "true"}
	if code, ok := body.Error.Code.(string); ok && code != "" {
		e.Code = code
	}
	if finalCodes[e.Code] {
		e.Retryable = false // whatever x-should-retry says
	}
	if body.Error.Message != "" {
		e.Message = body.Error.Message
	}
	if secs, err := strconv.ParseInt(strings.TrimSpace(resp.Header.Get("Retry-After")), 10, 64); err == nil && secs >= 0 {
		e.RetryAfterMS = secs * 1000
	}
	return e
}

// call is R2 and R3, with R8's fallback when the gateway is down. It returns the call answer and,
// for a stream, its text events.
func (c *refClient) call(m msg, stream bool) (map[string]any, []string, *sdkError) {
	privacy, perr := privacyHeader(m.Privacy) // a bad region ends the call before anything is sent
	if perr != nil {
		return nil, nil, perr
	}
	body := map[string]any{"messages": m.Messages}
	if m.Model != "" {
		body["model"] = m.Model
	}
	if m.MaxTokens > 0 {
		body["max_tokens"] = m.MaxTokens
	}
	if m.Temperature != nil {
		body["temperature"] = *m.Temperature
	}
	if m.Thinking != "" {
		body["reasoning_effort"] = effort(m.Thinking)
	}
	if stream {
		body["stream"], body["stream_options"] = true, map[string]any{"include_usage": true}
	}
	req, err := c.newRequest("POST", "/v1/chat/completions", body)
	if err != nil {
		return nil, nil, err
	}
	if stream {
		req.Header.Set("Accept", "text/event-stream")
	}
	req.Header.Set(core.HeaderOperation, m.Operation)
	for h, v := range map[string]string{
		core.HeaderTenant: m.Tenant, core.HeaderEntity: m.Entity, core.HeaderUnit: m.Unit, core.HeaderSession: m.Session,
		core.HeaderVariant: m.Variant, core.HeaderRun: m.Run, core.HeaderTraceParent: m.TraceParent,
		core.HeaderPick: m.Pick, core.HeaderPrivacy: privacy,
		core.HeaderTraceState:   m.TraceState, // withTrace keeps it only beside a traceparent
		core.HeaderCacheControl: cacheControl(m),
	} {
		if v != "" {
			req.Header.Set(h, v)
		}
	}
	resp, down, err := c.do(req)
	if down {
		if resp != nil {
			resp.Body.Close()
		}
		res, err := c.direct(m)
		if err != nil {
			return nil, nil, err
		}
		var events []string
		if t, _ := res["text"].(string); stream && t != "" {
			events = []string{t}
		}
		return res, events, nil
	}
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	var res map[string]any
	var events []string
	switch {
	case resp.StatusCode != http.StatusOK:
		return nil, nil, readError(resp)
	case !stream:
		b, _ := io.ReadAll(resp.Body)
		if res, err = readResult(b, resp.Header); err != nil {
			return nil, nil, err
		}
	case strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream"):
		if res, events, err = readStream(resp); err != nil {
			return nil, nil, err
		}
	default:
		return nil, nil, readError(resp)
	}
	res["via"] = "gateway"
	// R7: refresh the config when it is missing or stale, with the call's model; a failed resolve never fails the call.
	// The reference driver resolves before it returns: a background resolve that ends before the call returns is one
	// timing R7 allows, and no case can tell the two apart.
	if got, ok := c.cache[cacheKey(m.Operation, m.Tenant, m.Entity, m.Variant, m.Pick, privacy)]; !ok || time.Since(got.At) > c.ttl {
		_, _ = c.resolve(msg{Operation: m.Operation, Model: m.Model, Tenant: m.Tenant, Entity: m.Entity, Variant: m.Variant,
			Pick: m.Pick, Privacy: m.Privacy})
	}
	c.flush() // R11
	return res, events, nil
}

// cacheControl is the X-Bobr-Cache-Control value of a call's cache options: no-cache, no-store and
// max-age=<n>, in that order, joined by ", ". max-age goes only when it is a whole number from 0 to
// 31536000. Nothing set is "", and no header goes.
func cacheControl(m msg) string {
	if m.Cache == nil {
		return ""
	}
	var d []string
	if m.Cache.NoCache {
		d = append(d, "no-cache")
	}
	if m.Cache.NoStore {
		d = append(d, "no-store")
	}
	if n := m.Cache.MaxAgeSeconds; n != nil && *n >= 0 && *n <= 31536000 {
		d = append(d, "max-age="+strconv.Itoa(*n))
	}
	return strings.Join(d, ", ")
}

// effort is the thinking level as reasoning_effort: max is written xhigh.
func effort(level string) string {
	if level == "max" {
		return "xhigh"
	}
	return level
}

// readResult reads an OpenAI chat completion and the bobr headers (R2).
func readResult(b []byte, h http.Header) (map[string]any, *sdkError) {
	var out struct {
		Choices []struct {
			Message      struct{ Content any } `json:"message"`
			FinishReason string                `json:"finish_reason"`
		} `json:"choices"`
		Usage map[string]any `json:"usage"`
	}
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, &sdkError{Code: "bad_response", Message: "the answer is not a chat completion: " + err.Error(), Status: 200,
			CallID: h.Get(core.HeaderCallID)}
	}
	text, finish := "", ""
	if len(out.Choices) > 0 {
		text, finish = contentText(out.Choices[0].Message.Content), out.Choices[0].FinishReason
	}
	res := result(h)
	res["text"], res["finish_reason"], res["usage"] = text, finish, normalize(out.Usage)
	if cost, err := strconv.ParseFloat(h.Get(core.HeaderCost), 64); err == nil {
		res["cost_usd"] = cost
	}
	return res, nil
}

// result is a call answer with the fields the headers give, and every other field empty. Empty headers (a
// direct call) give the cache status off.
func result(h http.Header) map[string]any {
	return map[string]any{
		"text": "", "finish_reason": "", "usage": normalize(nil), "call_id": h.Get(core.HeaderCallID),
		"vendor": h.Get(core.HeaderVendor), "model": h.Get(core.HeaderModel), "variant": h.Get(core.HeaderVariant),
		"cost_usd": nil, "fell_back": h.Get(core.HeaderFellBack) == "true", "via": "gateway",
		"trace_id": h.Get(core.HeaderTraceID), "payer": h.Get(core.HeaderPayer), "privacy": h.Get(core.HeaderPrivacy),
		"cache": cacheResult(h),
	}
}

// digits is a whole number of digits, as X-Bobr-Cache-Age must be to count.
var digits = regexp.MustCompile(`^[0-9]+$`)

// cacheResult is the cache result of R2: the status (trimmed, off when absent or empty), the reason, and the
// age in seconds when X-Bobr-Cache-Age is a whole number of digits, else 0.
func cacheResult(h http.Header) map[string]any {
	status := strings.TrimSpace(h.Get(core.HeaderCache))
	if status == "" {
		status = "off"
	}
	age := 0
	if a := h.Get(core.HeaderCacheAge); digits.MatchString(a) {
		if n, err := strconv.Atoi(a); err == nil {
			age = n
		}
	}
	return map[string]any{"status": status, "reason": h.Get(core.HeaderCacheReason), "age_seconds": age}
}

// contentText is a message content: a string, or the text parts of an array joined.
func contentText(c any) string {
	switch v := c.(type) {
	case string:
		return v
	case []any:
		var sb strings.Builder
		for _, p := range v {
			if part, ok := p.(map[string]any); ok {
				if s, ok := part["text"].(string); ok {
					sb.WriteString(s)
				}
			}
		}
		return sb.String()
	}
	return ""
}

// normalize is R10: OpenAI usage into six disjoint counts.
func normalize(u map[string]any) map[string]int64 {
	n := func(path ...string) int64 {
		var v any = u
		for _, p := range path {
			m, _ := v.(map[string]any)
			v = m[p]
		}
		f, _ := v.(float64)
		return int64(f)
	}
	read, write := n("prompt_tokens_details", "cached_tokens"), n("prompt_tokens_details", "cache_write_tokens")
	reasoning := n("completion_tokens_details", "reasoning_tokens")
	return map[string]int64{
		"input_tokens": max(0, n("prompt_tokens")-read-write), "cache_read_tokens": max(0, read),
		"cache_write_tokens": max(0, write), "cache_write_long_tokens": 0,
		"reasoning_tokens": max(0, reasoning), "output_tokens": max(0, n("completion_tokens")-reasoning),
	}
}

// readStream is R3: server-sent events, one chunk per data line, until data: [DONE].
func readStream(resp *http.Response) (map[string]any, []string, *sdkError) {
	callID := resp.Header.Get(core.HeaderCallID)
	var events []string
	var usage map[string]any
	finish := ""
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 0, 64<<10), 16<<20)
	for sc.Scan() {
		data, ok := strings.CutPrefix(strings.TrimRight(sc.Text(), "\r"), "data:")
		if !ok {
			continue // blank, a comment, event:, id:, retry:
		}
		data = strings.TrimPrefix(data, " ")
		if data == "[DONE]" {
			res := result(resp.Header)
			res["text"], res["finish_reason"], res["usage"] = strings.Join(events, ""), finish, normalize(usage)
			return res, events, nil
		}
		var chunk struct {
			Choices []struct {
				Delta        struct{ Content any } `json:"delta"`
				FinishReason *string               `json:"finish_reason"`
			} `json:"choices"`
			Usage map[string]any `json:"usage"`
			Error *struct {
				Code    any    `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal([]byte(data), &chunk) != nil {
			continue
		}
		if chunk.Error != nil {
			code, _ := chunk.Error.Code.(string)
			if code == "" {
				code = "stream_error"
			}
			return nil, nil, &sdkError{Code: code, Message: chunk.Error.Message, Status: 200, CallID: callID}
		}
		if len(chunk.Choices) > 0 {
			if s, ok := chunk.Choices[0].Delta.Content.(string); ok && s != "" {
				events = append(events, s)
			}
			if f := chunk.Choices[0].FinishReason; f != nil && *f != "" {
				finish = *f
			}
		}
		if chunk.Usage != nil {
			usage = chunk.Usage
		}
	}
	return nil, nil, &sdkError{Code: "stream_error", Message: "the stream ended before data: [DONE]", Status: 200, CallID: callID}
}

// resolve is R7's resolve: the named variant, else the stable one (fallback=true), never a unit's draw.
// It stores a successful answer in the cache.
func (c *refClient) resolve(m msg) (json.RawMessage, *sdkError) {
	privacy, perr := privacyHeader(m.Privacy)
	if perr != nil {
		return nil, perr
	}
	q := url.Values{"operation": {m.Operation}, "type": {"chat"}}
	for k, v := range map[string]string{"model": m.Model, "tenant": m.Tenant, "entity": m.Entity, "pick": m.Pick, "privacy": privacy} {
		if v != "" {
			q.Set(k, v)
		}
	}
	if m.Variant != "" {
		q.Set("variant", m.Variant)
	} else {
		q.Set("fallback", "true")
	}
	req, err := c.newRequest("GET", "/admin/v1/resolve?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	resp, _, err := c.do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, readError(resp)
	}
	b, _ := io.ReadAll(resp.Body)
	if !json.Valid(b) {
		return nil, &sdkError{Code: "bad_response", Message: "the resolve answer is not JSON", Status: 200}
	}
	c.cache[cacheKey(m.Operation, m.Tenant, m.Entity, m.Variant, m.Pick, privacy)] = cached{Resolved: json.RawMessage(bytes.TrimSpace(b)), At: time.Now()}
	c.save()
	c.flush() // R11
	return json.RawMessage(b), nil
}

// save is R12: the cache, in the config file.
func (c *refClient) save() {
	if c.configPath == "" {
		return
	}
	b, _ := json.Marshal(c.cache)
	replaceFile(c.configPath, b)
}

// saveQueue is R12: the queue of R11, as a JSON array of the rows, in <config path>.queue.
func (c *refClient) saveQueue() {
	if c.configPath == "" {
		return
	}
	b, _ := json.Marshal(append([]map[string]any{}, c.queue...))
	replaceFile(c.configPath+".queue", b)
}

// replaceFile is R12's write: a temporary file in the same folder renamed over path, mode 0600. A failed write is
// ignored.
func replaceFile(path string, b []byte) {
	f, err := os.CreateTemp(filepath.Dir(path), ".bobr-*.tmp")
	if err != nil {
		return
	}
	_, werr := f.Write(b)
	cerr := f.Close()
	if werr != nil || cerr != nil || os.Chmod(f.Name(), 0o600) != nil || os.Rename(f.Name(), path) != nil {
		_ = os.Remove(f.Name())
	}
}

// The parts of a resolved config the direct call reads.
type resolvedConfig struct {
	Group            string `json:"group"`
	Variant          string `json:"variant"`
	ModelName        string `json:"model_name"`
	ModelVersion     int64  `json:"model_version"`
	ConfigHash       string `json:"config_hash"`
	NoDirectFallback bool   `json:"no_direct_fallback"`
	Settings         struct {
		Thinking    string   `json:"thinking"`
		MaxTokens   int      `json:"max_tokens"`
		Temperature *float64 `json:"temperature"`
	} `json:"settings"`
	Model struct {
		Price price `json:"price"`
		Route []struct {
			Vendors []struct {
				Vendor      string `json:"vendor"`
				VendorModel string `json:"vendor_model"`
				Price       *price `json:"price"`
			} `json:"vendors"`
		} `json:"route"`
	} `json:"model"`
	Vendors map[string]struct {
		Adapter        string `json:"adapter"`
		BaseURL        string `json:"base_url"`
		KeyHeader      string `json:"key_header"`
		MaxTokensField string `json:"max_tokens_field"`
	} `json:"vendors"`
}

type price struct {
	Input          float64 `json:"input"`
	CacheRead      float64 `json:"cache_read"`
	CacheWrite     float64 `json:"cache_write"`
	CacheWriteLong float64 `json:"cache_write_long"`
	Reasoning      float64 `json:"reasoning"`
	Output         float64 `json:"output"`
	PerUnit        float64 `json:"per_unit"`
}

// direct is R8: the call made straight to the operation's first vendor, with the row R11 queues.
func (c *refClient) direct(m msg) (map[string]any, *sdkError) {
	unreachable := func(format string, a ...any) *sdkError {
		return &sdkError{Code: "gateway_unreachable", Message: "the gateway is down and " + fmt.Sprintf(format, a...)}
	}
	privacy, _ := privacyHeader(m.Privacy) // call checked it before it sent anything
	got, ok := c.cache[cacheKey(m.Operation, m.Tenant, m.Entity, m.Variant, m.Pick, privacy)]
	if !ok {
		return nil, unreachable("no config is cached for operation %q", m.Operation)
	}
	var cfg resolvedConfig
	err := json.Unmarshal(got.Resolved, &cfg)
	if err == nil && cfg.NoDirectFallback {
		return nil, unreachable("the cached config of operation %q says no_direct_fallback: it never goes to a vendor directly", m.Operation)
	}
	if err != nil || len(cfg.Model.Route) == 0 || len(cfg.Model.Route[0].Vendors) == 0 {
		return nil, unreachable("the cached config of operation %q has no route", m.Operation)
	}
	rv := cfg.Model.Route[0].Vendors[0]
	ep, ok := cfg.Vendors[rv.Vendor]
	if !ok {
		return nil, unreachable("the cached config names no endpoint for vendor %s", rv.Vendor)
	}
	if ep.Adapter != "openai" {
		return nil, unreachable("this SDK cannot call the %s adapter of vendor %s directly", ep.Adapter, rv.Vendor)
	}
	key, ok := c.vendorKeys[rv.Vendor]
	if !ok || key == "" {
		return nil, unreachable("the app holds no key for vendor %s", rv.Vendor)
	}

	body := map[string]any{"model": cmp(rv.VendorModel, cfg.ModelName), "messages": m.Messages}
	maxTokens := m.MaxTokens
	if cfg.Settings.MaxTokens > 0 {
		maxTokens = cfg.Settings.MaxTokens
	}
	if maxTokens > 0 {
		body[cmp(ep.MaxTokensField, "max_tokens")] = maxTokens
	}
	if t := cfg.Settings.Temperature; t != nil {
		body["temperature"] = *t
	} else if m.Temperature != nil {
		body["temperature"] = *m.Temperature
	}
	if level := cmp(cfg.Settings.Thinking, m.Thinking); level != "" {
		body["reasoning_effort"] = effort(level)
	}
	b, _ := json.Marshal(body)
	req, err := http.NewRequest("POST", strings.TrimRight(ep.BaseURL, "/")+"/chat/completions", bytes.NewReader(b))
	if err != nil { // nothing went to the vendor, so no attempt and no row
		return nil, &sdkError{Code: "driver", Message: fmt.Sprintf("vendor %s: the request was not sent: %v", rv.Vendor, err)}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if ep.KeyHeader != "" {
		req.Header.Set(ep.KeyHeader, key)
	} else {
		req.Header.Set("Authorization", "Bearer "+key)
	}

	id, start := core.NewID(), time.Now()
	resp, err := c.http.Do(req)
	row := map[string]any{
		"id": id, "call_id": id, "attempt": 1, "started_at": start.UTC().Format(time.RFC3339Nano),
		"operation": m.Operation, "group": cfg.Group, "variant": cfg.Variant, "type": "chat",
		"model": cfg.ModelName, "model_version": cfg.ModelVersion, "vendor": rv.Vendor, "vendor_model": body["model"],
		"usage": normalize(nil), "cost_usd": 0, "cost_source": "none", "cache_status": "off",
		"tenant": m.Tenant, "entity": m.Entity, "unit_key": m.Unit, "config_hash": cfg.ConfigHash,
		"external_id": id, "trusted": false, "source": "ingest", "trace_id": traceID(m.TraceParent, id),
	}
	if span := spanID(m.TraceParent); span != "" {
		row["parent_span_id"] = span
	}
	if m.Session != "" {
		row["session_id"] = m.Session
	}
	if m.Run != "" {
		row["run"] = m.Run
	}
	if m.Variant != "" {
		row["variant_forced"] = true
	}
	defer func() {
		row["latency_ms"] = time.Since(start).Milliseconds()
		c.enqueue(row)
		c.saveQueue() // before the call returns (R12)
	}()
	if err != nil {
		row["status"], row["error_kind"] = "error", "server_error"
		code := "vendor_error"
		if ne := net.Error(nil); errors.As(err, &ne) && ne.Timeout() {
			code = "timeout" // R6
		}
		return nil, &sdkError{Code: code, Message: fmt.Sprintf("vendor %s: %v", rv.Vendor, err)}
	}
	defer resp.Body.Close()
	rb, _ := io.ReadAll(resp.Body)
	var res map[string]any
	var serr *sdkError
	if resp.StatusCode == http.StatusOK {
		res, serr = readResult(rb, http.Header{})
	}
	if resp.StatusCode != http.StatusOK || serr != nil {
		row["status"], row["error_kind"], row["http_status"] = "error", errorKind(resp.StatusCode, rb), resp.StatusCode
		return nil, &sdkError{Code: "vendor_error", Message: fmt.Sprintf("vendor %s answered %s", rv.Vendor, resp.Status), Status: resp.StatusCode}
	}
	p := cfg.Model.Price
	if rv.Price != nil {
		p = *rv.Price
	}
	usage := res["usage"].(map[string]int64)
	cost, source := refCost(p, usage)
	res["via"], res["call_id"], res["vendor"], res["model"], res["variant"] = "direct", id, rv.Vendor, cfg.ModelName, cfg.Variant
	res["payer"], res["privacy"] = "", "" // no bobr answer
	res["trace_id"] = row["trace_id"]
	res["cost_usd"], res["fell_back"] = cost, false
	row["status"], row["finish_reason"], row["usage"], row["cost_usd"], row["cost_source"] = "ok", res["finish_reason"], usage, cost, source
	return res, nil
}

// traceParent is a valid version-00 traceparent: 00-<32 lowercase hex>-<16 lowercase hex>-<2 lowercase hex>.
var traceParent = regexp.MustCompile(`^00-([0-9a-f]{32})-([0-9a-f]{16})-([0-9a-f]{2})$`)

// traceIDs are the trace id and span id of a valid traceparent whose ids are not all zeros, or "" and "".
func traceIDs(traceparent string) (trace, span string) {
	if p := traceParent.FindStringSubmatch(traceparent); p != nil && strings.Trim(p[1], "0") != "" && strings.Trim(p[2], "0") != "" {
		return p[1], p[2]
	}
	return "", ""
}

// traceID is R11's trace_id: the trace id of a valid traceparent, else the call id without dashes.
func traceID(traceparent, callID string) string {
	if trace, _ := traceIDs(traceparent); trace != "" {
		return trace
	}
	return strings.ReplaceAll(callID, "-", "")
}

// spanID is R11's parent_span_id: the span id of a valid traceparent, else "".
func spanID(traceparent string) string {
	_, span := traceIDs(traceparent)
	return span
}

// cmp is a, or b when a is "".
func cmp(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// errorKind is R11's error kind of a direct call's failed answer.
func errorKind(status int, body []byte) string {
	var e struct {
		Error struct {
			Code any `json:"code"`
		} `json:"error"`
	}
	_ = json.Unmarshal(body, &e)
	switch {
	case status == http.StatusTooManyRequests:
		return "rate_limit"
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return "auth"
	case status == http.StatusNotFound:
		return "unavailable"
	case status == http.StatusBadRequest && e.Error.Code == "context_length_exceeded":
		return "context_length"
	case status >= 400 && status < 500:
		return "bad_request"
	}
	return "server_error"
}

// refCost is R9.
func refCost(p price, u map[string]int64) (float64, string) {
	in, read, write, long := u["input_tokens"], u["cache_read_tokens"], u["cache_write_tokens"], u["cache_write_long_tokens"]
	reasoning, out := u["reasoning_tokens"], u["output_tokens"]
	if in+read+write+long+reasoning+out == 0 || p == (price{}) {
		return 0, "none"
	}
	if p == (price{PerUnit: p.PerUnit}) {
		return 0, "estimate"
	}
	source := "price_table"
	// rate is price, or fallback when price is 0; a cache class with tokens that falls back is an estimate.
	rate := func(price, fallback float64, tokens int64, cache bool) float64 {
		if price == 0 && tokens != 0 && cache {
			source = "estimate"
		}
		if price == 0 {
			price = fallback
		}
		if price == 0 && tokens != 0 {
			source = "estimate"
		}
		return price
	}
	writeRate := rate(p.CacheWrite, p.Input, write, true)
	usd := float64(in)*rate(p.Input, 0, in, false) + float64(read)*rate(p.CacheRead, p.Input, read, true) +
		float64(write)*writeRate + float64(long)*rate(p.CacheWriteLong, writeRate, long, true) +
		float64(reasoning)*rate(p.Reasoning, p.Output, reasoning, false) + float64(out)*rate(p.Output, 0, out, false)
	return math.Round(usd/1e6*1e9) / 1e9, source
}

// enqueue is R11's queue: at most 1000 rows, the oldest dropped first.
func (c *refClient) enqueue(row map[string]any) {
	c.queue = append(c.queue, row)
	if len(c.queue) > 1000 {
		c.queue = c.queue[len(c.queue)-1000:]
	}
}

// flush posts the queue, up to 100 rows per request, oldest first (R11). A 200 removes the request's rows. A 400
// removes the one row its message "calls[N]: ..." names, else every row of the request: sending them again cannot
// succeed. Any other answer, or none, stops the posting. It returns how many rows are still queued, and writes the
// queue file (R12) when it removed any.
func (c *refClient) flush() int {
	queued := len(c.queue)
	defer func() {
		if len(c.queue) != queued {
			c.saveQueue()
		}
	}()
	for len(c.queue) > 0 {
		n := min(100, len(c.queue))
		req, err := c.newRequest("POST", "/v1/ledger/calls", map[string]any{"calls": c.queue[:n]})
		if err != nil {
			break
		}
		resp, _, err := c.do(req)
		if err != nil {
			break
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		switch resp.StatusCode {
		case http.StatusOK:
			c.queue = c.queue[n:]
		case http.StatusBadRequest:
			if i, ok := badRow(body, n); ok {
				c.queue = append(c.queue[:i:i], c.queue[i+1:]...)
			} else {
				c.queue = c.queue[n:]
			}
		default:
			return len(c.queue)
		}
	}
	return len(c.queue)
}

// badRowMessage is the start of the message of a 400 answer from the ledger that names the row at fault.
var badRowMessage = regexp.MustCompile(`^calls\[([0-9]+)\]:`)

// badRow is the row of a request of n rows that a 400 answer's message "calls[N]: ..." names.
func badRow(body []byte, n int) (int, bool) {
	var e struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.Unmarshal(body, &e)
	m := badRowMessage.FindStringSubmatch(e.Error.Message)
	if m == nil {
		return 0, false
	}
	i, err := strconv.Atoi(m[1])
	return i, err == nil && i < n
}

// report is R11's report: rows get an id, call_id and external_id when they have none.
func (c *refClient) report(rows []map[string]any) (map[string]any, *sdkError) {
	for _, r := range rows {
		if s, _ := r["id"].(string); s == "" {
			r["id"] = core.NewID()
		}
		for _, k := range []string{"call_id", "external_id"} {
			if s, _ := r[k].(string); s == "" {
				r[k] = r["id"]
			}
		}
	}
	if rows == nil {
		rows = []map[string]any{}
	}
	req, err := c.newRequest("POST", "/v1/ledger/calls", map[string]any{"calls": rows})
	if err != nil {
		return nil, err
	}
	resp, _, err := c.do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, readError(resp)
	}
	var out struct {
		Inserted int `json:"inserted"`
		Skipped  int `json:"skipped"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return map[string]any{"inserted": out.Inserted, "skipped": out.Skipped}, nil
}

// outcome is R16: one outcome posted to POST /v1/outcomes, its empty fields left out, sent once (R13).
func (c *refClient) outcome(m msg) (map[string]any, *sdkError) {
	o := map[string]any{}
	for k, v := range map[string]string{
		"name": m.Name, "unit": m.Unit, "tenant": m.Tenant, "entity": m.Entity, "call_id": m.CallID, "at": m.At, "external_id": m.ExternalID,
	} {
		if v != "" {
			o[k] = v
		}
	}
	if m.Value != nil {
		o["value"] = *m.Value
	}
	req, err := c.newRequest("POST", "/v1/outcomes", map[string]any{"outcomes": []map[string]any{o}})
	if err != nil {
		return nil, err
	}
	resp, _, err := c.do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, readError(resp)
	}
	var out struct {
		Inserted   int `json:"inserted"`
		Duplicates int `json:"duplicates"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return map[string]any{"inserted": out.Inserted, "duplicates": out.Duplicates}, nil
}

// The batch limits of R17: rows and JSON body bytes per add request, and results per page.
const (
	batchPageRows  = 10_000
	batchPageBytes = 32 << 20
	batchPageLimit = 1_000
)

// jobPath is a job's route: /v1/batch/jobs/<id>, then /<action> when action is set.
func jobPath(id, action string) string {
	p := "/v1/batch/jobs/" + url.PathEscape(id)
	if action != "" {
		p += "/" + action
	}
	return p
}

// batch sends one request to a job route (R17) and reads the JSON object bobr answered. A job has no fallback: a
// gateway that is down (R5) is gateway_unreachable with status 0, and nothing goes to a vendor. Any status but
// 200 and 201 is R4's error.
func (c *refClient) batch(method, path string, body any, query url.Values) (map[string]any, *sdkError) {
	if len(query) > 0 {
		path += "?" + query.Encode()
	}
	req, err := c.newRequest(method, path, body)
	if err != nil {
		return nil, err
	}
	resp, down, err := c.do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	switch {
	case down:
		return nil, &sdkError{Code: "gateway_unreachable", Message: fmt.Sprintf("bobr answered %d with no %s", resp.StatusCode, core.HeaderCallID)}
	case resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated:
		return nil, readError(resp)
	}
	var out map[string]any
	if json.NewDecoder(resp.Body).Decode(&out) != nil || out == nil {
		return nil, &sdkError{Code: "bad_response", Message: "bobr's answer is not a JSON object", Status: resp.StatusCode}
	}
	return out, nil
}

// batchSpec is the job spec of a batch_submit message, each field that is set under its wire name.
func batchSpec(m msg) map[string]any {
	spec := map[string]any{"operation": m.Operation}
	for k, v := range map[string]string{"within": m.Within, "deadline": m.Deadline, "escalate": m.Escalate} {
		if v != "" {
			spec[k] = v
		}
	}
	if len(m.Lanes) > 0 {
		spec["lanes"] = m.Lanes
	}
	if m.MaxCostUSD != nil {
		spec["max_cost_usd"] = *m.MaxCostUSD
	}
	if m.Confidence != nil {
		spec["confidence"] = *m.Confidence
	}
	if m.MaxConcurrency > 0 {
		spec["max_concurrency"] = m.MaxConcurrency
	}
	return spec
}

// batchPages cuts rows into add requests, in order: at most pageRows rows (10,000 when 0 or more) and at most
// 32 MiB of JSON body each. A row's size is its JSON plus one for the comma, and 64 bytes stay for the envelope.
func batchPages(rows []map[string]any, pageRows int) [][]map[string]any {
	if pageRows <= 0 || pageRows > batchPageRows {
		pageRows = batchPageRows
	}
	var pages [][]map[string]any
	var page []map[string]any
	size := 0
	for _, r := range rows {
		b, _ := json.Marshal(r)
		n := len(b) + 1
		if len(page) > 0 && (len(page) >= pageRows || size+n > batchPageBytes-64) {
			pages, page, size = append(pages, page), nil, 0
		}
		page, size = append(page, r), size+n
	}
	if len(page) > 0 {
		pages = append(pages, page)
	}
	return pages
}

// batchSubmit is R17's submit: create the job with no rows, add the rows in pages, start it, and with m.Wait
// wait for its end. When an add or the start fails, it cancels the job once, ignores how that ends, and returns
// the first error.
func (c *refClient) batchSubmit(m msg) (map[string]any, *sdkError) {
	job, err := c.batch("POST", "/v1/batch/jobs", map[string]any{"spec": batchSpec(m)}, nil)
	if err != nil {
		return nil, err
	}
	id, _ := job["id"].(string)
	if id == "" {
		return nil, &sdkError{Code: "bad_response", Message: "bobr's job has no id", Status: http.StatusCreated}
	}
	added, skipped := 0, 0
	for _, page := range batchPages(m.Rows, m.PageRows) {
		var got map[string]any
		if got, err = c.batch("POST", jobPath(id, "rows"), map[string]any{"rows": page}, nil); err != nil {
			break
		}
		a, _ := got["added"].(float64)
		s, _ := got["skipped"].(float64)
		added, skipped = added+int(a), skipped+int(s)
	}
	if err == nil {
		job, err = c.batch("POST", jobPath(id, "start"), nil, nil)
	}
	if err != nil {
		_, _ = c.batch("POST", jobPath(id, "cancel"), map[string]any{"reason": "submit failed"}, nil)
		return nil, err
	}
	if m.Wait {
		if job, err = c.batchWait(id); err != nil {
			return nil, err
		}
	}
	return map[string]any{"job_id": id, "job": job, "added": added, "skipped": skipped}, nil
}

// batchWait is R17's wait: it reads the job after 1 second, then after each wait doubled up to 30 seconds, until
// the job is completed or canceled. A failed read is returned, never retried (R13).
func (c *refClient) batchWait(id string) (map[string]any, *sdkError) {
	for delay := time.Second; ; delay = min(2*delay, 30*time.Second) {
		time.Sleep(delay)
		job, err := c.batch("GET", jobPath(id, ""), nil, nil)
		if err != nil {
			return nil, err
		}
		if s, _ := job["state"].(string); s == "completed" || s == "canceled" {
			return job, nil
		}
	}
}

// batchResults is R17's results: every page, by next_cursor, in the order bobr sent them.
func (c *refClient) batchResults(id, state string, limit int) ([]map[string]any, *sdkError) {
	if limit <= 0 || limit > batchPageLimit {
		limit = batchPageLimit
	}
	q := url.Values{"limit": {strconv.Itoa(limit)}}
	if state != "" {
		q.Set("state", state)
	}
	out := []map[string]any{}
	for {
		page, err := c.batch("GET", jobPath(id, "results"), nil, q)
		if err != nil {
			return nil, err
		}
		list, _ := page["results"].([]any)
		for _, r := range list {
			if o, ok := r.(map[string]any); ok {
				out = append(out, o)
			}
		}
		next, _ := page["next_cursor"].(string)
		if next == "" {
			return out, nil
		}
		q.Set("after", next)
	}
}

// TestRefDriverRequestNotSent proves a request the reference driver cannot send is its own error (code
// driver): never a gateway that is down (R5), never a fallback, and never a crash of the test binary.
func TestRefDriverRequestNotSent(t *testing.T) {
	// A gateway that is down by R5, and a cached config whose first vendor has a base URL that does not parse.
	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "gateway unavailable", http.StatusServiceUnavailable)
	}))
	defer down.Close()
	configPath := filepath.Join(t.TempDir(), "bobr-config.json")
	b, _ := json.Marshal(map[string]any{cacheKey("support.reply", "", "", "", "", ""): map[string]any{"at": time.Now(), "resolved": map[string]any{
		"model_name": "small-1", "model": map[string]any{"route": []any{map[string]any{"vendors": []any{map[string]any{"vendor": "v"}}}}},
		"vendors": map[string]any{"v": map[string]any{"adapter": "openai", "base_url": "http://bad host/v1"}},
	}}})
	if err := os.WriteFile(configPath, b, 0o600); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct{ name, url, tenant string }{
		{"a header value with a newline", "http://127.0.0.1:9", "t1\nX-Other: 1"},
		{"a gateway URL that does not parse", "http://bad host", ""},
		{"a vendor URL that does not parse", down.URL, ""},
	} {
		d := newRefDriver(t)
		config := map[string]any{"op": "config", "url": c.url, "key": "k", "vendor_keys": map[string]any{"v": "sk-v"},
			"timeout_ms": 2000, "resolve_ttl_ms": 300000, "config_path": configPath}
		if ans, err := d.Send(config); err != nil || ans["ok"] != true {
			t.Fatalf("%s: config = %v, %v", c.name, ans, err)
		}
		ans, err := d.Send(map[string]any{"op": "call", "operation": "support.reply", "tenant": c.tenant,
			"messages": []any{map[string]any{"role": "user", "content": "hi"}}})
		if err != nil {
			t.Fatal(err)
		}
		if e, _ := ans["error"].(map[string]any); ans["ok"] != false || e["code"] != "driver" {
			t.Errorf("%s: call = %v, want the error code driver", c.name, ans)
		}
	}
}

// TestRefCostCases runs the shared cost cases of R9 through the reference driver's cost function.
func TestRefCostCases(t *testing.T) {
	b, err := os.ReadFile("../../../testdata/cost-cases.json")
	if errors.Is(err, os.ErrNotExist) {
		t.Skip("testdata/cost-cases.json does not exist yet; the pricer's task writes it")
	}
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Tolerance float64 `json:"tolerance_usd"`
		Cases     []struct {
			Name        string         `json:"name"`
			Price       price          `json:"price"`
			VendorPrice *price         `json:"vendor_price"`
			Usage       map[string]any `json:"usage"`
			CostUSD     float64        `json:"cost_usd"`
			CostSource  string         `json:"cost_source"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(b, &file); err != nil {
		t.Fatal(err)
	}
	ran := 0
	// The SDKs price chat only: unit, modality and counted cases are the gateway's.
	skipKeys := []string{"units", "vendor_cost_usd", "audio_input_tokens", "image_input_tokens", "audio_output_tokens", "image_output_tokens", "units_counted"}
	for _, c := range file.Cases {
		if slices.ContainsFunc(skipKeys, func(k string) bool { return c.Usage[k] != nil }) {
			continue
		}
		p := c.Price
		if c.VendorPrice != nil {
			p = *c.VendorPrice
		}
		u := map[string]int64{}
		for _, k := range []string{"input_tokens", "cache_read_tokens", "cache_write_tokens", "cache_write_long_tokens", "reasoning_tokens", "output_tokens"} {
			f, _ := c.Usage[k].(float64)
			u[k] = int64(f)
		}
		cost, source := refCost(p, u)
		if math.Abs(cost-c.CostUSD) > file.Tolerance || source != c.CostSource {
			t.Errorf("%s: cost %v %s, want %v %s", c.Name, cost, source, c.CostUSD, c.CostSource)
		}
		ran++
	}
	t.Logf("%d cost cases ran", ran)
}
