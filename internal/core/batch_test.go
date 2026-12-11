// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// decodeErr decodes spec as kind and returns the error text, "" when it passes.
func decodeErr(t *testing.T, kind core.Kind, spec string) string {
	t.Helper()
	_, err := core.DecodeSpec(kind, json.RawMessage(spec))
	if err == nil {
		return ""
	}
	return err.Error()
}

// checkRefused fails unless decoding spec as kind is refused with the problem want ("field: message").
func checkRefused(t *testing.T, kind core.Kind, spec, want string) {
	t.Helper()
	got := decodeErr(t, kind, spec)
	if got == "" {
		t.Errorf("%s passed, want it refused with %q", spec, want)
	} else if !strings.Contains(got, want) {
		t.Errorf("%s: error %q, want it to hold %q", spec, got, want)
	}
}

// A vendor's batch block is decoded strictly and checked by the vendor's one validate call.
func TestVendorBatchValidate(t *testing.T) {
	vendor := func(adapter, batch string) string {
		return `{"adapter":"` + adapter + `","base_url":"https://api.example.com/v1","batch":` + batch + `}`
	}
	for _, ok := range []string{
		vendor("openai", `{}`),
		vendor("openai", `{"api":"openai","max_rows":50000,"max_bytes":209715200,"max_active":10,"queued_tokens":1000000,"window_hours":168,"expected_minutes":60,"cancel_minutes":5}`),
		vendor("anthropic", `{"window_hours":24}`),
		vendor("anthropic", `{"api":"anthropic"}`),
		vendor("openai", `{"upload_path":"/files/upload","file_purpose":"batch-api","file_name_field":"file_name"}`),
		vendor("anthropic", `{"api":"openai","upload_path":"/v2/files"}`),
		vendor("openai", `{"upload_path":"/`+strings.Repeat("a", 127)+`","file_purpose":"`+strings.Repeat("b", 64)+`","file_name_field":"`+strings.Repeat("c", 64)+`"}`),
	} {
		if err := decodeErr(t, core.KindVendor, ok); err != "" {
			t.Errorf("%s: %s", ok, err)
		}
	}
	for _, tc := range []struct{ spec, want string }{
		{vendor("openai", `{"api":"gemini"}`), `batch.api: must be openai or anthropic, got "gemini"`},
		{vendor("openai", `{"max_rows":-1}`), "batch.max_rows: must be >= 0"},
		{vendor("openai", `{"max_bytes":-1}`), "batch.max_bytes: must be >= 0"},
		{vendor("openai", `{"max_active":-1}`), "batch.max_active: must be >= 0"},
		{vendor("openai", `{"queued_tokens":-1}`), "batch.queued_tokens: must be >= 0"},
		{vendor("openai", `{"window_hours":-1}`), "batch.window_hours: must be >= 0"},
		{vendor("openai", `{"expected_minutes":-1}`), "batch.expected_minutes: must be >= 0"},
		{vendor("openai", `{"cancel_minutes":-1}`), "batch.cancel_minutes: must be >= 0"},
		{vendor("openai", `{"window_hours":169}`), "batch.window_hours: must be at most 168"},
		{vendor("anthropic", `{"window_hours":48}`), "batch.window_hours: the anthropic batch API has a fixed 24 hour window"},
		{vendor("openai", `{"api":"anthropic","window_hours":48}`), "batch.window_hours: the anthropic batch API has a fixed 24 hour window"},
		{vendor("openai", `{"upload_path":"files/upload"}`), "batch.upload_path: must be a path such as /files/upload"},
		{vendor("openai", `{"upload_path":"/files/../admin"}`), "batch.upload_path: must be a path such as /files/upload"},
		{vendor("openai", `{"upload_path":"/files?x=1"}`), "batch.upload_path: must be a path such as /files/upload"},
		{vendor("openai", `{"file_purpose":"Batch API"}`), "batch.file_purpose: must be 1 to 64 characters of a-z, 0-9, '-' and '_'"},
		{vendor("openai", `{"file_name_field":"file name"}`), "batch.file_name_field: must be 1 to 64 characters"},
		{vendor("openai", `{"file_name_field":"purpose"}`), "batch.file_name_field: must not be file or purpose"},
		{vendor("openai", `{"file_name_field":"file"}`), "batch.file_name_field: must not be file or purpose"},
		{vendor("openai", `{"upload_path":"/"}`), "batch.upload_path: must be a path such as /files/upload"},
		{vendor("openai", `{"upload_path":"/`+strings.Repeat("a", 128)+`"}`), "batch.upload_path: must be a path such as /files/upload"},
		{vendor("openai", `{"file_purpose":"`+strings.Repeat("b", 65)+`"}`), "batch.file_purpose: must be 1 to 64 characters"},
		{vendor("anthropic", `{"upload_path":"/files/upload"}`), "batch.upload_path: only the openai batch API takes it"},
		{vendor("openai", `{"api":"anthropic","file_purpose":"batch"}`), "batch.file_purpose: only the openai batch API takes it"},
		{vendor("openai", `{"max_row":5}`), `unknown field "max_row"`}, // the strict decode
	} {
		checkRefused(t, core.KindVendor, tc.spec, tc.want)
	}
}

