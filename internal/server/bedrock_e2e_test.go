// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package server_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// The only AWS credentials in tests are AWS's published examples.
const bedrockE2ESecret = "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"

// bedrockE2EKey is the AWS key of fake-br, pretty-printed as a person would write it in a file.
const bedrockE2EKey = "{\n  \"access_key_id\": \"AKIDEXAMPLE\",\n  \"secret_access_key\": \"" + bedrockE2ESecret + "\"\n}\n"

// bedrockE2ESetup starts a fake vendor that checks SigV4 with the AWS example key, and bobr with vendor fake-br
// (adapter bedrock, auth aws_sigv4, region us-east-1), its key, model claude-br on route, group support and
// operation support.bedrock.
func bedrockE2ESetup(t *testing.T, route string, more ...[2]string) (*fakevendor.Vendor, *servertest.Server) {
	t.Helper()
	fv := fakevendor.Start(t)
	fv.Key = "AKIDEXAMPLE:" + bedrockE2ESecret
	srv := servertest.Start(t)
	secret, _ := json.Marshal(map[string]string{"value": bedrockE2EKey})
	writes := append([][2]string{
		{"/admin/v1/objects/vendor/fake-br", `{"spec":{"adapter":"bedrock","auth":"aws_sigv4","region":"us-east-1","base_url":"` + fv.URL + `","key_ref":"fake-br"}}`},
		{"/admin/v1/secrets/fake-br", string(secret)},
	}, more...)
	writes = append(writes,
		[2]string{"/admin/v1/objects/model/claude-br", `{"spec":{"types":["chat"],"price":{"input":3,"output":15},"route":` + route + `}}`},
		[2]string{"/admin/v1/objects/group/support", `{"spec":{}}`},
		[2]string{"/admin/v1/objects/operation/support.bedrock", `{"spec":{"group":"support","type":"chat","settings":{"model":"claude-br"}}}`})
	for _, w := range writes {
		if resp, body := srv.Do(t, "PUT", w[0], w[1], core.HeaderReason, "test"); resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNoContent {
			t.Fatalf("PUT %s: %d %s", w[0], resp.StatusCode, body)
		}
	}
	return fv, srv
}

// bedrockE2ECall makes one chat call on operation support.bedrock.
func bedrockE2ECall(t *testing.T, srv *servertest.Server) (*http.Response, []byte) {
	t.Helper()
	return srv.Do(t, "POST", "/v1/chat/completions", `{"model":"claude-br","messages":[{"role":"user","content":"Say hi"}]}`,
		core.HeaderOperation, "support.bedrock")
}

// bedrockE2EText is the text of an OpenAI-format chat answer.
func bedrockE2EText(t *testing.T, body []byte) string {
	t.Helper()
	var out struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(body, &out); err != nil || len(out.Choices) != 1 {
		t.Fatalf("answer %s: %v", body, err)
	}
	return out.Choices[0].Message.Content
}

// bedrockE2ERows are the rows of the call resp answered, by attempt, once the ledger has written them.
func bedrockE2ERows(t *testing.T, srv *servertest.Server, resp *http.Response) []core.CallRow {
	t.Helper()
	id := resp.Header.Get(core.HeaderCallID)
	if id == "" {
		t.Fatal("no call id header")
	}
	srv.Settle(t)
	rows, _, err := srv.Store.ListCalls(context.Background(), srv.Project, core.CallFilter{CallID: id})
	if err != nil {
		t.Fatal(err)
	}
	var out []core.CallRow
	for attempt := 1; attempt <= len(rows); attempt++ {
		for _, r := range rows {
			if r.CallID == id && r.Attempt == attempt {
				out = append(out, r)
			}
		}
	}
	if len(out) == 0 {
		t.Fatalf("no row %s among %+v", id, rows)
	}
	return out
}

