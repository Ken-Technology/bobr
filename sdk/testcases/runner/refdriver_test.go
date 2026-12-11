// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package runner_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/sdk/testcases/runner"
)

// The reference driver: an in-process SDK that implements the rules R1 to R21 and P1 to P8 of sdk/testcases/README.md
// and the driver protocol, with net/http and nothing else of bobr but core.NewID for UUIDv7 ids. It must
// not call bobr's packages for behavior, so it stays an honest model of an SDK in another language.

type refDriver struct{ c *refClient }

func newRefDriver(*testing.T) runner.Driver { return &refDriver{} }

// Close waits for the prompt refreshes in flight (P2), so none writes to a case's folder after the case.
func (d *refDriver) Close() error {
	if d.c != nil {
		d.c.prompts.wg.Wait()
	}
	return nil
}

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
	CallID     string   `json:"call_id"`
	Value      *float64 `json:"value"` // a pointer, so a 0 is kept
	At         string   `json:"at"`
	ExternalID string   `json:"external_id"`
	Choice     string   `json:"choice"`  // a score's choice (R20)
	Comment    string   `json:"comment"` // a score's comment (R20)
	ID         string   `json:"id"`      // the score score_delete withdraws, when it names no external_id (R20)

	// trace (R21): the trace's fields and its steps, each a tool {name, args, result} or a call message. A score's other
	// targets (R20): trace_id with an optional span_id, or session_id.
	User      string `json:"user"`
	Input     any    `json:"input"`
	Output    any    `json:"output"`
	Sensitive bool   `json:"sensitive"`
	Steps     []msg  `json:"steps"`
	Args      any    `json:"args"`
	Result    any    `json:"result"`
	TraceID   string `json:"trace_id"`
	SpanID    string `json:"span_id"`
	SessionID string `json:"session_id"`

	PromptTTLMS    *int            `json:"prompt_ttl_ms"`    // absent: 60000
	PromptCacheDir string          `json:"prompt_cache_dir"` // P4
	Name           string          `json:"name"`             // a prompt's name (prompt_get, prompt_render), or an outcome's (R16)
	Label          string          `json:"label"`
	Version        int64           `json:"version"`
	Fallback       json.RawMessage `json:"fallback"`  // a text, or [{"role", "content"}]
	Prompt         json.RawMessage `json:"prompt"`    // a prompt for prompt_render, a ref {name, label | version} for call and stream
	Variables      map[string]any  `json:"variables"` // P6 and P7
	// The batch ops (R19). The job spec's fields keep their wire names; a pointer or a zero value is left out.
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

	// evaluate and ocr (R18): the evaluation's items and questions as bobr's JSON, and the OCR document.
	Items              json.RawMessage `json:"items"`
	Questions          json.RawMessage `json:"questions"`
	Context            string          `json:"context"`
	AllowAbstain       bool            `json:"allow_abstain"`
	Extra              json.RawMessage `json:"extra"`
	Document           *ocrDocument    `json:"document"`
	Pages              []int           `json:"pages"`
	IncludeImageBase64 bool            `json:"include_image_base64"`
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
		if d.c != nil {
			d.c.prompts.wg.Wait()
		}
		d.c = newRefClient(m)
		return map[string]any{"ok": true, "features": []string{"prompts", "adapters", "batch", "tracing"}}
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
		d.c.prompts.wg.Wait() // P2: flush waits for every prompt refresh in flight
		return map[string]any{"ok": true, "pending": d.c.flush()}
	case "evaluate", "ocr":
		res, err := d.c.typeCall(m)
		if err != nil {
			return fail(err)
		}
		res["ok"] = true
		return res
	case "budget_check":
		raw, err := d.c.checkBudgets(m)
		if err != nil {
			return fail(err)
		}
		return map[string]any{"ok": true, "check": raw}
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
	case "score":
		sc, err := d.c.score(m)
		if err != nil {
			return fail(err)
		}
		return map[string]any{"ok": true, "score": sc}
	case "score_delete":
		if err := d.c.deleteScore(m.ID, m.ExternalID); err != nil {
			return fail(err)
		}
		return map[string]any{"ok": true}
	case "trace":
		out, err := d.c.trace(m)
		if err != nil {
			return fail(err)
		}
		out["ok"] = true
		return out
	case "prompt_get":
		p, isFallback, err := d.c.getPrompt(m.Name, m.Label, m.Version, m.Fallback)
		if err != nil {
			return fail(err)
		}
		return promptAnswer(p, isFallback)
	case "prompt_render":
		return d.c.renderOp(m)
	case "prompt_preload":
		n, err := d.c.preload(m.Label)
		if err != nil {
			return fail(err)
		}
		return map[string]any{"ok": true, "count": n}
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
	prompts              *promptCache
	waitLimit            time.Duration // how long batchWait waits for a job to end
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
		prompts:   newPromptCache(m),
		waitLimit: batchWaitLimit,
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
	if m.Variables != nil {
		body["bobr_variables"] = m.Variables // P7
	}
	reported := "" // P7: the fetched prompt the app rendered, X-Bobr-Prompt
	if len(m.Prompt) > 0 && string(m.Prompt) != "null" {
		var ref struct {
			Name    string `json:"name"`
			Label   string `json:"label"`
			Version int64  `json:"version"`
		}
		if err := json.Unmarshal(m.Prompt, &ref); err != nil {
			return nil, nil, &sdkError{Code: "driver", Message: "prompt is not {name, label | version}: " + err.Error()}
		}
		p, _, err := c.getPrompt(ref.Name, ref.Label, ref.Version, nil)
		if err != nil {
			return nil, nil, err
		}
		if p.Version > 0 {
			reported = p.Name + "@" + strconv.FormatInt(p.Version, 10)
		}
	}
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
		core.HeaderPrompt:       reported,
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
		"cache": cacheResult(h), "budget": parseBudget(h.Get(core.HeaderBudget)),
	}
}

// Of R17: a budget header's member key, a bare value (anything printable but a space or a quote), an action
// token, a number and a whole number of at most 15 digits.
var (
	sfKey    = regexp.MustCompile(`^[a-z*][a-z0-9_.*-]*$`)
	sfBare   = regexp.MustCompile(`^[!#-~]+$`)
	sfToken  = regexp.MustCompile("^[A-Za-z*][!#$%&'*+.^_`|~0-9A-Za-z:/-]*$")
	sfNumber = regexp.MustCompile(`^-?[0-9]+(\.[0-9]+)?$`)
	sfWhole  = regexp.MustCompile(`^-?[0-9]{1,15}$`)
)

// budgetKeys are the keys of the call answer's budget: R17 reads only these.
var budgetKeys = []string{"name", "bucket", "used", "remaining", "resets", "action"}