func TestVendorBatchEffective(t *testing.T) {
	got := core.VendorBatch{}.Effective("openai", core.VendorBatch{MaxRows: 50000, MaxBytes: 200 << 20})
	want := core.VendorBatch{API: "openai", MaxRows: 50000, MaxBytes: 200 << 20, MaxActive: 20, WindowHours: 24,
		ExpectedMinutes: 1440, CancelMinutes: 10}
	if got != want {
		t.Errorf("zero block: got %+v, want %+v", got, want)
	}
	set := core.VendorBatch{API: "anthropic", MaxRows: 10, MaxBytes: 20, MaxActive: 3, QueuedTokens: 4, WindowHours: 12,
		ExpectedMinutes: 30, CancelMinutes: 2}
	if got := set.Effective("openai", core.VendorBatch{MaxRows: 50000, MaxBytes: 200 << 20}); got != set {
		t.Errorf("set block: got %+v, want it kept %+v", got, set)
	}
	// ExpectedMinutes follows the window when only the window is set.
	if got := (core.VendorBatch{WindowHours: 2}).Effective("openai", core.VendorBatch{}); got.ExpectedMinutes != 120 || got.QueuedTokens != 0 {
		t.Errorf("window 2h: got %+v, want expected_minutes 120 and no token cap", got)
	}
}

// The flex setting is checked at every settings level, under that level's field.
func TestFlexPolicyValidate(t *testing.T) {
	op := func(ms string) string {
		return `{"group":"support","type":"chat","settings":{"flex":{"min_deadline_ms":` + ms + `}}}`
	}
	for _, ms := range []string{"600001", "-1"} {
		checkRefused(t, core.KindOperation, op(ms), "settings.flex.min_deadline_ms: must be from 0 to 600000")
	}
	for _, ms := range []string{"300000", "0", "600000"} {
		if err := decodeErr(t, core.KindOperation, op(ms)); err != "" {
			t.Errorf("min_deadline_ms %s: %s", ms, err)
		}
	}
	checkRefused(t, core.KindSettings, `{"defaults":{"flex":{"min_deadline_ms":600001}}}`,
		"defaults.flex.min_deadline_ms: must be from 0 to 600000")
	checkRefused(t, core.KindOperation, `{"group":"support","type":"chat","variants":[{"name":"a","weight":1,"settings":{"flex":{"min_deadline_ms":-1}}}]}`,
		"variants[0].settings.flex.min_deadline_ms: must be from 0 to 600000")
	checkRefused(t, core.KindOperation, `{"group":"support","type":"chat","settings":{"flex":{"min_deadline":5}}}`, `unknown field "min_deadline"`)
}

