// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import (
	"context"
	"runtime"
	"testing"
	"weak"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
)

// keepingAdmitter answers a Settle that reads its input's call id, so Go keeps the whole input alive with it,
// as the budget admitter's Settle does. It notes the max tokens of the request it was asked with.
type keepingAdmitter struct {
	maxTokens *int
	settled   *string
}

func (k keepingAdmitter) Admit(_ context.Context, in core.AdmitInput) core.Admission {
	if in.Request != nil {
		*k.maxTokens = in.Request.MaxTokens
	}
	return core.Admission{Settle: func(float64) { *k.settled = in.CallID }}
}

// The admitter borrows a row's request for the time of Admit only: an admission whose Settle keeps its input,
// which the book holds for the vendor's window, does not keep the row's text in memory. A security and cost
// rule.
func TestAdmitRowLendsRequest(t *testing.T) {
	var maxTokens int
	var settled string
	tk := prepTick(t, func(p *api.Parts) { p.Admitter = keepingAdmitter{maxTokens: &maxTokens, settled: &settled} })
	job := &core.BatchJob{ID: core.NewID(), Project: "p1", Operation: "support.reply"}
	p := prepared{Row: core.BatchRow{ID: core.NewID(), Seq: 1, EstInputTokens: 12},
		Item: core.BatchItem{CustomID: "r1-1", Type: core.TypeChat, Request: callerRequest("text of the row")}}
	text := weak.Make(p.Item.Request)

	adm := admitRow(context.Background(), tk, job, prepResolved(), prepTarget(), core.VendorBatch{}, p)
	if maxTokens != 9999 {
		t.Fatalf("the admitter was asked with max tokens %d, want the request's 9999", maxTokens)
	}
	p = prepared{}
	runtime.GC()
	runtime.GC()
	if text.Value() != nil {
		t.Fatal("the admission's Settle keeps the row's request in memory")
	}
	adm.Settle(0)
	if settled == "" {
		t.Fatal("the admission's Settle did not run")
	}
}
