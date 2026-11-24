// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/secretbox"
)

// Ledger ingest takes the adapters' usage columns by the foundation's column rules.
func TestAdaptersIngest(t *testing.T) {
	srv, _ := embedSetup(t)

	resp, got := srv.Do(t, "POST", "/v1/ledger/calls", ingestBody(t, ingestRow(map[string]any{
		"usage": map[string]any{"audio_input_tokens": -1}})))
	wantError(t, resp, got, http.StatusBadRequest, "invalid", "calls[0]: usage.audio_input_tokens must be >= 0")

	nine := map[string]string{}
	for i := range 9 {
		nine[fmt.Sprintf("k%d", i)] = "v"
	}
	resp, got = srv.Do(t, "POST", "/v1/ledger/calls", ingestBody(t, ingestRow(map[string]any{
		"usage": map[string]any{"facts": nine}})))
	wantError(t, resp, got, http.StatusBadRequest, "invalid", "calls[0]: usage.facts: at most 8 keys")

	callID := core.NewID()
	resp, got = srv.Do(t, "POST", "/v1/ledger/calls", ingestBody(t, ingestRow(map[string]any{"call_id": callID,
		"usage": map[string]any{"facts": map[string]string{"voice": "v-1"}, "units_counted": true, "image_output_tokens": 7}})))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("ingest: %d %s", resp.StatusCode, got)
	}
	rows := embedAttempts(t, srv, callID)
	if len(rows) != 1 {
		t.Fatalf("attempts %+v", rows)
	}
	if u := rows[0].Usage; u.Facts["voice"] != "v-1" || len(u.Facts) != 1 || !u.UnitsCounted || u.ImageOutputTokens != 7 {
		t.Fatalf("usage %+v", u)
	}
}

// Each stub route answers 404 not built yet in its own format, for a key with its role.
func TestAdaptersStubRoutes(t *testing.T) {
	srv, _ := embedSetup(t)
	keys := rolesKeys(t, srv)
	fill := strings.NewReplacer("{id}", core.NewID(), "{name}", "fake-a")
	for _, rt := range []struct {
		pattern string
		role    core.Role4Key
		openai  bool
	}{
		{"POST /v1/evaluations", core.RoleCall, false},
		{"POST /v1/audio/transcriptions", core.RoleCall, true},
		{"POST /v1/audio/speech", core.RoleCall, true},
		{"POST /v1/ocr", core.RoleCall, true},
		{"POST /v1/images/generations", core.RoleCall, true},
		{"GET /admin/v1/calls/{id}/verdicts", core.RoleRead, false},
		{"POST /admin/v1/vendors/{name}/test", core.RoleAdmin, false},
		{"GET /admin/v1/adapters", core.RoleRead, false},
		{"GET /admin/v1/presets", core.RoleRead, false},
		{"GET /admin/v1/verdicts/drift", core.RoleRead, false},
	} {
		method, path, _ := strings.Cut(rt.pattern, " ")
		resp, body := srv.Do(t, method, fill.Replace(path), "{}", "Authorization", "Bearer "+keys[rt.role])
		msg := rt.pattern + " is not built yet"
		if rt.openai {
			wantOpenAIError(t, resp, body, http.StatusNotFound, "not_found", msg)
		} else {
			wantError(t, resp, body, http.StatusNotFound, "not_found", msg)
		}
	}
	resp, body := srv.Do(t, "POST", "/admin/v1/vendors/fake-a/test", "{}", "Authorization", "Bearer "+keys[core.RoleRead])
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "")
}

// adaptersJSONMode is an auth mode whose secret is JSON: its check parses the value and returns it compact.
const adaptersJSONMode = "test_json_mode"

var adaptersRegister sync.Once

// adaptersRegisterJSONMode registers adaptersJSONMode and the adapter test-json-signer that signs with it.
func adaptersRegisterJSONMode() {
	adaptersRegister.Do(func() {
		core.RegisterAuth(adaptersJSONMode, func(_ core.VendorSpec, value []byte) ([]byte, error) {
			var buf bytes.Buffer
			if err := json.Compact(&buf, value); err != nil {
				return nil, errors.New("the value is not JSON")
			}
			return buf.Bytes(), nil
		})
		core.RegisterAdapter(core.AdapterInfo{Name: "test-json-signer", Types: []core.OperationType{core.TypeChat},
			Auth: []string{adaptersJSONMode}})
	})
}

