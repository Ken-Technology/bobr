// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
	"github.com/Ken-Technology/bobr/internal/signin"
)

// batchRoutes is every batch route and the lowest role it allows; openai marks the OpenAI-compatible ones.
var batchRoutes = []struct {
	pattern string
	role    core.Role4Key
	openai  bool
}{
	{"POST /v1/batch/jobs", core.RoleCall, false},
	{"GET /v1/batch/jobs", core.RoleCall, false},
	{"GET /v1/batch/jobs/{id}", core.RoleCall, false},
	{"POST /v1/batch/jobs/{id}/rows", core.RoleCall, false},
	{"POST /v1/batch/jobs/{id}/start", core.RoleCall, false},
	{"POST /v1/batch/jobs/{id}/close", core.RoleCall, false},
	{"POST /v1/batch/jobs/{id}/cancel", core.RoleCall, false},
	{"GET /v1/batch/jobs/{id}/results", core.RoleCall, false},
	{"POST /v1/batch/plan", core.RoleCall, false},
	{"GET /admin/v1/batch/jobs", core.RoleRead, false},
	{"GET /admin/v1/batch/jobs/{id}", core.RoleRead, false},
	{"GET /admin/v1/batch/jobs/{id}/explain", core.RoleRead, false},
	{"GET /admin/v1/batch/targets", core.RoleRead, false},
	{"POST /admin/v1/batch/chunks/{id}/repoll", core.RoleChange, false},
	{"POST /v1/files", core.RoleCall, true},
	{"GET /v1/files/{id}", core.RoleCall, true},
	{"GET /v1/files/{id}/content", core.RoleCall, true},
	{"DELETE /v1/files/{id}", core.RoleCall, true},
	{"POST /v1/batches", core.RoleCall, true},
	{"GET /v1/batches", core.RoleCall, true},
	{"GET /v1/batches/{id}", core.RoleCall, true},
	{"POST /v1/batches/{id}/cancel", core.RoleCall, true},
}

// batchRequest sends one request to a batch route pattern, {id} filled, as the key in auth ("" for none).
func batchRequest(t *testing.T, srv *servertest.Server, pattern, auth string) (*http.Response, []byte) {
	t.Helper()
	method, path, _ := strings.Cut(pattern, " ")
	path = strings.ReplaceAll(path, "{id}", "0190a5b2-0000-7000-8000-000000000001")
	body := ""
	if method == http.MethodPost {
		body = "{}"
	}
	return srv.Do(t, method, path, body, "Authorization", auth, core.HeaderReason, "r")
}

// batchBuilt are the batch routes whose tasks have merged: they no longer answer not built.
var batchBuilt = map[string]bool{
	// batch jobs (task 02): the eight job routes and the admin job list.
	"POST /v1/batch/jobs": true, "GET /v1/batch/jobs": true, "GET /v1/batch/jobs/{id}": true,
	"POST /v1/batch/jobs/{id}/rows": true, "POST /v1/batch/jobs/{id}/start": true, "POST /v1/batch/jobs/{id}/close": true,
	"POST /v1/batch/jobs/{id}/cancel": true, "GET /v1/batch/jobs/{id}/results": true, "GET /admin/v1/batch/jobs": true,
	// the admin job read (task 27).
	"GET /admin/v1/batch/jobs/{id}": true,
	// target stats (task 09).
	"GET /admin/v1/batch/targets": true,
	// OpenAI files (task 14): the four file routes.
	"POST /v1/files": true, "GET /v1/files/{id}": true, "GET /v1/files/{id}/content": true, "DELETE /v1/files/{id}": true,
	// OpenAI batches (task 15): the four batch routes.
	"POST /v1/batches": true, "GET /v1/batches": true, "GET /v1/batches/{id}": true, "POST /v1/batches/{id}/cancel": true,
	// batch recovery (task 18): the chunk repoll.
	"POST /admin/v1/batch/chunks/{id}/repoll": true,
	// batch explain (task 23).
	"GET /admin/v1/batch/jobs/{id}/explain": true,
	// batch plan (task 08).
	"POST /v1/batch/plan": true,
}

