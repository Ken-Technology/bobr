// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"log/slog"
	"net/http"
	"testing"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/prompts"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// promoVersions are the three versions of support/reply-system the promotion tests write: v1 declares
// customer_name and product with one example, v2 rewords it, and v3 adds a required plan with an example that
// sets it.
var promoVersions = []string{
	`{"spec":{"type":"text","text":"You answer for {{product}}. The customer is {{customer_name}}.",` +
		`"variables":[{"name":"customer_name"},{"name":"product"}],` +
		`"examples":[{"name":"basic","variables":{"customer_name":"Ana","product":"Lumen"}}]}}`,
	`{"spec":{"type":"text","text":"You reply for {{product}}. The customer is {{customer_name}}.",` +
		`"variables":[{"name":"customer_name"},{"name":"product"}],` +
		`"examples":[{"name":"basic","variables":{"customer_name":"Ana","product":"Lumen"}}]}}`,
	`{"spec":{"type":"text","text":"You reply for {{product}}. The customer is {{customer_name}}, on the {{plan}} plan.",` +
		`"variables":[{"name":"customer_name"},{"name":"product"},{"name":"plan"}],` +
		`"examples":[{"name":"basic","variables":{"customer_name":"Ana","product":"Lumen","plan":"team"}}]}}`,
}

// promoStart starts a server with support/reply-system v1 to v3 and production on v1, all written by the admin key
// through the object routes.
func promoStart(t *testing.T, tweaks ...func(*api.Parts)) *servertest.Server {
	t.Helper()
	srv := servertest.Start(t, tweaks...)
	for _, spec := range promoVersions {
		promoDo(t, srv, "PUT", "/admin/v1/objects/prompt/support%2Freply-system", spec)
	}
	promoDo(t, srv, "PUT", "/admin/v1/objects/prompt_labels/support%2Freply-system", `{"spec":{"labels":{"production":1}}}`)
	return srv
}

// promoDo sends one audited request with the admin key and fails the test unless it answers 200.
func promoDo(t *testing.T, srv *servertest.Server, method, path, body string) {
	t.Helper()
	if resp, out := srv.Do(t, method, path, body, core.HeaderReason, "promotion test"); resp.StatusCode != http.StatusOK {
		t.Fatalf("%s %s: %d %s", method, path, resp.StatusCode, out)
	}
}

// promoChanges is the number of change rows of project demo.
func promoChanges(t *testing.T, srv *servertest.Server) int {
	t.Helper()
	list, err := srv.Store.ListChanges(context.Background(), "demo", "", "", 0, 500)
	if err != nil {
		t.Fatal(err)
	}
	return len(list)
}

const promoCheckPath = "/admin/v1/prompts/support%2Freply-system/check"

// promoEvalGateOff is the result of the evals' promotion check (wire.go) when no eval_gate is set.
const promoEvalGateOff = `{"name":"eval_gate","ok":true,"message":"the eval gate is off for support/reply-system"}`

// promoStep9Checks are the results of moving production from v1 to v3.
const promoStep9Checks = `[{"name":"render","ok":true,"message":"1 example renders"},` +
	`{"name":"variables","ok":false,"message":"v3 needs variable plan, which v1 does not declare"},` +
	`{"name":"includes","ok":true,"message":"no includes"},` + promoEvalGateOff + `]`

func TestCheckRouteReports(t *testing.T) {
	srv := promoStart(t)
	reader := rolesReadKey(t, srv)
	asReader := []string{"Authorization", "Bearer " + reader}
	before := promoChanges(t, srv)

	resp, body := srv.Do(t, "POST", promoCheckPath, `{"version": 3}`, asReader...)
	if resp.StatusCode != http.StatusOK || !sameJSON(t, decode(t, body), `{"name":"support/reply-system","label":"production",`+
		`"from_version":1,"version":3,"protected":true,"ok":false,"checks":`+promoStep9Checks+`}`) {
		t.Fatalf("check v3 at production: %d %s", resp.StatusCode, body)
	}

	// staging names no version yet: a new label, not protected, and every check passes.
	resp, body = srv.Do(t, "POST", promoCheckPath, `{"version": 3, "label": "staging"}`, asReader...)
	if resp.StatusCode != http.StatusOK || !sameJSON(t, decode(t, body), `{"name":"support/reply-system","label":"staging",`+
		`"from_version":0,"version":3,"protected":false,"ok":true,"checks":[{"name":"render","ok":true,"message":"1 example renders"},`+
		`{"name":"variables","ok":true,"message":"new label"},{"name":"includes","ok":true,"message":"no includes"},`+promoEvalGateOff+`]}`) {
		t.Fatalf("check v3 at staging: %d %s", resp.StatusCode, body)
	}

	// v2 declares what v1 does: every check passes.
	resp, body = srv.Do(t, "POST", promoCheckPath, `{"version": 2, "label": "production"}`, asReader...)
	if resp.StatusCode != http.StatusOK || at(decode(t, body), "ok") != true || at(decode(t, body), "from_version") != 1.0 {
		t.Fatalf("check v2 at production: %d %s", resp.StatusCode, body)
	}

	// A label already on the version moves nothing: no check runs.
	resp, body = srv.Do(t, "POST", promoCheckPath, `{"version": 1}`, asReader...)
	if resp.StatusCode != http.StatusOK || at(decode(t, body), "ok") != true || !sameJSON(t, at(decode(t, body), "checks"), `[]`) {
		t.Fatalf("check v1 at production: %d %s", resp.StatusCode, body)
	}

	if after := promoChanges(t, srv); after != before {
		t.Fatalf("the check route wrote %d change rows", after-before)
	}
	labels, err := srv.Store.GetObject(context.Background(), "demo", core.KindPromptLabels, "support/reply-system")
	if err != nil || labels.Version != 1 {
		t.Fatalf("labels after the checks: %+v %v", labels, err)
	}
}

