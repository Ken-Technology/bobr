// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"io"
	"net/http"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

// TestBrokenStreamIsEstimated: an OpenAI-format vendor reports usage only in its last chunk, so a stream that
// breaks after its first chunks reports none, yet was billed. bobr counts it, and the row's cost is an estimate.
// A stream whose vendor sent usage keeps the vendor's counts.
func TestBrokenStreamIsEstimated(t *testing.T) {
	srv, fakeA := streamOneVendor(t)
	const prompt = `{"model":"small-1","stream":true,"stream_options":{"include_usage":true},` +
		`"messages":[{"role":"user","content":"Write three words about the sea, please."}]}`

	// Three chunks, then the connection drops: no finish chunk, no usage, no [DONE].
	fakeA.Script(fakevendor.Reply{Text: "waves salt foam and more", Stream: &fakevendor.StreamReply{BreakAfter: 3}})
	resp := streamPost(t, srv, prompt)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
	if _, err := io.ReadAll(resp.Body); err != nil {
		t.Fatal(err)
	}
	row := oneRow(t, srv, resp)
	// "Write three words about the sea, please." is 40 bytes: 10 tokens. "waves salt foam" is 15 bytes: 4 tokens.
	if row.Status != "error" || !row.Stream || row.Usage.InputTokens != 10 || row.Usage.OutputTokens != 4 ||
		!row.Usage.UnitsCounted || row.CostUSD <= 0 || row.CostSource != core.CostEstimate {
		t.Fatalf("row = %+v", row)
	}

	// The vendor sent its usage in a chunk before the break: its counts stay, and the cost is from the price table.
	const raw = "data: {\"id\":\"a1\",\"object\":\"chat.completion.chunk\",\"model\":\"small-1\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"waves\"},\"finish_reason\":null}],\"usage\":{\"prompt_tokens\":30,\"completion_tokens\":7,\"total_tokens\":37}}\n\n"
	fakeA.Script(fakevendor.Reply{Stream: &fakevendor.StreamReply{Raw: raw}})
	resp = streamPost(t, srv, prompt)
	if _, err := io.ReadAll(resp.Body); err != nil {
		t.Fatal(err)
	}
	row = oneRow(t, srv, resp)
	if row.Status != "error" || row.Usage.InputTokens != 30 || row.Usage.OutputTokens != 7 || row.Usage.UnitsCounted ||
		row.CostSource != core.CostPriceTable {
		t.Fatalf("row = %+v", row)
	}
}