// parseBudget is R17: X-Bobr-Budget as the call answer's budget, or nil (JSON null) when there is none or it does
// not parse. It never fails a call. A key it does not know is skipped whatever follows it: a flag, parameters or a
// list (R14).
func parseBudget(v string) map[string]any {
	members, ok := sfMembers(v)
	if !ok {
		return nil
	}
	out := map[string]any{"bucket": "", "resets": nil}
	var used, remaining bool
	for _, mem := range members {
		key, rest := mem, "" // the key runs up to its value or its first parameter
		if i := strings.IndexAny(mem, "=;"); i >= 0 {
			key, rest = mem[:i], mem[i:]
		}
		if !sfKey.MatchString(key) {
			return nil
		}
		if !slices.Contains(budgetKeys, key) {
			continue
		}
		val, ok := strings.CutPrefix(rest, "=")
		if !ok {
			return nil
		}
		str, quoted, ok := sfValue(val)
		if !ok {
			return nil
		}
		switch key {
		case "name", "bucket":
			if !quoted {
				return nil
			}
			out[key] = str
		case "action":
			if !quoted && !sfToken.MatchString(str) {
				return nil
			}
			out[key] = str
		case "used", "remaining":
			if quoted || !sfNumber.MatchString(str) {
				return nil
			}
			f, err := strconv.ParseFloat(str, 64)
			if err != nil {
				return nil // too many digits for a float64
			}
			out[key] = f
			used, remaining = used || key == "used", remaining || key == "remaining"
		case "resets":
			if quoted || !sfWhole.MatchString(str) {
				return nil
			}
			out[key], _ = strconv.ParseInt(str, 10, 64)
		}
	}
	if name, _ := out["name"].(string); name == "" || !used || !remaining {
		return nil
	}
	if action, _ := out["action"].(string); action == "" {
		return nil
	}
	return out
}

// sfMembers splits a header value into its members on the commas outside double quotes, each trimmed of spaces and
// tabs. An empty value, an empty member or a quote left open does not parse.
func sfMembers(v string) ([]string, bool) {
	var members []string
	start, quoted := 0, false
	for i := 0; i < len(v); i++ {
		switch {
		case quoted && v[i] == '\\':
			i++ // the escaped character
		case v[i] == '"':
			quoted = !quoted
		case !quoted && v[i] == ',':
			members = append(members, strings.Trim(v[start:i], " \t"))
			start = i + 1
		}
	}
	if quoted {
		return nil, false
	}
	members = append(members, strings.Trim(v[start:], " \t"))
	for _, m := range members {
		if m == "" {
			return nil, false
		}
	}
	return members, true
}