// PUT /admin/v1/secrets/{name} checks the value for each vendor whose key_ref names it: a JSON mode stores it
// compact, so a pretty-printed file passes the control-character rule, and refuses a malformed one, also on a
// dry run. A header-mode key with a line break is still refused.
func TestAdaptersPutSecretModes(t *testing.T) {
	adaptersRegisterJSONMode()
	srv, _ := embedSetup(t) // vendor fake-a, header mode, key_ref fake-a
	ctx := context.Background()
	resp, body := srv.Do(t, "PUT", "/admin/v1/objects/vendor/judge-sa",
		`{"spec":{"adapter":"test-json-signer","base_url":"https://judge.example.com","key_ref":"judge-sa","auth":"`+adaptersJSONMode+`"}}`,
		core.HeaderReason, "test")
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		t.Fatalf("vendor judge-sa: %d %s", resp.StatusCode, body)
	}

	pretty := "{\n  \"type\": \"service_account\",\n  \"client\": \"c-1\"\n}\n"
	value, _ := json.Marshal(map[string]string{"value": pretty})
	resp, body = srv.Do(t, "PUT", "/admin/v1/secrets/judge-sa", string(value), core.HeaderReason, "test")
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("pretty JSON: %d %s", resp.StatusCode, body)
	}
	sealed, err := srv.Store.GetSecret(ctx, "demo", "judge-sa")
	if err != nil {
		t.Fatal(err)
	}
	if plain, err := srv.Parts.Box.Open(sealed, secretbox.SecretAAD("demo", "judge-sa")); err != nil ||
		string(plain) != `{"type":"service_account","client":"c-1"}` {
		t.Fatalf("stored secret: %q %v", plain, err)
	}

	for _, path := range []string{"/admin/v1/secrets/judge-sa", "/admin/v1/secrets/judge-sa?dry_run=true"} {
		resp, body = srv.Do(t, "PUT", path, `{"value":"{not json s3cret"}`, core.HeaderReason, "test")
		wantError(t, resp, body, http.StatusBadRequest, "invalid", "vendor judge-sa: the value is not JSON")
		if strings.Contains(string(body), "s3cret") {
			t.Fatalf("the answer holds the value: %s", body)
		}
	}
	sealed, err = srv.Store.GetSecret(ctx, "demo", "judge-sa")
	if err != nil {
		t.Fatal(err)
	}
	if plain, _ := srv.Parts.Box.Open(sealed, secretbox.SecretAAD("demo", "judge-sa")); string(plain) != `{"type":"service_account","client":"c-1"}` {
		t.Fatalf("a refused value was stored: %q", plain)
	}

	resp, body = srv.Do(t, "PUT", "/admin/v1/secrets/fake-a", `{"value":"sk-a\nb"}`, core.HeaderReason, "test")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "value must not hold control characters, such as a line break at its end")
}

// An embeddings call is captured as a chat call of the same operation would be: its inputs and the vectors'
// count and dimension, never a vector's numbers. A sensitive operation keeps no capture.
func TestAdaptersCaptureDo(t *testing.T) {
	srv, _ := embedSetup(t)
	call := func(op string) string {
		t.Helper()
		resp, body := srv.Do(t, "POST", "/v1/embeddings", `{"model":"embed-1","input":["first text","second text"]}`,
			core.HeaderOperation, op)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: %d %s", op, resp.StatusCode, body)
		}
		return resp.Header.Get(core.HeaderCallID)
	}

	id := call("docs.embed")
	if rows := embedAttempts(t, srv, id); len(rows) != 1 || !rows[0].HasCapture {
		t.Fatalf("rows %+v", rows)
	}
	resp, body := srv.Do(t, "GET", "/admin/v1/calls/"+id+"/capture", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("capture: %d %s", resp.StatusCode, body)
	}
	var capture struct {
		Request  string `json:"request"`
		Response string `json:"response"`
	}
	if err := json.Unmarshal(body, &capture); err != nil {
		t.Fatal(err)
	}
	if capture.Request != `{"model":"embed-1","input":["first text","second text"]}` {
		t.Errorf("captured request %s", capture.Request)
	}
	// The fake's vectors are 4 numbers each: 0.5, 0.33..., 0.25, 0.2, then 1, 0.66..., 0.5, 0.4.
	if capture.Response != `{"count":2,"dimensions":4}` {
		t.Errorf("captured response %s", capture.Response)
	}

	srv.MustCLI(t, "op", "add", "docs.secret", "--group", "support", "--type", "embedding", "--model", "embed-1", "--sensitive")
	id = call("docs.secret")
	if rows := embedAttempts(t, srv, id); len(rows) != 1 || rows[0].HasCapture || !rows[0].Sensitive {
		t.Fatalf("sensitive rows %+v", rows)
	}
	resp, body = srv.Do(t, "GET", "/admin/v1/calls/"+id+"/capture", "")
	wantError(t, resp, body, http.StatusNotFound, "not_found", "")
}
