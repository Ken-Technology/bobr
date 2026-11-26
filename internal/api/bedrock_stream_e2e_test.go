// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// The only AWS credentials in tests are AWS's published examples.
const bedrockStreamSecret = "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"

// bedrockStreamCall is acceptance step 25's call.
const bedrockStreamCall = `{"model":"any","stream":true,"messages":[{"role":"user","content":"hi"}]}`

// bedrockStreamSetup starts bobr with acceptance step 2 (RegisterSlice: fake-a, group support), and a fake
// vendor that checks SigV4 with the AWS example key, registered as fake-br (adapter bedrock, auth aws_sigv4,
// region us-east-1) with its key; model claude-br on tiers, at 3 and 15 USD per million tokens; operation
// support.bedrock on claude-br.
func bedrockStreamSetup(t *testing.T, tiers ...string) (*servertest.Server, *fakevendor.Vendor, *fakevendor.Vendor) {
	t.Helper()
	srv := servertest.Start(t)
	fakeA, fakeBR := fakevendor.Start(t), fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, nil)
	fakeBR.Key = "AKIDEXAMPLE:" + bedrockStreamSecret
	model := []string{"model", "add", "claude-br", "--price-input", "3", "--price-output", "15"}
	for _, tier := range tiers {
		model = append(model, "--tier", tier)
	}
	for _, args := range [][]string{
		{"vendor", "add", "fake-br", "--adapter", "bedrock", "--auth", "aws_sigv4", "--region", "us-east-1", "--base-url", fakeBR.URL},
		{"vendor", "key", "set", "fake-br", "--value", `{"access_key_id":"AKIDEXAMPLE","secret_access_key":"` + bedrockStreamSecret + `"}`},
		model,
		{"op", "add", "support.bedrock", "--group", "support", "--model", "claude-br"},
	} {
		srv.MustCLI(t, args...)
	}
	return srv, fakeA, fakeBR
}

// TestBedrockStreamEndToEnd is acceptance step 25: a streamed chat call runs through the bedrock adapter's
// ConverseStream to the fake vendor, signed with SigV4, and the row has the usage of the metadata event.
func TestBedrockStreamEndToEnd(t *testing.T) {
	srv, _, fakeBR := bedrockStreamSetup(t, "fake-br=anthropic.claude-x-v1:0")
	resp := streamPostWith(t, srv, bedrockStreamCall, core.HeaderOperation, "support.bedrock")
	events := streamEvents(t, resp)
	text, finish, _ := streamText(t, events)
	if text != "hello" || finish != "stop" || !slices.Equal(events[len(events)-2:], []string{"[DONE]", "EOF"}) {
		t.Fatalf("text %q, finish %q, events %q", text, finish, events)
	}
	reqs := fakeBR.Requests()
	last := reqs[len(reqs)-1]
	// The fake logs the decoded path; TestBedrockStreamRequest checks the escaped %3A form on the wire.
	if last.Method != "POST" || last.Path != "/model/anthropic.claude-x-v1:0/converse-stream" {
		t.Errorf("the fake got %s %s", last.Method, last.Path)
	}
	authz := last.Header.Get("Authorization")
	if !strings.HasPrefix(authz, "AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/") || !strings.Contains(authz, "/us-east-1/bedrock/aws4_request") ||
		strings.Contains(authz, "EXAMPLEKEY") || strings.Contains(string(last.Body), "EXAMPLEKEY") {
		t.Errorf("the fake got Authorization %q", authz)
	}
	row := oneRow(t, srv, resp)
	if !row.Stream || row.Status != "ok" || row.Vendor != "fake-br" || row.Usage.InputTokens != 12 || row.Usage.OutputTokens != 5 {
		t.Fatalf("row = %+v", row)
	}
}

// A Bedrock vendor throttled before its first frame falls back to the next tier.
func TestBedrockStreamFallsBackBeforeFirstFrame(t *testing.T) {
	srv, fakeA, fakeBR := bedrockStreamSetup(t, "fake-br=anthropic.claude-x-v1:0", "fake-a=small-1")
	fakeBR.Script(fakevendor.Reply{Status: http.StatusTooManyRequests,
		Body: `{"__type":"com.amazon.coral.availability#ThrottlingException","message":"Too many requests, please wait before trying again."}`})
	resp := streamPostWith(t, srv, bedrockStreamCall, core.HeaderOperation, "support.bedrock")
	if resp.Header.Get(core.HeaderVendor) != "fake-a" || resp.Header.Get(core.HeaderFellBack) != "true" {
		t.Fatalf("headers = %v", resp.Header)
	}
	events := streamEvents(t, resp)
	if text, _, _ := streamText(t, events); text != "Hello from the fake vendor." || events[len(events)-2] != "[DONE]" {
		t.Fatalf("events %q", events)
	}
	rows := streamRows(t, srv, resp)
	if len(rows) != 2 || rows[0].Vendor != "fake-br" || rows[0].Status != "error" || rows[0].ErrorKind != core.ErrRateLimit ||
		rows[0].HTTPStatus != http.StatusTooManyRequests || rows[1].Vendor != "fake-a" || rows[1].Status != "ok" || !rows[1].Stream {
		t.Fatalf("rows = %+v", rows)
	}
	if len(fakeBR.Requests()) != 1 || len(fakeA.Requests()) != 1 {
		t.Errorf("fake-br got %d requests, fake-a %d", len(fakeBR.Requests()), len(fakeA.Requests()))
	}
}
