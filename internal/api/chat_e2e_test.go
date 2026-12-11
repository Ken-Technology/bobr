// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// TestOpenAIChatEndToEnd is acceptance step 3: a request shaped like the official OpenAI Python client's,
// through bobr to fake-a, answered with the X-Bobr headers, and one ledger row read through the CLI.
func TestOpenAIChatEndToEnd(t *testing.T) {
	srv := servertest.Start(t)
	// Another program on the machine may still poll a port the system just gave fake-a, such as a test's bobr
	// that checked its port was free, closed it and asks GET /healthz while it migrates. fake-a answers only under
	// a path of its own, so such a request lands in its Strays and never in the Requests this test counts.
	fakeA := fakevendor.StartIsolated(t)
	srv.RegisterSlice(t, fakeA, nil)
	strayProbe(t, fakeA)
	if len(fakeA.Strays()) == 0 {
		t.Fatal("the stray probe did not reach fake-a's port")
	}

	req, err := http.NewRequest("POST", srv.URL+"/v1/chat/completions",
		strings.NewReader(`{"messages":[{"role":"user","content":"Say hi"}],"model":"small-1"}`))
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range map[string]string{
		"Authorization":               "Bearer " + srv.AdminKey,
		"Content-Type":                "application/json",
		"Accept":                      "application/json",
		"User-Agent":                  "OpenAI/Python 1.99.9",
		"X-Stainless-Lang":            "python",
		"X-Stainless-Package-Version": "1.99.9",
		"X-Stainless-OS":              "Linux",
		"X-Stainless-Arch":            "x64",
		"X-Stainless-Runtime":         "CPython",
		"X-Stainless-Runtime-Version": "3.12.7",
		"X-Stainless-Async":           "false",
		"X-Stainless-Retry-Count":     "0",
		"X-Stainless-Read-Timeout":    "600",
		"X-Bobr-Operation":            "support.reply",
	} {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d: %s", resp.StatusCode, raw)
	}

	// The headers name the vendor, the model and the variant, and carry a cost.
	for h, want := range map[string]string{
		core.HeaderVendor: "fake-a", core.HeaderModel: "small-1", core.HeaderVariant: "default", core.HeaderCache: "off",
	} {
		if got := resp.Header.Get(h); got != want {
			t.Errorf("%s = %q, want %q", h, got, want)
		}
	}
	callID := resp.Header.Get(core.HeaderCallID)
	if callID == "" || resp.Header.Get(core.HeaderFellBack) != "" {
		t.Errorf("call id %q, fell back %q", callID, resp.Header.Get(core.HeaderFellBack))
	}
	if cost, err := strconv.ParseFloat(resp.Header.Get(core.HeaderCost), 64); err != nil || cost <= 0 {
		t.Errorf("%s = %q", core.HeaderCost, resp.Header.Get(core.HeaderCost))
	}

	// The body has every field the official client reads.
	var out struct {
		ID      string `json:"id"`
		Object  string `json:"object"`
		Created int64  `json:"created"`
		Model   string `json:"model"`
		Choices []struct {
			Index   int `json:"index"`
			Message struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
			TotalTokens      int `json:"total_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("body: %v\n%s", err, raw)
	}
	if out.ID == "" || out.Object != "chat.completion" || out.Created == 0 || out.Model != "small-1" || len(out.Choices) != 1 {
		t.Fatalf("body = %s", raw)
	}
	c := out.Choices[0]
	if c.Message.Role != "assistant" || c.Message.Content != "Hello from the fake vendor." || c.FinishReason != "stop" {
		t.Fatalf("choice = %+v", c)
	}
	if out.Usage.PromptTokens != 12 || out.Usage.CompletionTokens != 5 || out.Usage.TotalTokens != 17 {
		t.Fatalf("usage = %+v", out.Usage)
	}

	// The vendor got the operation's config and fake-a's key.
	got := fakeA.Requests()
	if len(got) != 1 || got[0].Path != "/v1/chat/completions" || got[0].Header.Get("Authorization") != "Bearer sk-fake-a" {
		t.Fatalf("vendor requests = %+v", got)
	}
	var sent map[string]any
	if err := json.Unmarshal(got[0].Body, &sent); err != nil {
		t.Fatal(err)
	}
	if sent["model"] != "small-1" || sent["max_tokens"] != float64(512) || sent["reasoning_effort"] != "low" {
		t.Fatalf("vendor body = %s", got[0].Body)
	}
	if _, ok := sent["stream"]; ok {
		t.Fatalf("vendor body asks for a stream: %s", got[0].Body)
	}

	// One ledger row, read as acceptance step 3 reads it.
	var list struct {
		Calls []core.CallRow `json:"calls"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "calls", "list", "--op", "support.reply", "--json")), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Calls) != 1 {
		t.Fatalf("calls = %+v", list.Calls)
	}
	row := list.Calls[0]
	// The first attempt's row id is the call id, so GET /admin/v1/calls/<X-Bobr-Call-Id> finds it.
	// The capture writer keeps the texts, so the row says has_capture true.
	if row.ID != callID || row.ErrorMessage != "" || !row.HasCapture {
		t.Fatalf("row id %q, error message %q, has capture %v; call id %q", row.ID, row.ErrorMessage, row.HasCapture, callID)
	}
	if row.CallID != callID || row.Attempt != 1 || row.Status != "ok" || row.Vendor != "fake-a" || row.VendorModel != "small-1" ||
		row.Model != "small-1" || row.Variant != "default" || row.Group != "support" || row.Type != core.TypeChat {
		t.Fatalf("row = %+v", row)
	}
	if row.Usage.InputTokens != 12 || row.Usage.OutputTokens != 5 {
		t.Fatalf("row usage = %+v", row.Usage)
	}
	if row.CostSource != core.CostPriceTable || math.Abs(row.CostUSD-0.000022) > 1e-12 {
		t.Fatalf("row cost = %v %s", row.CostUSD, row.CostSource)
	}
	if row.ThinkingAsked != core.ThinkingLow || row.ThinkingSent != core.ThinkingLow || !row.Trusted || row.Source != "gateway" || row.CacheStatus != "off" {
		t.Fatalf("row = %+v", row)
	}
}

// strayProbe sends GET /healthz to the root of v's host and port, as another program on the machine does when
// the system gives v a port that program's server held or was about to bind.
func strayProbe(t *testing.T, v *fakevendor.Vendor) {
	t.Helper()
	u, err := url.Parse(v.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.Get("http://" + u.Host + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
}