// Every batch route answers 404 not_found "<pattern> is not built yet" until its task merges, in the error
// format of its route: the admin shape on the native routes, the OpenAI shape on /v1/files and /v1/batches.
func TestBatchRoutesNotBuilt(t *testing.T) {
	srv := servertest.Start(t)
	for _, rt := range batchRoutes {
		if batchBuilt[rt.pattern] {
			continue
		}
		resp, body := batchRequest(t, srv, rt.pattern, "Bearer "+srv.AdminKey)
		v := decode(t, body)
		msg := rt.pattern + " is not built yet"
		if resp.StatusCode != http.StatusNotFound || at(v, "error", "code") != "not_found" || at(v, "error", "message") != msg {
			t.Errorf("%s: %d %s, want 404 not_found %q", rt.pattern, resp.StatusCode, body, msg)
			continue
		}
		e, _ := v["error"].(map[string]any)
		if rt.openai {
			if p, ok := e["param"]; !ok || p != nil || e["type"] != "invalid_request_error" {
				t.Errorf("%s: not the OpenAI error shape: %s", rt.pattern, body)
			}
		} else if len(v) != 1 || len(e) != 2 {
			t.Errorf("%s: not the admin error shape: %s", rt.pattern, body)
		}
	}
}

// The route's role is checked before the stub answers: a key below it gets 403, never 404, and no key 401.
func TestBatchRoutesCheckRoleFirst(t *testing.T) {
	srv := servertest.Start(t)
	keys := map[core.Role4Key]string{
		core.RoleCall: "Bearer " + tenancyKey(t, srv, "app-1", core.RoleCall),
		core.RoleRead: "Bearer " + tenancyKey(t, srv, "reader-1", core.RoleRead),
	}
	below := map[core.Role4Key]core.Role4Key{core.RoleRead: core.RoleCall, core.RoleChange: core.RoleRead}
	checked := 0
	for _, rt := range batchRoutes {
		if rt.role == core.RoleCall {
			continue
		}
		resp, body := batchRequest(t, srv, rt.pattern, keys[below[rt.role]])
		wantError(t, resp, body, http.StatusForbidden, "forbidden", "")
		checked++
	}
	if checked != 5 {
		t.Fatalf("checked %d routes above call, want 5", checked)
	}
	resp, body := batchRequest(t, srv, "GET /admin/v1/batch/targets", keys[core.RoleCall])
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "")
	resp, body = batchRequest(t, srv, "POST /admin/v1/batch/chunks/{id}/repoll", keys[core.RoleCall])
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "")

	resp, body = batchRequest(t, srv, "POST /v1/batch/jobs", "")
	wantError(t, resp, body, http.StatusUnauthorized, "unauthorized", "")
	resp, body = batchRequest(t, srv, "POST /v1/batches", "")
	if v := decode(t, body); resp.StatusCode != http.StatusUnauthorized || at(v, "error", "code") != "unauthorized" {
		t.Errorf("POST /v1/batches with no key: %d %s", resp.StatusCode, body)
	}
}

// The web app signs in with a session, which only admin routes take: a signed-in reader reaches the job list
// at /admin/v1/batch/jobs, while the /v1 job list still asks for a key.
func TestBatchJobsAdminListTakesSession(t *testing.T) {
	srv, idp := signInServer(t, "example.com")
	session := cookieNamed(signIn(t, srv, idp, "bo@example.com"), signin.SessionCookie)
	if session == nil {
		t.Fatal("sign-in gave no session cookie")
	}
	withSession := []string{"Authorization", "", "Cookie", signin.SessionCookie + "=" + session.Value}
	resp, body := srv.Do(t, "GET", "/admin/v1/batch/jobs", "", withSession...)
	if resp.StatusCode != http.StatusOK || strings.TrimSpace(string(body)) != `{"jobs":[]}` {
		t.Errorf("the admin job list with a session: %d %s, want 200 and no jobs", resp.StatusCode, body)
	}
	resp, body = srv.Do(t, "GET", "/v1/batch/jobs", "", withSession...)
	wantError(t, resp, body, http.StatusUnauthorized, "unauthorized", "missing API key")
}