func TestBatchSettingsValidate(t *testing.T) {
	for _, tc := range []struct{ spec, want string }{
		{`{"batch":{"notify":["a","b","c","d","e","f"]}}`, "batch.notify: at most 5 channels"},
		{`{"batch":{"notify":["Bad Name"]}}`, `batch.notify[0]: must be a channel name, got "Bad Name"`},
		{`{"batch":{"notify":["ops","ops"]}}`, "batch.notify[1]: channel ops is listed twice"},
		{`{"batch":{"results_days":31}}`, "batch.results_days: must be from 1 to 30"},
		{`{"batch":{"results_days":-1}}`, "batch.results_days: must be from 1 to 30"},
		{`{"batch":{"max_stored_bytes":-1}}`, "batch.max_stored_bytes: must be >= 0"},
		{`{"batch":{"max_running_jobs":-1}}`, "batch.max_running_jobs: must be >= 0"},
		{`{"batch":{"results":3}}`, `unknown field "results"`},
	} {
		checkRefused(t, core.KindSettings, tc.spec, tc.want)
	}
	for _, ok := range []string{`{"batch":{"notify":["ops"],"results_days":30}}`, `{"batch":{}}`,
		`{"batch":{"notify":["a","b","c","d","e"],"results_days":1,"max_stored_bytes":1073741824,"max_running_jobs":5}}`} {
		if err := decodeErr(t, core.KindSettings, ok); err != "" {
			t.Errorf("%s: %s", ok, err)
		}
	}
}

func TestBatchSettingsEffective(t *testing.T) {
	var none *core.BatchSettings
	want := core.BatchSettings{ResultsDays: 7, MaxStoredBytes: 20 << 30, MaxRunningJobs: 100}
	if got := none.Effective(); !reflect.DeepEqual(got, want) {
		t.Errorf("nil: got %+v, want %+v", got, want)
	}
	if got := (&core.BatchSettings{}).Effective(); !reflect.DeepEqual(got, want) {
		t.Errorf("zero: got %+v, want %+v", got, want)
	}
	set := core.BatchSettings{Notify: []string{"ops"}, ResultsDays: 3, MaxStoredBytes: 1 << 30, MaxRunningJobs: 5}
	if got := set.Effective(); !reflect.DeepEqual(got, set) {
		t.Errorf("set: got %+v, want %+v", got, set)
	}
}

// A narrower level's flex setting replaces the wider one whole, even when it sets 0.
func TestMergeSettingsFlex(t *testing.T) {
	group := core.Settings{Flex: &core.FlexPolicy{MinDeadlineMS: 300000}}
	got := core.MergeSettings(group, core.Settings{Flex: &core.FlexPolicy{MinDeadlineMS: 0}})
	if got.Flex == nil || got.Flex.MinDeadlineMS != 0 {
		t.Errorf("an operation flex of 0 over a group flex of 300000: got %+v, want 0", got.Flex)
	}
	got = core.MergeSettings(group, core.Settings{MaxTokens: 5})
	if got.Flex == nil || got.Flex.MinDeadlineMS != 300000 {
		t.Errorf("an operation with no flex: got %+v, want the group's 300000", got.Flex)
	}
}

