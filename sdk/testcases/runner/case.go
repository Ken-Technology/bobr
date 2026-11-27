// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package runner

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
)

// CasesDir is the path of the case files from this package's folder.
const CasesDir = "../cases"

// PromptsDir is the path of the prompt case files and the render vectors from this package's folder.
const PromptsDir = "../prompts"

// Case is one shared SDK test case: one JSON file of sdk/testcases/cases.
type Case struct {
	Name        string            `json:"name"`
	Description string            `json:"description"`
	Needs       []string          `json:"needs,omitempty"`       // "batch", "tracing": the driver must list each in features
	Key         string            `json:"key,omitempty"`         // "" means the project's admin key
	VendorKeys  map[string]string `json:"vendor_keys"`           // nil (absent or null) means {"fake-a": "sk-fake-a"}; {} means none. No omitempty: Run re-encodes the case, and omitempty would turn {} into absent
	ConfigPath  string            `json:"config_path,omitempty"` // sent in the config message when set
	Steps       []Step            `json:"steps"`

	PromptTTLMS    *int   `json:"prompt_ttl_ms,omitempty"`    // sent in the config message when set; 0 is sent too
	PromptCacheDir string `json:"prompt_cache_dir,omitempty"` // sent in the config message when set
	Feature        string `json:"-"`                          // the feature the driver must list in its config answer; "" for none
}

// Step is one step of a case. Exactly one kind is set; Expect and Save go only beside SDK.
type Step struct {
	SDK           map[string]any    `json:"sdk,omitempty"`
	Expect        any               `json:"expect,omitempty"`
	Save          map[string]string `json:"save,omitempty"`    // name -> a top-level string field of the answer, for {{name}}
	Gateway       string            `json:"gateway,omitempty"` // "stop" | "start" | "unavailable"
	SDKRestart    bool              `json:"sdk_restart,omitempty"`
	SDKKey        string            `json:"sdk_key,omitempty"` // a new key of this role; the driver restarts with it
	VendorScript  []ReplySpec       `json:"vendor_script,omitempty"`
	ExpectVendor  *VendorExpect     `json:"expect_vendor,omitempty"`
	ExpectGateway *GatewayExpect    `json:"expect_gateway,omitempty"`
	ExpectLedger  *LedgerExpect     `json:"expect_ledger,omitempty"`
	Admin         *AdminStep        `json:"admin,omitempty"`
	ExpectScores  *ScoresExpect     `json:"expect_scores,omitempty"`
	ExpectTrace   *TraceExpect      `json:"expect_trace,omitempty"`
	ExpectOTLP    *OTLPExpect       `json:"expect_otlp,omitempty"`
	// WaitBudgetState waits until bobr's budget state holds a refresh that began after the step did, so a
	// later call under a hard budget is not refused because the state is unavailable on a slow host.
	WaitBudgetState bool `json:"wait_budget_state,omitempty"`
}

// AdminStep is one request the runner sends to bobr itself with the project's admin key and X-Bobr-Reason,
// to write what a case needs (a prompt, a label, a binding). Status 0 means any 2xx.
type AdminStep struct {
	Method string `json:"method"`
	Path   string `json:"path"` // escaped, as sent: /admin/v1/objects/prompt/support%2Freply-system
	Body   any    `json:"body,omitempty"`
	Status int    `json:"status,omitempty"`
}

// ReplySpec is one reply queued on the fake vendor fake-a.
type ReplySpec struct {
	Status     int    `json:"status,omitempty"`
	RetryAfter string `json:"retry_after,omitempty"`
	Body       string `json:"body,omitempty"`
	Text       string `json:"text,omitempty"`
	DelayMS    int    `json:"delay_ms,omitempty"`
}

// VendorExpect is what fake-a must have received.
type VendorExpect struct {
	Count      int               `json:"count"`
	LastHeader map[string]string `json:"last_header,omitempty"`
	LastBody   any               `json:"last_body,omitempty"`
}

// GatewayExpect is what the gateway must have received on one route.
type GatewayExpect struct {
	Route      string            `json:"route"` // "METHOD /path"
	Count      int               `json:"count"`
	LastHeader map[string]string `json:"last_header,omitempty"`
	LastQuery  map[string]string `json:"last_query,omitempty"`
	LastStatus int               `json:"last_status,omitempty"` // the status the gateway answered the last one; 0 means not checked
}

// LedgerExpect is what project demo's ledger must hold.
type LedgerExpect struct {
	Count int   `json:"count"`
	Rows  []any `json:"rows,omitempty"` // newest first
}

// ScoresExpect is what one call of project demo must hold in scores, read with GET /admin/v1/calls/{id}/scores,
// or with TraceID what one trace holds, read with GET /admin/v1/traces/{trace_id}/scores.
type ScoresExpect struct {
	CallID  string           `json:"call_id"`
	TraceID string           `json:"trace_id,omitempty"`
	Count   int              `json:"count"`
	Scores  []map[string]any `json:"scores,omitempty"` // oldest first
}

// TraceExpect is what bobr must store of one trace, read with GET /admin/v1/traces/{trace_id}: exactly Spans spans,
// and for each pattern of Match a span it matches.
type TraceExpect struct {
	TraceID string           `json:"trace_id"`
	Spans   int              `json:"spans"`
	Match   []map[string]any `json:"match,omitempty"`
}

// OTLPExpect is what the app's OTLP exporter must have sent of one trace through the gateway: exactly Spans spans,
// for each pattern of Match a span it matches ({"span_id", "parent_span_id", "name", "attributes": {key: string}}),
// and no span holding an attribute Absent names.
type OTLPExpect struct {
	TraceID string           `json:"trace_id"`
	Spans   int              `json:"spans"`
	Absent  []string         `json:"absent,omitempty"`
	Match   []map[string]any `json:"match,omitempty"`
}