// TestCheckRouteAdvisory: a failed advisory result is listed and leaves ok true; one that counts still makes it
// false.
func TestCheckRouteAdvisory(t *testing.T) {
	evals := func(context.Context, prompts.MoveInput) core.CheckResult {
		return core.CheckResult{Name: "evals", OK: false, Message: "score fell", Advisory: true}
	}
	srv := promoStart(t, func(p *api.Parts) { p.Store = prompts.Wrap(p.Store, slog.New(slog.DiscardHandler), evals) })
	reader := rolesReadKey(t, srv)

	resp, body := srv.Do(t, "POST", promoCheckPath, `{"version": 3, "label": "staging"}`, "Authorization", "Bearer "+reader)
	if resp.StatusCode != http.StatusOK || at(decode(t, body), "ok") != true || !sameJSON(t, at(decode(t, body), "checks"),
		`[{"name":"render","ok":true,"message":"1 example renders"},{"name":"variables","ok":true,"message":"new label"},`+
			`{"name":"includes","ok":true,"message":"no includes"},`+promoEvalGateOff+`,`+
			`{"name":"evals","ok":false,"message":"score fell","advisory":true}]`) {
		t.Fatalf("check v3 at staging with an advisory check: %d %s", resp.StatusCode, body)
	}
	resp, body = srv.Do(t, "POST", promoCheckPath, `{"version": 3}`, "Authorization", "Bearer "+reader)
	if resp.StatusCode != http.StatusOK || at(decode(t, body), "ok") != false || len(at(decode(t, body), "checks").([]any)) != 5 {
		t.Fatalf("check v3 at production with an advisory check: %d %s", resp.StatusCode, body)
	}
}

func TestCheckRouteErrors(t *testing.T) {
	srv := promoStart(t)
	callKey, _ := rolesNewKey(t, srv, "app", core.RoleCall)
	for _, c := range []struct {
		path, body string
		status     int
		code       string
		message    string
	}{
		{"/admin/v1/prompts/support%2Fnone/check", `{"version": 1}`, http.StatusNotFound, "not_found", "prompt support/none does not exist"},
		{promoCheckPath, `{"version": 0}`, http.StatusBadRequest, "invalid", "version must be a positive number"},
		{promoCheckPath, `{"label": "staging"}`, http.StatusBadRequest, "invalid", "version must be a positive number"},
		{promoCheckPath, `{"version": 9}`, http.StatusBadRequest, "invalid",
			"prompt support/reply-system has no version 9, so label production cannot name it"},
		{promoCheckPath, `{"version": 3, "label": "latest"}`, http.StatusBadRequest, "invalid",
			`"latest" is not a label name: 1-64 characters of a-z, 0-9, _ and -, not latest and not v and digits`},
		{promoCheckPath, `{"version": 3, "label": "v2"}`, http.StatusBadRequest, "invalid", ""},
		{promoCheckPath, `{"version": 3, "force": true}`, http.StatusBadRequest, "invalid", ""},
		{promoCheckPath, ``, http.StatusBadRequest, "invalid", ""},
		{"/admin/v1/prompts/Support%2FA/check", `{"version": 1}`, http.StatusBadRequest, "invalid", "Support/A is not a valid prompt name"},
	} {
		resp, body := srv.Do(t, "POST", c.path, c.body)
		wantError(t, resp, body, c.status, c.code, c.message)
	}
	resp, body := srv.Do(t, "POST", promoCheckPath, `{"version": 3}`, "Authorization", "Bearer "+callKey)
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "")
}