// sfValue reads a member's value: a string in double quotes, with \" and \\ unescaped and nothing after the closing
// quote, or a bare value (a token or a number). quoted tells which.
func sfValue(v string) (s string, quoted, ok bool) {
	if !strings.HasPrefix(v, `"`) {
		return v, false, sfBare.MatchString(v)
	}
	var b strings.Builder
	for i := 1; i < len(v); i++ {
		switch c := v[i]; {
		case c == '\\':
			if i+1 == len(v) || (v[i+1] != '"' && v[i+1] != '\\') {
				return "", true, false
			}
			i++
			b.WriteByte(v[i])
		case c == '"':
			return b.String(), true, i == len(v)-1
		case c < 0x20 || c > 0x7e:
			return "", true, false
		default:
			b.WriteByte(c)
		}
	}
	return "", true, false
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
	msg := "the stream ended before data: [DONE]"
	switch err := sc.Err(); {
	case errors.Is(err, bufio.ErrTooLong):
		msg = "a stream line is longer than 16 MiB"
	case err != nil:
		msg = fmt.Sprintf("the stream broke before data: [DONE]: %T: %v", err, err)
	}
	return nil, nil, &sdkError{Code: "stream_error", Message: msg, Status: 200, CallID: callID}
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

// checkBudgets is R17's budget check: GET /admin/v1/budget-check with the operation, and the tenant and entity when
// set. It answers bobr's JSON object as sent, or fails by R4. It is sent once, never falls back and posts no rows.
func (c *refClient) checkBudgets(m msg) (json.RawMessage, *sdkError) {
	q := url.Values{"operation": {m.Operation}}
	for k, v := range map[string]string{"tenant": m.Tenant, "entity": m.Entity} {
		if v != "" {
			q.Set(k, v)
		}
	}
	req, err := c.newRequest("GET", "/admin/v1/budget-check?"+q.Encode(), nil)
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
	var obj map[string]any
	if json.Unmarshal(b, &obj) != nil || obj == nil {
		return nil, &sdkError{Code: "bad_response", Message: "bobr's budget check answer is not a JSON object", Status: 200}
	}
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
		Thinking    string          `json:"thinking"`
		MaxTokens   int             `json:"max_tokens"`
		Temperature *float64        `json:"temperature"`
		Prompt      *core.PromptRef `json:"prompt"` // the binding; with no Prompt below, one bobr could not serve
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
	Prompt *refPrompt `json:"prompt"` // the bound prompt (P8)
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
		// The scope the cache is keyed by, so a miss for a variant does not read as a miss for the operation.
		var scope []string
		for _, v := range [][2]string{{"tenant", m.Tenant}, {"entity", m.Entity}, {"variant", m.Variant}, {"pick", m.Pick}, {"privacy", privacy}} {
			if v[1] != "" {
				scope = append(scope, fmt.Sprintf("%s %q", v[0], v[1]))
			}
		}
		if len(scope) > 0 {
			return nil, unreachable("no config is cached for operation %q (%s)", m.Operation, strings.Join(scope, ", "))
		}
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

	if b := cfg.Settings.Prompt; b != nil && cfg.Prompt == nil { // P8: a binding bobr could not serve is not_found, as the gateway answers
		return nil, &sdkError{Code: "not_found", Message: fmt.Sprintf("the gateway is down and operation %q binds prompt %s, which bobr could not serve when the config was cached",
			m.Operation, core.PromptKey(*b))}
	}
	messages := m.Messages
	if cfg.Prompt != nil { // P8: render the bound prompt as the fill step does; nothing is sent when it fails
		var perr *sdkError
		if messages, perr = boundMessages(*cfg.Prompt, m.Variables, m.Messages); perr != nil {
			return nil, perr
		}
	}
	body := map[string]any{"model": cmp(rv.VendorModel, cfg.ModelName), "messages": messages}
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
	if cfg.Prompt != nil {
		row["prompt_name"], row["prompt_version"] = cfg.Prompt.Name, cfg.Prompt.Version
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
	res["cost_usd"], res["fell_back"], res["budget"] = cost, false, nil // no header from bobr, so no budget mark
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

// ocrDocument is the document of an ocr message, in bobr's JSON.
type ocrDocument struct {
	Type         string `json:"type"`
	DocumentURL  string `json:"document_url"`
	ImageURL     string `json:"image_url"`
	DocumentName string `json:"document_name"`
}

// typeCall is R18: an evaluate or ocr message sent once to its route through the gateway, with R2's headers.
// It never falls back: with the gateway down (R5) it is gateway_unreachable, and it resolves nothing and
// queues no row.
func (c *refClient) typeCall(m msg) (map[string]any, *sdkError) {
	path, body := "/v1/evaluations", map[string]any{"items": m.Items, "questions": m.Questions}
	if m.Op == "ocr" {
		path, body = "/v1/ocr", map[string]any{}
		doc := map[string]any{}
		if d := m.Document; d != nil {
			doc["type"] = d.Type
			if d.DocumentURL != "" {
				doc["document_url"] = d.DocumentURL
			}
			if d.ImageURL != "" {
				doc["image_url"] = d.ImageURL
			}
			if d.DocumentName != "" {
				doc["document_name"] = d.DocumentName
			}
		}
		body["document"] = doc
		if len(m.Pages) > 0 {
			body["pages"] = m.Pages
		}
		if m.IncludeImageBase64 {
			body["include_image_base64"] = true
		}
	} else {
		if m.Context != "" {
			body["context"] = m.Context
		}
		if m.AllowAbstain {
			body["allow_abstain"] = true
		}
		if len(m.Extra) > 0 && string(m.Extra) != "null" {
			body["extra"] = m.Extra
		}
	}
	if m.Model != "" {
		body["model"] = m.Model
	}
	req, err := c.newRequest("POST", path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set(core.HeaderOperation, m.Operation)
	for h, v := range map[string]string{
		core.HeaderTenant: m.Tenant, core.HeaderEntity: m.Entity, core.HeaderUnit: m.Unit, core.HeaderSession: m.Session,
		core.HeaderVariant: m.Variant, core.HeaderRun: m.Run, core.HeaderTraceParent: m.TraceParent,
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
		return nil, &sdkError{Code: "gateway_unreachable", Message: "bobr did not answer, and evaluation and OCR never fall back to a vendor"}
	}
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, readError(resp)
	}
	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || out == nil {
		return nil, &sdkError{Code: "bad_response", Message: "bobr's answer is not a JSON object", Status: 200, CallID: resp.Header.Get(core.HeaderCallID)}
	}
	res := result(resp.Header)
	for _, k := range []string{"text", "finish_reason", "usage", "trace_id", "payer", "privacy", "cache", "budget"} {
		delete(res, k)
	}
	if cost, err := strconv.ParseFloat(resp.Header.Get(core.HeaderCost), 64); err == nil {
		res["cost_usd"] = cost
	}
	if m.Op == "ocr" {
		// An answer without a pages array is not an OCR answer: bad_response, as the three SDKs read it. A missing
		// array is absent, never an empty one.
		list, ok := out["pages"].([]any)
		if !ok {
			return nil, &sdkError{Code: "bad_response", Message: "bobr's OCR answer has no pages array", Status: 200, CallID: resp.Header.Get(core.HeaderCallID)}
		}
		pages := []any{}
		for _, p := range list {
			p, ok := p.(map[string]any)
			if !ok {
				continue // as the TypeScript SDK reads it: an entry that is not an object is skipped
			}
			index, _ := p["index"].(float64)
			markdown, _ := p["markdown"].(string)
			pages = append(pages, map[string]any{"index": index, "markdown": markdown})
		}
		info, _ := out["usage_info"].(map[string]any)
		processed, _ := info["pages_processed"].(float64)
		res["pages"], res["pages_processed"] = pages, processed
		return res, nil
	}
	verdicts := []any{} // each verdict and answer that is an object, as the TypeScript SDK reads them
	list, _ := out["verdicts"].([]any)
	for _, v := range list {
		v, ok := v.(map[string]any)
		if !ok {
			continue
		}
		answers := []any{}
		all, _ := v["answers"].([]any)
		for _, a := range all {
			if a, ok := a.(map[string]any); ok {
				if a["abstained"] == nil { // bobr leaves it out when false
					a["abstained"] = false
				}
				answers = append(answers, a)
			}
		}
		v["answers"] = answers
		verdicts = append(verdicts, v)
	}
	usage, _ := out["usage"].(map[string]any)
	units, _ := usage["units"].(float64)
	unitKind, _ := usage["unit_kind"].(string)
	counted, _ := usage["units_counted"].(bool)
	id, _ := out["id"].(string)
	res["id"], res["verdicts"] = id, verdicts
	res["usage"] = map[string]any{"units": units, "unit_kind": unitKind, "units_counted": counted}
	return res, nil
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

// score is R20: one score on a call posted to POST /v1/scores, with only the fields that are set, sent
// once (R13). It answers the first score of bobr's answer as bobr sent it.
func (c *refClient) score(m msg) (json.RawMessage, *sdkError) {
	s := map[string]any{"name": m.Name}
	for k, v := range map[string]string{"call_id": m.CallID, "trace_id": m.TraceID, "span_id": m.SpanID, "session_id": m.SessionID,
		"choice": m.Choice, "comment": m.Comment, "external_id": m.ExternalID} {
		if v != "" {
			s[k] = v
		}
	}
	if m.TraceID == "" && m.SessionID == "" {
		s["call_id"] = m.CallID // a call id given as a string is always sent, "" included
	}
	if m.Value != nil {
		s["value"] = *m.Value
	}
	req, err := c.newRequest("POST", "/v1/scores", map[string]any{"scores": []map[string]any{s}})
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
		Scores []json.RawMessage `json:"scores"`
	}
	if e := json.NewDecoder(resp.Body).Decode(&out); e != nil || len(out.Scores) == 0 {
		return nil, &sdkError{Code: "bad_response", Message: "the scores answer holds no score", Status: 200}
	}
	return out.Scores[0], nil
}

// deleteScore is R20's withdrawal: DELETE /v1/scores?external_id= when externalID is set, else DELETE
// /v1/scores/<id>, sent once (R13). Only a 204 is success.
func (c *refClient) deleteScore(id, externalID string) *sdkError {
	path := "/v1/scores/" + url.PathEscape(id)
	if externalID != "" {
		path = "/v1/scores?" + url.Values{"external_id": {externalID}}.Encode()
	}
	req, err := c.newRequest("DELETE", path, nil)
	if err != nil {
		return err
	}
	resp, _, err := c.do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		return readError(resp)
	}
	return nil
}

// trace is R21 as an app plays it with an OpenTelemetry SDK and its OTLP exporter: a root span of type agent with
// the trace's fields, a child span per tool step, and each call step sent with the root as its traceparent and the
// trace's session when it sets none. Then one OTLP JSON export of the spans goes to <url>/otlp/v1/traces with the
// key; anything but a 200 is the driver's error. A sensitive trace writes bobr.sensitive and no input or output.
func (c *refClient) trace(m msg) (map[string]any, *sdkError) {
	traceID, rootID := randomHex(16), randomHex(8)
	start := time.Now()
	attrs := func(typ string, kv ...any) []any {
		out := []any{otlpAttr("bobr.span.type", typ)}
		if m.Sensitive {
			out = append(out, otlpAttr("bobr.sensitive", true))
		}
		for i := 0; i < len(kv); i += 2 {
			key := kv[i].(string)
			text := key == "bobr.input" || key == "bobr.output" || strings.HasPrefix(key, "gen_ai.tool.call.")
			if kv[i+1] != nil && kv[i+1] != "" && !(text && m.Sensitive) {
				out = append(out, otlpAttr(key, kv[i+1]))
			}
		}
		return out
	}
	var spans, steps []any
	for _, s := range m.Steps {
		switch s.Op {
		case "tool":
			at := time.Now()
			spans = append(spans, otlpSpan(traceID, randomHex(8), rootID, "execute_tool "+s.Name, at, time.Now(),
				attrs("tool", "gen_ai.operation.name", "execute_tool", "gen_ai.tool.name", s.Name,
					"gen_ai.tool.call.arguments", s.Args, "gen_ai.tool.call.result", s.Result)))
			steps = append(steps, map[string]any{"ok": true, "result": s.Result})
		case "call":
			s.TraceParent, s.TraceState = "00-"+traceID+"-"+rootID+"-01", ""
			s.Session = cmp(s.Session, m.Session)
			res, _, err := c.call(s, false)
			if err != nil {
				return nil, err
			}
			res["ok"] = true
			steps = append(steps, res)
		default:
			return nil, &sdkError{Code: "driver", Message: "a trace step is a tool or a call, not " + strconv.Quote(s.Op)}
		}
	}
	root := otlpSpan(traceID, rootID, "", m.Name, start, time.Now(), attrs("agent", "bobr.trace.name", m.Name,
		"bobr.session", m.Session, "bobr.user", m.User, "bobr.input", m.Input, "bobr.output", m.Output))
	export := map[string]any{"resourceSpans": []any{map[string]any{
		"resource":   map[string]any{"attributes": []any{otlpAttr("service.name", "bobr-refdriver")}},
		"scopeSpans": []any{map[string]any{"scope": map[string]any{"name": "bobr"}, "spans": append([]any{root}, spans...)}},
	}}}
	req, err := c.newRequest("POST", "/otlp/v1/traces", export)
	if err != nil {
		return nil, err
	}
	resp, _, err := c.do(req)
	if err != nil {
		return nil, err
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, &sdkError{Code: "driver", Message: fmt.Sprintf("POST /otlp/v1/traces answered %d: %s", resp.StatusCode, b)}
	}
	return map[string]any{"trace_id": traceID, "span_id": rootID, "steps": steps}, nil
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// otlpSpan is one INTERNAL span in OTLP JSON.
func otlpSpan(traceID, spanID, parentID, name string, start, end time.Time, attrs []any) map[string]any {
	return map[string]any{"traceId": traceID, "spanId": spanID, "parentSpanId": parentID, "name": name, "kind": 1,
		"startTimeUnixNano": strconv.FormatInt(start.UnixNano(), 10), "endTimeUnixNano": strconv.FormatInt(end.UnixNano(), 10),
		"attributes": attrs}
}

// otlpAttr is one attribute in OTLP JSON: a bool as a bool, a string as it is, any other value as its compact JSON
// (R21), a string cut at 1 MiB on a UTF-8 boundary.
func otlpAttr(key string, v any) map[string]any {
	if b, ok := v.(bool); ok {
		return map[string]any{"key": key, "value": map[string]any{"boolValue": b}}
	}
	s, ok := v.(string)
	if !ok {
		j, _ := json.Marshal(v)
		s = string(j)
	}
	if len(s) > 1<<20 {
		n := 1 << 20
		for n > 0 && !utf8.RuneStart(s[n]) {
			n--
		}
		s = s[:n]
	}
	return map[string]any{"key": key, "value": map[string]any{"stringValue": s}}
}

// The prompt rules P1 to P8.

// refPrompt is a prompt as bobr serves it (a ResolvedPrompt), or a fallback.
type refPrompt struct {
	Name      string          `json:"name"`
	Version   int64           `json:"version"`
	Label     string          `json:"label"`
	Type      string          `json:"type"` // text | chat
	Text      string          `json:"text"`
	Messages  []promptMessage `json:"messages"`
	Variables []promptVar     `json:"variables"`
	Hash      string          `json:"hash"`
}

// promptMessage is a message of a chat prompt, or a placeholder for the caller's messages.
type promptMessage struct {
	Role        string `json:"role,omitempty"`
	Content     string `json:"content,omitempty"`
	Placeholder string `json:"placeholder,omitempty"`
}

type promptVar struct {
	Name     string `json:"name"`
	Required *bool  `json:"required,omitempty"` // absent means true
	Default  string `json:"default,omitempty"`
}

// promptCache is P2's memory cache and P4's disk copy. A background refresh holds wg while it runs.
type promptCache struct {
	ttl     time.Duration
	timeout time.Duration // R6's, which bounds a refresh as a whole (P2)
	dir     string        // "" for none

	mu         sync.Mutex
	entries    map[string]promptEntry
	refreshing map[string]bool
	wg         sync.WaitGroup
}

// promptEntry is one cached prompt, in memory and as P4's file.
type promptEntry struct {
	Key     string          `json:"key"`
	ETag    string          `json:"etag"`
	At      time.Time       `json:"fetched_at"`
	Prompt  json.RawMessage `json:"prompt"` // as bobr sent it
	decoded refPrompt
}

// newPromptCache builds the cache and loads every valid file of the folder (P4).
func newPromptCache(m msg) *promptCache {
	pc := &promptCache{ttl: time.Minute, timeout: time.Duration(m.TimeoutMS) * time.Millisecond, dir: m.PromptCacheDir,
		entries: map[string]promptEntry{}, refreshing: map[string]bool{}}
	if m.PromptTTLMS != nil {
		pc.ttl = time.Duration(*m.PromptTTLMS) * time.Millisecond
	}
	if pc.dir == "" {
		return pc
	}
	files, _ := filepath.Glob(filepath.Join(pc.dir, "*.json"))
	for _, f := range files {
		info, err := os.Stat(f)
		if err != nil || !info.Mode().IsRegular() || runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
			continue // another local user could have planted it
		}
		b, err := os.ReadFile(f)
		var e promptEntry
		if err != nil || json.Unmarshal(b, &e) != nil || e.Key == "" || json.Unmarshal(e.Prompt, &e.decoded) != nil {
			continue
		}
		if e.At.After(time.Now()) {
			e.At = time.Time{} // written while the clock ran ahead: stale, or it would stay fresh until then
		}
		pc.entries[e.Key] = e
	}
	return pc
}

// store keeps a prompt from a 200 answer under key, and writes its file when there is a folder (P4).
func (pc *promptCache) store(key, etag string, raw json.RawMessage, p refPrompt) {
	e := promptEntry{Key: key, ETag: etag, At: time.Now().UTC(), Prompt: raw, decoded: p}
	pc.mu.Lock()
	pc.entries[key] = e
	pc.mu.Unlock()
	if pc.dir == "" {
		return
	}
	if os.MkdirAll(pc.dir, 0o700) != nil {
		return
	}
	b, _ := json.Marshal(e)
	sum := sha256.Sum256([]byte(key))
	replaceFile(filepath.Join(pc.dir, hex.EncodeToString(sum[:])+".json"), b)
}

// promptKey is P2's key: <name>@<label>, or <name>@v<N> for a version.
func promptKey(name, label string, version int64) string {
	if version > 0 {
		return name + "@v" + strconv.FormatInt(version, 10)
	}
	return name + "@" + label
}

// promptRequest is P1's request, with If-None-Match when etag is set.
func (c *refClient) promptRequest(name, label string, version int64, etag string) (*http.Request, *sdkError) {
	q := url.Values{"label": {label}}
	if version > 0 {
		q = url.Values{"version": {strconv.FormatInt(version, 10)}}
	}
	req, err := c.newRequest("GET", "/v1/prompts/"+url.PathEscape(name)+"?"+q.Encode(), nil)
	if err == nil && etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	return req, err
}

// getPrompt is P1, P2 and P5. It reports whether the prompt is the fallback.
func (c *refClient) getPrompt(name, label string, version int64, fallback json.RawMessage) (refPrompt, bool, *sdkError) {
	if label != "" && version != 0 {
		return refPrompt{}, false, &sdkError{Code: "invalid", Message: "set label or version, not both"}
	}
	if label == "" && version == 0 {
		label = "production"
	}
	key, pc := promptKey(name, label, version), c.prompts
	pc.mu.Lock()
	e, ok := pc.entries[key]
	if ok && time.Since(e.At) >= pc.ttl && !pc.refreshing[key] {
		pc.refreshing[key] = true
		pc.wg.Add(1)
		go c.refreshPrompt(key, name, label, version, e.ETag)
	}
	pc.mu.Unlock()
	if ok { // fresh, or stale and being refreshed: either way at once
		return e.decoded, false, nil
	}

	req, err := c.promptRequest(name, label, version, "")
	if err != nil {
		return refPrompt{}, false, err
	}
	resp, down, err := c.do(req)
	if down { // P5, with nothing cached
		if resp != nil {
			resp.Body.Close()
		}
		if len(fallback) == 0 || string(fallback) == "null" {
			return refPrompt{}, false, &sdkError{Code: "gateway_unreachable", Message: "bobr is down and no copy of prompt " + key + " is cached"}
		}
		p, err := fallbackPrompt(name, label, fallback)
		return p, err == nil, err
	}
	if err != nil {
		return refPrompt{}, false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return refPrompt{}, false, readError(resp)
	}
	b, _ := io.ReadAll(resp.Body)
	var p refPrompt
	if err := json.Unmarshal(b, &p); err != nil {
		return refPrompt{}, false, &sdkError{Code: "bad_response", Message: "the answer is not a prompt: " + err.Error(), Status: 200}
	}
	pc.store(key, resp.Header.Get("ETag"), b, p)
	return p, false, nil
}

// refreshPrompt is P2's background refresh: a 304 restarts the copy's time-to-live, a 200 replaces it, and
// anything else is ignored. The timeout bounds it as a whole, body included, so flush never waits forever.
func (c *refClient) refreshPrompt(key, name, label string, version int64, etag string) {
	pc := c.prompts
	defer func() {
		pc.mu.Lock()
		delete(pc.refreshing, key)
		pc.mu.Unlock()
		pc.wg.Done()
	}()
	req, err := c.promptRequest(name, label, version, etag)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(req.Context(), pc.timeout)
	defer cancel()
	resp, _, err := c.do(req.WithContext(ctx))
	if err != nil {
		return
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNotModified:
		pc.mu.Lock()
		if e, ok := pc.entries[key]; ok {
			e.At = time.Now().UTC()
			pc.entries[key] = e
		}
		pc.mu.Unlock()
	case http.StatusOK:
		b, err := io.ReadAll(resp.Body)
		var p refPrompt
		if err == nil && json.Unmarshal(b, &p) == nil {
			pc.store(key, resp.Header.Get("ETag"), b, p)
		}
	}
}

// preload is P3: every prompt at label in one request, each stored under <name>@<label>.
func (c *refClient) preload(label string) (int, *sdkError) {
	if label == "" {
		label = "production"
	}
	req, err := c.newRequest("GET", "/v1/prompts?"+url.Values{"label": {label}}.Encode(), nil)
	if err != nil {
		return 0, err
	}
	resp, _, err := c.do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, readError(resp)
	}
	var out struct {
		Prompts []json.RawMessage `json:"prompts"`
	}
	b, _ := io.ReadAll(resp.Body)
	if err := json.Unmarshal(b, &out); err != nil {
		return 0, &sdkError{Code: "bad_response", Message: "the answer is not a prompt list: " + err.Error(), Status: 200}
	}
	decoded := make([]refPrompt, len(out.Prompts)) // all of them first: a failure stores nothing
	for i, raw := range out.Prompts {
		if err := json.Unmarshal(raw, &decoded[i]); err != nil {
			return 0, &sdkError{Code: "bad_response", Message: "the answer is not a prompt list: " + err.Error(), Status: 200}
		}
	}
	for i, p := range decoded {
		// The ETag GET /v1/prompts/{name} sends for the prompt alone (P3).
		sum := sha256.Sum256(fmt.Appendf(nil, "%d %s", p.Version, p.Hash))
		c.prompts.store(promptKey(p.Name, label, 0), `"`+hex.EncodeToString(sum[:])[:16]+`"`, out.Prompts[i], p)
	}
	return len(decoded), nil
}

// fallbackPrompt is P5's fallback: a text, or messages [{role, content}], with every variable it uses required.
func fallbackPrompt(name, label string, fallback json.RawMessage) (refPrompt, *sdkError) {
	p := refPrompt{Name: name, Label: label, Type: "text"}
	var templates []string
	if json.Unmarshal(fallback, &p.Text) == nil {
		templates = []string{p.Text}
	} else {
		var msgs []chatMessage
		if err := json.Unmarshal(fallback, &msgs); err != nil {
			return refPrompt{}, &sdkError{Code: "driver", Message: "fallback is not a text or [{role, content}]"}
		}
		p.Type = "chat"
		for _, m := range msgs {
			p.Messages = append(p.Messages, promptMessage{Role: m.Role, Content: m.Content})
			templates = append(templates, m.Content)
		}
	}
	for _, v := range templateVariables(templates...) {
		p.Variables = append(p.Variables, promptVar{Name: v})
	}
	return p, nil
}

// promptAnswer is prompt_get's answer.
func promptAnswer(p refPrompt, isFallback bool) map[string]any {
	msgs, vars := p.Messages, p.Variables
	if msgs == nil {
		msgs = []promptMessage{}
	}
	if vars == nil {
		vars = []promptVar{}
	}
	return map[string]any{"ok": true, "name": p.Name, "version": p.Version, "label": p.Label, "type": p.Type,
		"text": p.Text, "messages": msgs, "variables": vars, "hash": p.Hash, "is_fallback": isFallback}
}

// renderOp is prompt_render: the prompt given, or the one name and label or version name, rendered by P6.
func (c *refClient) renderOp(m msg) any {
	var p refPrompt
	if len(m.Prompt) > 0 && string(m.Prompt) != "null" {
		if err := json.Unmarshal(m.Prompt, &p); err != nil {
			return fail(&sdkError{Code: "driver", Message: "prompt is not a prompt: " + err.Error()})
		}
	} else {
		var err *sdkError
		if p, _, err = c.getPrompt(m.Name, m.Label, m.Version, nil); err != nil {
			return fail(err)
		}
	}
	fill, err := p.filler(m.Variables)
	if err != nil {
		return fail(err)
	}
	if p.Type == "text" {
		return map[string]any{"ok": true, "type": "text", "text": fill(p.Text)}
	}
	msgs := []chatMessage{}
	for _, pm := range p.Messages {
		if pm.Placeholder == "" { // P6: placeholders are left out
			msgs = append(msgs, chatMessage{Role: pm.Role, Content: fill(pm.Content)})
		}
	}
	return map[string]any{"ok": true, "type": "chat", "messages": msgs}
}

// filler is P6: it checks the values and returns the function that fills one template of p with them.
func (p refPrompt) filler(values map[string]any) (func(string) string, *sdkError) {
	if p.Type != "text" && p.Type != "chat" {
		return nil, &sdkError{Code: "invalid", Message: fmt.Sprintf("prompt %s has unknown type %q", p.Name, p.Type)}
	}
	vals := map[string]string{}
	var bad []string
	for k, v := range values {
		switch x := v.(type) {
		case string:
			vals[k] = x
		case bool:
			vals[k] = strconv.FormatBool(x)
		case float64:
			if x == 0 {
				x = 0 // -0 is written 0
			}
			b, _ := json.Marshal(x) // as JSON writes a number
			vals[k] = string(b)
		default:
			bad = append(bad, k)
		}
	}
	if len(bad) > 0 {
		slices.Sort(bad)
		return nil, &sdkError{Code: "invalid", Message: "variables " + strings.Join(bad, ", ") + " must be strings, numbers or booleans"}
	}

	defaults, listed := map[string]string{}, map[string]bool{}
	var missing []string
	for _, v := range p.Variables {
		defaults[v.Name], listed[v.Name] = v.Default, true
		if _, given := vals[v.Name]; !given && v.Default == "" && (v.Required == nil || *v.Required) {
			missing = append(missing, v.Name)
		}
	}
	templates := []string{p.Text}
	for _, m := range p.Messages {
		templates = append(templates, m.Content)
	}
	for _, name := range templateVariables(templates...) {
		if _, given := vals[name]; !given && !listed[name] {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return nil, &sdkError{Code: "invalid", Message: "missing variables: " + strings.Join(missing, ", ")}
	}
	return func(s string) string {
		var b strings.Builder
		for i := 0; i < len(s); {
			if name, end, ok := variableAt(s, i); ok {
				if v, given := vals[name]; given {
					b.WriteString(v)
				} else {
					b.WriteString(defaults[name])
				}
				i = end
				continue
			}
			b.WriteByte(s[i])
			i++
		}
		return b.String()
	}, nil
}

// variableAt reads a variable at s[i:]: "{{", spaces, a name of A-Z, a-z, 0-9 and _, spaces, "}}". end is the
// index after it. Anything else, an include "{{> ...}}" included, is not one: its "{" is plain text.
func variableAt(s string, i int) (name string, end int, ok bool) {
	if !strings.HasPrefix(s[i:], "{{") {
		return "", 0, false
	}
	j := i + 2
	for j < len(s) && s[j] == ' ' {
		j++
	}
	start := j
	for j < len(s) && (s[j] >= 'a' && s[j] <= 'z' || s[j] >= 'A' && s[j] <= 'Z' || s[j] >= '0' && s[j] <= '9' || s[j] == '_') {
		j++
	}
	name = s[start:j]
	for j < len(s) && s[j] == ' ' {
		j++
	}
	if name == "" || !strings.HasPrefix(s[j:], "}}") {
		return "", 0, false
	}
	return name, j + 2, true
}

// templateVariables is the names of the variables the templates use, in order of first use, each once.
func templateVariables(templates ...string) []string {
	var names []string
	for _, s := range templates {
		for i := 0; i < len(s); {
			name, end, ok := variableAt(s, i)
			if !ok {
				i++
				continue
			}
			if !slices.Contains(names, name) {
				names = append(names, name)
			}
			i = end
		}
	}
	return names
}

// boundMessages is P8: the messages a direct call sends for a bound prompt, built as the fill step builds them.
func boundMessages(p refPrompt, values map[string]any, caller []chatMessage) ([]chatMessage, *sdkError) {
	fill, err := p.filler(values)
	if err != nil {
		return nil, err
	}
	if p.Type == "text" {
		return append([]chatMessage{{Role: "system", Content: fill(p.Text)}}, caller...), nil
	}
	lead := 0 // the caller's leading system messages follow the prompt's, as the gateway moves them into its system part
	for lead < len(caller) && (caller[lead].Role == "system" || caller[lead].Role == "developer") {
		lead++
	}
	leading, caller := caller[:lead], caller[lead:]
	var system, rest []chatMessage
	placed := false
	for _, m := range p.Messages {
		switch {
		case m.Placeholder == "messages":
			rest, placed = append(rest, caller...), true
		case m.Placeholder != "": // dropped
		case m.Role == "system":
			system = append(system, chatMessage{Role: "system", Content: fill(m.Content)})
		default:
			rest = append(rest, chatMessage{Role: m.Role, Content: fill(m.Content)})
		}
	}
	if !placed {
		rest = append(rest, caller...)
	}
	return slices.Concat(system, leading, rest), nil
}

// TestRefPromptRefreshEnds proves the timeout bounds a background refresh as a whole (P2): a bobr that sends
// the headers of a 200 and then stalls the body never keeps flush waiting past it.
func TestRefPromptRefreshEnds(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"h1"`)
		if r.Header.Get("If-None-Match") == "" {
			_, _ = io.WriteString(w, `{"name": "a/b", "version": 1, "label": "production", "type": "text", "text": "Hi.", "hash": "h1"}`)
			return
		}
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		select { // the body never comes
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(release) // before srv.Close, which waits for the handler

	d := newRefDriver(t)
	config := map[string]any{"op": "config", "url": srv.URL, "key": "k", "timeout_ms": 200, "resolve_ttl_ms": 300000, "prompt_ttl_ms": 0}
	if ans, err := d.Send(config); err != nil || ans["ok"] != true {
		t.Fatalf("config = %v, %v", ans, err)
	}
	for range 2 { // the first get stores the prompt, the second finds it stale and starts the refresh
		if ans, err := d.Send(map[string]any{"op": "prompt_get", "name": "a/b"}); err != nil || ans["version"] != 1.0 {
			t.Fatalf("prompt_get = %v, %v", ans, err)
		}
	}
	done := make(chan map[string]any, 1)
	go func() {
		ans, _ := d.Send(map[string]any{"op": "flush"})
		done <- ans
	}()
	select {
	case ans := <-done:
		if ans["ok"] != true {
			t.Errorf("flush = %v", ans)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("flush still waits for a refresh whose body stalls, 5 s after a 200 ms timeout")
	}
}

// TestRefPromptFileFromTheFuture proves a cache file whose fetched_at is later than now loads as stale (P4):
// the first get returns its copy and refreshes it, though the time-to-live is a minute.
func TestRefPromptFileFromTheFuture(t *testing.T) {
	hits := make(chan string, 10)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits <- r.Header.Get("If-None-Match")
		w.WriteHeader(http.StatusNotModified)
	}))
	defer srv.Close()

	dir, key := t.TempDir(), "a/b@production"
	b, _ := json.Marshal(map[string]any{"key": key, "etag": `"h1"`, "fetched_at": time.Now().Add(24 * time.Hour).UTC(),
		"prompt": map[string]any{"name": "a/b", "version": 1, "label": "production", "type": "text", "text": "Hi.", "hash": "h1"}})
	sum := sha256.Sum256([]byte(key))
	if err := os.WriteFile(filepath.Join(dir, hex.EncodeToString(sum[:])+".json"), b, 0o600); err != nil {
		t.Fatal(err)
	}

	d := newRefDriver(t)
	config := map[string]any{"op": "config", "url": srv.URL, "key": "k", "timeout_ms": 2000, "resolve_ttl_ms": 300000, "prompt_cache_dir": dir}
	if ans, err := d.Send(config); err != nil || ans["ok"] != true {
		t.Fatalf("config = %v, %v", ans, err)
	}
	if ans, err := d.Send(map[string]any{"op": "prompt_get", "name": "a/b"}); err != nil || ans["version"] != 1.0 {
		t.Fatalf("prompt_get = %v, %v", ans, err)
	}
	if ans, err := d.Send(map[string]any{"op": "flush"}); err != nil || ans["ok"] != true {
		t.Fatalf("flush = %v, %v", ans, err)
	}
	if len(hits) != 1 {
		t.Fatalf("bobr got %d requests, want 1 refresh of the copy from the future", len(hits))
	}
	if got := <-hits; got != `"h1"` {
		t.Errorf("the refresh sent If-None-Match %q, want %q", got, `"h1"`)
	}
}

// The batch limits of R19: rows and JSON body bytes per add request, and results per page.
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

// batch sends one request to a job route (R19) and reads the JSON object bobr answered. A job has no fallback: a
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

// batchSubmit is R19's submit: create the job with no rows, add the rows in pages, start it, and with m.Wait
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

// batchWaitLimit bounds the reference driver's wait, so a job that never ends fails its case cleanly, as an SDK
// driver does at the runner's 30-second answer timeout, instead of hanging the test binary until go test's own.
const batchWaitLimit = 25 * time.Second

// batchWait is R19's wait: it reads the job after 1 second, then after each wait doubled up to 30 seconds, until
// the job is completed or canceled. A failed read is returned, never retried (R13). A job still running after
// c.waitLimit is the driver's own error.
func (c *refClient) batchWait(id string) (map[string]any, *sdkError) {
	deadline := time.Now().Add(c.waitLimit)
	for delay := time.Second; ; delay = min(2*delay, 30*time.Second) {
		time.Sleep(max(0, min(delay, time.Until(deadline))))
		job, err := c.batch("GET", jobPath(id, ""), nil, nil)
		if err != nil {
			return nil, err
		}
		if s, _ := job["state"].(string); s == "completed" || s == "canceled" {
			return job, nil
		}
		if !time.Now().Before(deadline) {
			return nil, &sdkError{Code: "driver", Message: fmt.Sprintf("the job did not end within %s", c.waitLimit)}
		}
	}
}

// TestRefBatchWaitEnds proves the reference driver's wait gives up on a job that never ends with its own error,
// after its limit, instead of polling until go test times out.
func TestRefBatchWaitEnds(t *testing.T) {
	reads := make(chan struct{}, 100)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reads <- struct{}{}
		w.Header().Set(core.HeaderCallID, "c1")
		_, _ = io.WriteString(w, `{"id": "j1", "state": "running"}`)
	}))
	defer srv.Close()
	c := newRefClient(msg{URL: srv.URL, Key: "k", TimeoutMS: 5000})
	c.waitLimit = 50 * time.Millisecond
	start := time.Now()
	job, err := c.batchWait("j1")
	if err == nil || err.Code != "driver" || err.Message != "the job did not end within 50ms" {
		t.Fatalf("batchWait = %v, %+v, want the driver's own error", job, err)
	}
	if took := time.Since(start); took > 5*time.Second || len(reads) != 1 {
		t.Fatalf("batchWait took %s and read the job %d times, want about 50ms and 1 read", took, len(reads))
	}
}

// batchResults is R19's results: every page, by next_cursor, in the order bobr sent them.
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

// TestRefDriverNoCachedConfigNamesTheScope pins R8 step 1's refusal: with only the stable config cached, a call
// that names a variant (or any other scope) is told which scope has no config, not that the operation has none.
func TestRefDriverNoCachedConfigNamesTheScope(t *testing.T) {
	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "gateway unavailable", http.StatusServiceUnavailable)
	}))
	defer down.Close()
	configPath := filepath.Join(t.TempDir(), "bobr-config.json")
	b, _ := json.Marshal(map[string]any{cacheKey("support.reply", "", "", "", "", ""): map[string]any{"at": time.Now(), "resolved": map[string]any{
		"model_name": "small-1", "model": map[string]any{"route": []any{map[string]any{"vendors": []any{map[string]any{"vendor": "v"}}}}},
		"vendors": map[string]any{"v": map[string]any{"adapter": "openai", "base_url": "http://127.0.0.1:9/v1"}},
	}}})
	if err := os.WriteFile(configPath, b, 0o600); err != nil {
		t.Fatal(err)
	}
	d := newRefDriver(t)
	config := map[string]any{"op": "config", "url": down.URL, "key": "k", "vendor_keys": map[string]any{"v": "sk-v"},
		"timeout_ms": 2000, "resolve_ttl_ms": 300000, "config_path": configPath}
	if ans, err := d.Send(config); err != nil || ans["ok"] != true {
		t.Fatalf("config = %v, %v", ans, err)
	}
	for _, c := range []struct {
		scope map[string]any
		want  string
	}{
		{map[string]any{"variant": "cand"}, `no config is cached for operation "support.reply" (variant "cand")`},
		{map[string]any{"tenant": "t1", "entity": "e1", "pick": "alt-1", "privacy": map[string]any{"zdr": true}},
			`no config is cached for operation "support.reply" (tenant "t1", entity "e1", pick "alt-1", privacy "zdr")`},
	} {
		call := map[string]any{"op": "call", "operation": "support.reply", "messages": []any{map[string]any{"role": "user", "content": "hi"}}}
		maps.Copy(call, c.scope)
		ans, err := d.Send(call)
		if err != nil {
			t.Fatal(err)
		}
		if e, _ := ans["error"].(map[string]any); e["code"] != "gateway_unreachable" || !strings.HasSuffix(fmt.Sprint(e["message"]), c.want) {
			t.Errorf("call with %v = %v, want gateway_unreachable ending %q", c.scope, ans, c.want)
		}
	}
}

// TestRefTypeCallAnswers pins the reference driver's evaluate and ocr answers (R18) to the fields of the driver
// table: none of the other call fields bobr's headers carry (trace_id, payer, privacy, cache, budget). In a malformed
// answer, a verdict, answer or page that is not an object is skipped, as the TypeScript SDK skips it.
func TestRefTypeCallAnswers(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for k, v := range map[string]string{
			core.HeaderCallID: "c1", core.HeaderVendor: "v", core.HeaderModel: "m", core.HeaderVariant: "default", core.HeaderCost: "0.5",
			core.HeaderTraceID: "t1", core.HeaderPayer: "operator", core.HeaderPrivacy: "zdr", core.HeaderCache: "miss",
			core.HeaderBudget: `name="b1", used=1.0, remaining=0.0, action=over`,
		} {
			w.Header().Set(k, v)
		}
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v1/ocr" {
			_, _ = io.WriteString(w, `{"pages": [{"index": 0, "markdown": "# Page 1"}, 7, null], "usage_info": {"pages_processed": 1}}`)
			return
		}
		_, _ = io.WriteString(w, `{"id": "c1", "verdicts": [{"item": "a", "answers": [{"question": "q", "kind": "boolean", "boolean": true}, "x"]}, 3],`+
			`"usage": {"units": 1, "unit_kind": "vendor_unit"}}`)
	}))
	defer srv.Close()
	d := newRefDriver(t)
	if ans, err := d.Send(map[string]any{"op": "config", "url": srv.URL, "key": "k", "timeout_ms": 2000, "resolve_ttl_ms": 300000}); err != nil || ans["ok"] != true {
		t.Fatalf("config = %v, %v", ans, err)
	}
	info := []string{"ok", "call_id", "vendor", "model", "variant", "cost_usd", "fell_back", "via"}
	for _, c := range []struct {
		msg        map[string]any
		keys       []string
		field, out string // one field of the answer, as JSON
	}{
		{map[string]any{"op": "evaluate", "operation": "lead.fit", "items": []any{}, "questions": []any{}},
			append([]string{"id", "verdicts", "usage"}, info...),
			"verdicts", `[{"answers":[{"abstained":false,"boolean":true,"kind":"boolean","question":"q"}],"item":"a"}]`},
		{map[string]any{"op": "ocr", "operation": "doc.read", "document": map[string]any{"type": "document_url", "document_url": "https://example.com/a.pdf"}},
			append([]string{"pages", "pages_processed"}, info...),
			"pages", `[{"index":0,"markdown":"# Page 1"}]`},
	} {
		ans, err := d.Send(c.msg)
		if err != nil {
			t.Fatal(err)
		}
		var keys []string
		for k := range ans {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		slices.Sort(c.keys)
		if !slices.Equal(keys, c.keys) {
			t.Errorf("%s answers the fields %v, want %v: %v", c.msg["op"], keys, c.keys, ans)
		}
		if b, _ := json.Marshal(ans[c.field]); string(b) != c.out {
			t.Errorf("%s: %s = %s, want %s", c.msg["op"], c.field, b, c.out)
		}
	}
}

// TestRefOcrNoPages pins that the reference driver reads a 200 OCR answer with no pages array (missing, null or
// another type) as bad_response with the call id, as the TypeScript, Python and C# SDKs do, never as no pages. An
// empty array is still an answer with no pages.
func TestRefOcrNoPages(t *testing.T) {
	answers := []string{`{"usage_info": {"pages_processed": 1}}`, `{"pages": null}`, `{"pages": {"0": {}}}`, `{"pages": []}`}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Document struct {
				Name string `json:"document_name"`
			} `json:"document"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		i, _ := strconv.Atoi(req.Document.Name) // the answer to send: the request names it, so no state is shared
		w.Header().Set(core.HeaderCallID, "c1")
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, answers[i])
	}))
	defer srv.Close()
	d := newRefDriver(t)
	if ans, err := d.Send(map[string]any{"op": "config", "url": srv.URL, "key": "k", "timeout_ms": 2000, "resolve_ttl_ms": 300000}); err != nil || ans["ok"] != true {
		t.Fatalf("config = %v, %v", ans, err)
	}
	for i, body := range answers {
		doc := map[string]any{"type": "document_url", "document_url": "https://example.com/a.pdf", "document_name": strconv.Itoa(i)}
		ans, err := d.Send(map[string]any{"op": "ocr", "operation": "doc.read", "document": doc})
		if err != nil {
			t.Fatal(err)
		}
		if body == `{"pages": []}` {
			if b, _ := json.Marshal(ans["pages"]); ans["ok"] != true || string(b) != "[]" {
				t.Errorf("answer %s = %v, want ok with no pages", body, ans)
			}
			continue
		}
		e, _ := ans["error"].(map[string]any)
		if ans["ok"] != false || e["code"] != "bad_response" || e["status"] != float64(200) || e["call_id"] != "c1" {
			t.Errorf("answer %s = %v, want bad_response with status 200 and call id c1", body, ans)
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

// TestRefParseBudget proves the reference driver reads what bobr writes (core.FormatBudgetHeader), and that a header
// that does not parse is nil, as R17 says. The SDKs' own tests check the same values.
func TestRefParseBudget(t *testing.T) {
	resets := time.Unix(1764547200, 0)
	for _, c := range []struct {
		mark core.BudgetMark
		want map[string]any
	}{
		{core.BudgetMark{Action: core.BudgetOver, Budget: "b1", Bucket: "tenant=t1", Used: 0.83, Remaining: 51.2, ResetsAt: &resets},
			map[string]any{"name": "b1", "bucket": "tenant=t1", "used": 0.83, "remaining": 51.2, "resets": int64(1764547200), "action": "over"}},
		{core.BudgetMark{Action: core.BudgetBlocked, Budget: `a "q" \ b, c`, Used: 1, Remaining: 0},
			map[string]any{"name": `a "q" \ b, c`, "bucket": "", "used": 1.0, "remaining": 0.0, "resets": nil, "action": "blocked"}},
		{core.BudgetMark{Action: "some new action", Budget: "b2", Used: 1.2344, Remaining: -3},
			map[string]any{"name": "b2", "bucket": "", "used": 1.234, "remaining": -3.0, "resets": nil, "action": "some new action"}},
	} {
		h := core.FormatBudgetHeader(&c.mark)
		if got := parseBudget(h); fmt.Sprint(got) != fmt.Sprint(c.want) {
			t.Errorf("parseBudget(%q) = %v, want %v", h, got, c.want)
		}
	}
	if got := parseBudget(`name="a \"b\" \\ c, d", used=0, remaining=-1.5, resets=-1, action="switched", later=?1, x=:aGk=:`); fmt.Sprint(got) !=
		fmt.Sprint(map[string]any{"name": `a "b" \ c, d`, "bucket": "", "used": 0.0, "remaining": -1.5, "resets": int64(-1), "action": "switched"}) {
		t.Errorf("escapes, a quoted action and unknown keys: %v", got)
	}
	if got := parseBudget("\tname=\"b1\" ,used=1,remaining=2,action=some-new:value/1"); got["action"] != "some-new:value/1" || got["name"] != "b1" {
		t.Errorf("spaces around members and a token action: %v", got)
	}
	// A key the driver does not know is skipped whatever follows it; the six it knows stay strict.
	for _, h := range []string{
		`name="b1", fresh, used=1, remaining=2, action=over`,               // a flag, with no =
		`name="b1", used=1, remaining=2, action=over, x=1;a=2, y;b="c, d"`, // parameters
		`name="b1", x=(1 "a, b" c);p, used=1, remaining=2, action=over`,    // a list in parentheses
	} {
		if got := parseBudget(h); fmt.Sprint(got) !=
			fmt.Sprint(map[string]any{"name": "b1", "bucket": "", "used": 1.0, "remaining": 2.0, "resets": nil, "action": "over"}) {
			t.Errorf("parseBudget(%q) = %v, want the mark with the unknown key skipped", h, got)
		}
	}
	for _, bad := range []string{
		"", " ", "garbage", `name="b1"`,
		`used=1, remaining=2, action=over`, `name="", used=1, remaining=2, action=over`,
		`name="b1", used=1, remaining=2`, `name="b1", used=1, remaining=2, action=""`,
		`name=b1, used=1, remaining=2, action=over`, `name="b1", bucket=t1, used=1, remaining=2, action=over`,
		`name="b1", used="1", remaining=2, action=over`, `name="b1", used=1, remaining=lots, action=over`,
		`name="b1", used=1e3, remaining=2, action=over`, `name="b1", used=.5, remaining=2, action=over`,
		`name="b1", used=1, remaining=2, resets=1.5, action=over`, `name="b1", used=1, remaining=2, resets=1234567890123456, action=over`,
		`name="b1", used=1, remaining=2, action=1over`, `name="b1, used=1, remaining=2, action=over`,
		`name="b\1", used=1, remaining=2, action=over`, `name="b1"x, used=1, remaining=2, action=over`,
		"name=\"bé1\", used=1, remaining=2, action=over", `name="b1", used=1, remaining=2, action=over,`,
		`Name="b1", used=1, remaining=2, action=over`, `name = "b1", used=1, remaining=2, action=over`,
		`name="b1", used=1` + strings.Repeat("0", 400) + `, remaining=2, action=over`,
		`name="b1", used=1, remaining=2, action`, `name="b1";p=1, used=1, remaining=2, action=over`,
		`name="b1", used=1;p, remaining=2, action=over`, `name="b1", X=1, used=1, remaining=2, action=over`,
	} {
		if got := parseBudget(bad); got != nil {
			t.Errorf("parseBudget(%q) = %v, want nil", bad, got)
		}
	}
}