// Kind returns the step's kind, the name of its one key ("sdk", "gateway", ...), and how many kinds it sets.
func (s Step) Kind() (kind string, n int) {
	for _, k := range []struct {
		name string
		set  bool
	}{
		{"sdk", s.SDK != nil}, {"gateway", s.Gateway != ""}, {"sdk_restart", s.SDKRestart}, {"sdk_key", s.SDKKey != ""},
		{"vendor_script", s.VendorScript != nil}, {"expect_vendor", s.ExpectVendor != nil},
		{"expect_gateway", s.ExpectGateway != nil}, {"expect_ledger", s.ExpectLedger != nil},
		{"admin", s.Admin != nil}, {"expect_scores", s.ExpectScores != nil},
		{"expect_trace", s.ExpectTrace != nil}, {"expect_otlp", s.ExpectOTLP != nil},
		{"wait_budget_state", s.WaitBudgetState},
	} {
		if k.set {
			kind, n = k.name, n+1
		}
	}
	return kind, n
}

var caseName = regexp.MustCompile(`^[a-z0-9_]+$`)

// Load reads every *.json file of dir in name order. A file with an unknown field, a duplicate case
// name, or a step that is not exactly one kind is an error that names the file.
func Load(dir string) ([]Case, error) {
	files, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return nil, err
	}
	return loadFiles(dir, files)
}

// loadFiles is Load's loop over files, the case files of dir.
func loadFiles(dir string, files []string) ([]Case, error) {
	if len(files) == 0 {
		return nil, fmt.Errorf("no case files (*.json) in %s", dir)
	}
	sort.Strings(files)
	seen := map[string]string{}
	var cases []Case
	for _, f := range files {
		c, err := loadFile(f)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", f, err)
		}
		if first, dup := seen[c.Name]; dup {
			return nil, fmt.Errorf("%s: case name %q is taken by %s", f, c.Name, first)
		}
		seen[c.Name] = f
		if strings.HasPrefix(filepath.Base(f), AdaptersPrefix) {
			c.Feature = AdaptersFeature
		}
		cases = append(cases, c)
	}
	return cases, nil
}

// AdaptersFeature is the feature a driver lists in its config answer ("features": ["adapters"]) to run the
// case files whose names start with AdaptersPrefix: the evaluate and ocr calls of R18. A driver that does not
// list it skips them, as a driver without "prompts" skips the prompt cases.
const AdaptersFeature = "adapters"

// AdaptersPrefix starts the name of every case file that needs AdaptersFeature.
const AdaptersPrefix = "adapters-"

func loadFile(path string) (Case, error) {
	var c Case
	b, err := os.ReadFile(path)
	if err != nil {
		return c, err
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return c, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return c, fmt.Errorf("data after the case object")
	}
	if !caseName.MatchString(c.Name) {
		return c, fmt.Errorf("name %q must match [a-z0-9_]+", c.Name)
	}
	for _, n := range c.Needs {
		if n != "batch" && n != "tracing" {
			return c, fmt.Errorf("needs %q: the features are batch and tracing", n)
		}
	}
	if len(c.Steps) == 0 {
		return c, fmt.Errorf("the case has no steps")
	}
	for i, s := range c.Steps {
		kind, n := s.Kind()
		if n != 1 {
			return c, fmt.Errorf("step %d sets %d kinds; a step is exactly one of sdk, gateway, sdk_restart, sdk_key, "+
				"vendor_script, expect_vendor, expect_gateway, expect_ledger, admin, expect_scores, expect_trace, expect_otlp, "+
				"wait_budget_state", i+1, n)
		}
		if s.Expect != nil && kind != "sdk" {
			return c, fmt.Errorf("step %d: expect goes only beside sdk", i+1)
		}
		if s.Save != nil && kind != "sdk" {
			return c, fmt.Errorf("step %d: save goes only beside sdk", i+1)
		}
		for name, field := range s.Save {
			if !caseName.MatchString(name) || field == "" {
				return c, fmt.Errorf("step %d: save %q: %q: the name must match [a-z0-9_]+ and the field must be set", i+1, name, field)
			}
		}
		switch {
		case kind == "sdk_key" && !slices.Contains([]string{"call", "read", "change", "admin"}, s.SDKKey):
			return c, fmt.Errorf("step %d: sdk_key %q is not call, read, change or admin", i+1, s.SDKKey)
		case kind == "gateway" && s.Gateway != "stop" && s.Gateway != "start" && s.Gateway != "unavailable":
			return c, fmt.Errorf("step %d: gateway %q is not stop, start or unavailable", i+1, s.Gateway)
		case kind == "expect_gateway" && len(strings.Fields(s.ExpectGateway.Route)) != 2:
			return c, fmt.Errorf("step %d: route %q is not \"METHOD /path\"", i+1, s.ExpectGateway.Route)
		case kind == "admin" && (s.Admin.Method == "" || !strings.HasPrefix(s.Admin.Path, "/")):
			return c, fmt.Errorf("step %d: admin needs a method and a path starting with /", i+1)
		case kind == "expect_scores" && (s.ExpectScores.CallID == "") == (s.ExpectScores.TraceID == ""):
			return c, fmt.Errorf("step %d: expect_scores needs a call_id or a trace_id, not both", i+1)
		case kind == "expect_trace" && s.ExpectTrace.TraceID == "", kind == "expect_otlp" && s.ExpectOTLP.TraceID == "":
			return c, fmt.Errorf("step %d: %s needs a trace_id", i+1, kind)
		}
	}
	return c, nil
}