func TestBatchAttemptOf(t *testing.T) {
	cost := 0.25
	row := core.CallRow{Attempt: 2, Vendor: "fake-a", VendorModel: "s1", Tier: 1, Status: "error", ErrorKind: core.ErrTimeout,
		HTTPStatus: 504, LatencyMS: 900, CostUSD: 0.5, CostSource: core.CostPriceTable, FellBack: true, SchemaMode: "tool",
		Payer: core.PayerTenant, TenantKeyID: "tk_1",
		Usage: core.Usage{InputTokens: 3, OutputTokens: 4, VendorCostUSD: &cost, Raw: json.RawMessage(`{"prompt_tokens":3}`)},
		// Fields an attempt does not carry.
		ID: "id1", CallID: "c1", Project: "demo", Operation: "support.reply", Tenant: "acme"}
	got := core.BatchAttemptOf(row)
	want := core.BatchAttempt{Attempt: 2, Lane: core.LaneSync, Vendor: "fake-a", VendorModel: "s1", Tier: 1, Status: "error",
		ErrorKind: core.ErrTimeout, HTTPStatus: 504, LatencyMS: 900,
		Usage:   core.Usage{InputTokens: 3, OutputTokens: 4, VendorCostUSD: &cost},
		CostUSD: 0.5, CostSource: core.CostPriceTable, FellBack: true, SchemaMode: "tool", Payer: core.PayerTenant, TenantKeyID: "tk_1"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
	if row.Usage.Raw == nil {
		t.Error("BatchAttemptOf cleared the row's own Usage.Raw")
	}
	row.Lane = core.LaneBatch
	if got := core.BatchAttemptOf(row); got.Lane != core.LaneBatch {
		t.Errorf("lane batch: got %q", got.Lane)
	}
}

func TestTargetKeyString(t *testing.T) {
	if got := (core.TargetKey{Vendor: "fake-a", VendorModel: "s1-batch", Lane: core.LaneBatch}).String(); got != "fake-a@batch" {
		t.Errorf("got %q, want fake-a@batch", got)
	}
}

// A native row reads its privacy as an OpenAI line does: an object of zdr, no_training and regions, and nothing
// else, so null and a null field are refused, not read as no requirement. The row keeps refusing unknown fields
// whoever decodes it. A security rule: a row's ZDR is never dropped by a template that leaves it unset.
func TestBatchRowInPrivacy(t *testing.T) {
	const req = `"request":{"messages":[{"role":"user","content":[{"type":"text","text":"hi"}]}]}`
	var in core.BatchJobCreate
	body := `{"spec":{"operation":"op"},"rows":[{"custom_id":"a","tenant":"t1","privacy":{"zdr":true,"regions":["eu"]},` + req + `},` +
		`{"custom_id":"b",` + req + `},{"custom_id":"c","privacy":{},` + req + `}]}`
	if err := json.Unmarshal([]byte(body), &in); err != nil {
		t.Fatal(err)
	}
	a, b, c := in.Rows[0], in.Rows[1], in.Rows[2]
	if a.CustomID != "a" || a.Tenant != "t1" || a.Request == nil || a.Privacy.String() != "zdr, region=eu" ||
		b.Privacy != nil || b.Request == nil || c.Privacy == nil || c.Privacy.String() != "" {
		t.Fatalf("rows %+v %+v %+v", a, b, c)
	}
	for _, privacy := range []string{`null`, `"zdr"`, `[]`, `true`, `{"zdr":null}`, `{"zdr":true,"no_training":null}`,
		`{"regions":null}`, `{"zdr":true,"color":1}`} {
		var r core.BatchRowIn
		err := json.Unmarshal([]byte(`{"custom_id":"a","privacy":`+privacy+`,`+req+`}`), &r)
		if err == nil || err.Error() != core.MsgPrivacyObject {
			t.Errorf("privacy %s: %v, want %q", privacy, err, core.MsgPrivacyObject)
		}
	}
	var r core.BatchRowIn
	if err := json.Unmarshal([]byte(`{"custom_id":"a","reqest":{}}`), &r); err == nil || !strings.Contains(err.Error(), `unknown field "reqest"`) {
		t.Errorf("an unknown field: %v", err)
	}
	// Encoded and read back, a row keeps its privacy.
	out, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(out, &r); err != nil || !reflect.DeepEqual(r, a) {
		t.Errorf("round trip %s: %+v, %v", out, r, err)
	}
}