// A chat call runs through the wired bedrock adapter to the fake vendor's bedrock format: the request is signed
// with the key stored as pretty-printed JSON, the fake checks the signature, and the row is billed from the
// price table.
func TestBedrockEndToEnd(t *testing.T) {
	fv, srv := bedrockE2ESetup(t, `[{"vendors":[{"vendor":"fake-br","vendor_model":"anthropic.claude-x-v1:0"}]}]`)
	resp, body := bedrockE2ECall(t, srv)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("chat: %d %s", resp.StatusCode, body)
	}
	if got := bedrockE2EText(t, body); got != "hello" {
		t.Errorf("text %q, want hello", got)
	}
	reqs := fv.Requests()
	last := reqs[len(reqs)-1]
	authz := last.Header.Get("Authorization")
	if !strings.HasPrefix(authz, "AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/") || !strings.Contains(authz, "/us-east-1/bedrock/aws4_request") {
		t.Errorf("the fake got Authorization %q", authz)
	}
	// The fake logs the decoded path; the adapter's golden tests check the escaped %3A form on the wire.
	if last.Method != "POST" || last.Path != "/model/anthropic.claude-x-v1:0/converse" {
		t.Errorf("the fake got %s %s", last.Method, last.Path)
	}
	if strings.Contains(string(last.Body), "EXAMPLEKEY") || strings.Contains(authz, "EXAMPLEKEY") {
		t.Error("the secret access key went to the vendor")
	}
	rows := bedrockE2ERows(t, srv, resp)
	row := rows[0]
	if len(rows) != 1 || row.Status != "ok" || row.Vendor != "fake-br" || row.Usage.InputTokens != 12 || row.Usage.OutputTokens != 5 ||
		row.CostUSD != 0.000111 || row.CostSource != core.CostPriceTable {
		t.Fatalf("rows %+v", rows)
	}
}

// A vendor write and a secret write are checked: aws_sigv4 needs a region, and the AWS key is decoded strictly.
func TestBedrockVendorWriteChecks(t *testing.T) {
	_, srv := bedrockE2ESetup(t, `[{"vendors":[{"vendor":"fake-br","vendor_model":"anthropic.claude-x-v1:0"}]}]`)
	resp, body := srv.Do(t, "PUT", "/admin/v1/objects/vendor/br-no-region",
		`{"spec":{"adapter":"bedrock","auth":"aws_sigv4","base_url":"https://bedrock-runtime.us-east-1.amazonaws.com"}}`, core.HeaderReason, "test")
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), "region") {
		t.Errorf("a vendor with no region: %d %s", resp.StatusCode, body)
	}
	secret, _ := json.Marshal(map[string]string{"value": `{"access_key_id": "A", "secret_access_key": "B", "region": "x"}`})
	resp, body = srv.Do(t, "PUT", "/admin/v1/secrets/fake-br", string(secret), core.HeaderReason, "test")
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), `unknown field \"region\" in the AWS key`) {
		t.Errorf("a key with an unknown field: %d %s", resp.StatusCode, body)
	}
	// The key stored before still signs.
	if resp, body := bedrockE2ECall(t, srv); resp.StatusCode != http.StatusOK {
		t.Errorf("chat: %d %s", resp.StatusCode, body)
	}
}

// A throttled Bedrock vendor falls back to the next vendor of the route.
func TestBedrockFallsBack(t *testing.T) {
	oa := fakevendor.Start(t)
	oa.Key = "sk-oa"
	fv, srv := bedrockE2ESetup(t,
		`[{"vendors":[{"vendor":"fake-br","vendor_model":"anthropic.claude-x-v1:0"}]},{"vendors":[{"vendor":"fake-oa","vendor_model":"small-1"}]}]`,
		[2]string{"/admin/v1/objects/vendor/fake-oa", `{"spec":{"adapter":"openai","base_url":"` + oa.URL + `/v1","key_ref":"fake-oa"}}`},
		[2]string{"/admin/v1/secrets/fake-oa", `{"value":"sk-oa"}`})
	fv.Script(fakevendor.Reply{Status: http.StatusTooManyRequests})
	resp, body := bedrockE2ECall(t, srv)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("chat: %d %s", resp.StatusCode, body)
	}
	if got := bedrockE2EText(t, body); got != "Hello from the fake vendor." {
		t.Errorf("text %q, want the second vendor's", got)
	}
	rows := bedrockE2ERows(t, srv, resp)
	if len(rows) != 2 || rows[0].Vendor != "fake-br" || rows[0].Status != "error" || rows[0].ErrorKind != core.ErrRateLimit ||
		rows[0].HTTPStatus != http.StatusTooManyRequests || rows[1].Vendor != "fake-oa" || rows[1].Status != "ok" {
		t.Fatalf("rows %+v", rows)
	}
}