// The vendor batch block, the operation flex setting and no_batch flag, and the project batch settings apply,
// export, read back and patch through the generic commands, and an out-of-range value is refused.
func TestBatchRegistryFieldsRoundTrip(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)

	var vendor core.Object
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "get", "vendor", "fake-a", "--json")), &vendor); err != nil {
		t.Fatal(err)
	}
	var vspec map[string]any
	if err := json.Unmarshal(vendor.Spec, &vspec); err != nil {
		t.Fatal(err)
	}
	vspec["batch"] = map[string]any{"api": "openai", "max_active": 10, "expected_minutes": 60}
	vjson, err := json.Marshal(vspec)
	if err != nil {
		t.Fatal(err)
	}
	file := "kind: vendor\nname: fake-a\nspec: " + string(vjson) + "\n---\n" +
		"kind: operation\nname: support.reply\nspec: {group: support, type: chat, no_batch: true, " +
		"settings: {model: small-1, thinking: low, max_tokens: 512, flex: {min_deadline_ms: 300000}}}\n---\n" +
		"kind: settings\nname: project\nspec: {batch: {notify: [ops], results_days: 3}}\n"
	path := filepath.Join(t.TempDir(), "batch.yaml")
	if err := os.WriteFile(path, []byte(file), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, stderr, code := srv.CLI(t, "apply", path, "--reason", "r"); code != 0 {
		t.Fatalf("apply: exit %d: %s", code, stderr)
	}

	var docs []struct {
		Kind core.Kind       `json:"kind"`
		Name string          `json:"name"`
		Spec json.RawMessage `json:"spec"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "export", "--json")), &docs); err != nil {
		t.Fatal(err)
	}
	exported := map[core.Kind]json.RawMessage{}
	for _, d := range docs {
		if (d.Kind == core.KindVendor && d.Name == "fake-a") || (d.Kind == core.KindOperation && d.Name == "support.reply") || d.Kind == core.KindSettings {
			exported[d.Kind] = d.Spec
		}
	}
	var ev core.VendorSpec
	var eo core.OperationSpec
	var es core.SettingsSpec
	for kind, v := range map[core.Kind]any{core.KindVendor: &ev, core.KindOperation: &eo, core.KindSettings: &es} {
		if err := json.Unmarshal(exported[kind], v); err != nil {
			t.Fatalf("export %s: %v: %s", kind, err, exported[kind])
		}
	}
	if ev.Batch == nil || *ev.Batch != (core.VendorBatch{API: "openai", MaxActive: 10, ExpectedMinutes: 60}) {
		t.Errorf("export vendor batch = %+v", ev.Batch)
	}
	if !eo.NoBatch || eo.Settings.Flex == nil || eo.Settings.Flex.MinDeadlineMS != 300000 {
		t.Errorf("export operation: no_batch %v, flex %+v", eo.NoBatch, eo.Settings.Flex)
	}
	if es.Batch == nil || es.Batch.ResultsDays != 3 || len(es.Batch.Notify) != 1 || es.Batch.Notify[0] != "ops" {
		t.Errorf("export settings batch = %+v", es.Batch)
	}

	getVendorBatch := func() core.VendorBatch {
		t.Helper()
		var obj core.Object
		var spec core.VendorSpec
		if err := json.Unmarshal([]byte(srv.MustCLI(t, "get", "vendor", "fake-a", "--json")), &obj); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(obj.Spec, &spec); err != nil || spec.Batch == nil {
			t.Fatalf("get vendor fake-a: %v %s", err, obj.Spec)
		}
		return *spec.Batch
	}
	if got := getVendorBatch(); got.MaxActive != 10 {
		t.Errorf("get vendor fake-a: max_active %d, want 10", got.MaxActive)
	}
	var op core.Object
	var opSpec core.OperationSpec
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "get", "operation", "support.reply", "--json")), &op); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(op.Spec, &opSpec); err != nil || !opSpec.NoBatch ||
		opSpec.Settings.Flex == nil || *opSpec.Settings.Flex != (core.FlexPolicy{MinDeadlineMS: 300000}) {
		t.Errorf("get operation support.reply: %v %s", err, op.Spec)
	}
	var settings core.Object
	var settingsSpec core.SettingsSpec
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "get", "settings", "--json")), &settings); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(settings.Spec, &settingsSpec); err != nil || settingsSpec.Batch == nil ||
		!reflect.DeepEqual(*settingsSpec.Batch, core.BatchSettings{Notify: []string{"ops"}, ResultsDays: 3}) {
		t.Errorf("get settings: %v %s", err, settings.Spec)
	}

	_, stderr, code := srv.CLI(t, "set", "settings", "--patch", `{"batch":{"results_days":31}}`, "--reason", "r")
	if code != 5 || !strings.Contains(stderr, "batch.results_days: must be from 1 to 30") {
		t.Errorf("set settings results_days 31: exit %d, stderr %q; want 5 and the batch.results_days message", code, stderr)
	}
	_, stderr, code = srv.CLI(t, "set", "vendor", "fake-a", "--patch", `{"batch":{"max_active":4}}`, "--reason", "r")
	if code != 0 {
		t.Fatalf("set vendor fake-a max_active 4: exit %d: %s", code, stderr)
	}
	if got := getVendorBatch(); got != (core.VendorBatch{API: "openai", MaxActive: 4, ExpectedMinutes: 60}) {
		t.Errorf("after the patch: %+v, want max_active 4 and the rest kept", got)
	}
}

// The OpenAPI file lists the batch headers: X-Bobr-Lane in and out of POST /v1/calls, Idempotency-Key on the job
// create, and the audit headers and the dry run on the chunk repoll, the one batch route that is an audited write.
func TestBatchOpenAPIHeaders(t *testing.T) {
	loader := openapi3.NewLoader()
	doc, err := loader.LoadFromFile("../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	params := func(method, path string) map[string]*openapi3.Parameter {
		t.Helper()
		item := doc.Paths.Value(path)
		if item == nil || item.GetOperation(method) == nil {
			t.Fatalf("api/openapi.yaml has no %s %s", method, path)
		}
		out := map[string]*openapi3.Parameter{}
		for _, p := range append(item.Parameters, item.GetOperation(method).Parameters...) {
			out[p.Value.In+" "+p.Value.Name] = p.Value
		}
		return out
	}

	calls := params(http.MethodPost, "/v1/calls")
	if p := calls["header "+core.HeaderLane]; p == nil || !slices.Equal(p.Schema.Value.Enum, []any{core.LaneFlex, core.LaneSync}) {
		t.Errorf("POST /v1/calls: the %s parameter is %+v, want one of flex and sync", core.HeaderLane, p)
	}
	if doc.Paths.Value("/v1/calls").Post.Responses.Status(200).Value.Headers[core.HeaderLane] == nil {
		t.Errorf("POST /v1/calls: the 200 answer does not list %s", core.HeaderLane)
	}
	if params(http.MethodPost, "/v1/batch/jobs")["header "+core.HeaderIdempotencyKey] == nil {
		t.Errorf("POST /v1/batch/jobs does not take %s", core.HeaderIdempotencyKey)
	}
	repoll := params(http.MethodPost, "/admin/v1/batch/chunks/{id}/repoll")
	if p := repoll["header "+core.HeaderReason]; p == nil || p.Required {
		t.Errorf("the repoll route does not take %s, or requires it; the note is optional", core.HeaderReason)
	}
	for _, key := range []string{"header " + core.HeaderOnBehalf, "query dry_run"} {
		if repoll[key] == nil {
			t.Errorf("the repoll route does not take %s", key)
		}
	}
	codes := doc.Components.Schemas["Error"].Value.Properties["error"].Value.Properties["code"].Value.Enum
	if !slices.Contains(codes, any("batch_refused")) {
		t.Errorf("the error codes %v do not hold batch_refused", codes)
	}
}

// The OpenAPI file lists each error status the batch job and target routes answer, with the code it carries:
// start's 400 batch_refused (its operation said no_batch after the create), cancel's 413 (a body over 4 KiB),
// the targets' 404 (an unknown model), and close's 200 for a job that already takes no rows.
func TestBatchOpenAPIStatuses(t *testing.T) {
	doc, err := openapi3.NewLoader().LoadFromFile("../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		method, path string
		status       int
		text         string // in the response's description, or the route's when the status is 200
	}{
		{http.MethodPost, "/v1/batch/jobs/{id}/start", 400, "batch_refused"},
		{http.MethodPost, "/v1/batch/jobs/{id}/start", 404, ""},
		{http.MethodPost, "/v1/batch/jobs/{id}/close", 200, "already closed, or a canceling job, answers 200"},
		{http.MethodPost, "/v1/batch/jobs/{id}/close", 409, "conflict"},
		{http.MethodPost, "/v1/batch/jobs/{id}/cancel", 413, "size limit"},
		{http.MethodGet, "/admin/v1/batch/targets", 404, "not_found"},
	} {
		item := doc.Paths.Value(c.path)
		if item == nil || item.GetOperation(c.method) == nil {
			t.Fatalf("api/openapi.yaml has no %s %s", c.method, c.path)
		}
		op := item.GetOperation(c.method)
		resp := op.Responses.Status(c.status)
		if resp == nil || resp.Value == nil || resp.Value.Description == nil {
			t.Errorf("%s %s lists no %d", c.method, c.path, c.status)
			continue
		}
		text := *resp.Value.Description
		if c.status == http.StatusOK {
			text = op.Description
		}
		if !strings.Contains(strings.Join(strings.Fields(text), " "), c.text) {
			t.Errorf("%s %s %d: %q does not say %q", c.method, c.path, c.status, text, c.text)
		}
	}
}
