// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package promptcache

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

type fakeRatios struct {
	rows []core.PromptTokenRatio
	err  error
}

func (f fakeRatios) PromptTokenRatios(context.Context, string, time.Time) ([]core.PromptTokenRatio, error) {
	return f.rows, f.err
}

func TestRatios(t *testing.T) {
	st := fakeRatios{rows: []core.PromptTokenRatio{
		{Operation: "support.reply", Model: "small-1-2026", PromptBytes: 4000, PromptTokens: 1000},
		{Operation: "support.reply", Model: "large-1-2026", PromptBytes: 4000, PromptTokens: 1200},
		{Operation: "support.triage", Model: "small-1-2026", PromptBytes: 0, PromptTokens: 50},
		{Operation: "support.summary", Model: "small-1-2026", PromptBytes: 100, PromptTokens: 500},
		{Operation: "support.tiny", Model: "small-1-2026", PromptBytes: 10000, PromptTokens: 1},
	}}
	r, err := LoadRatios(context.Background(), st, "demo", fpT0)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		op, model string
		want      float64
	}{
		{"support.reply", "small-1-2026", 0.25},
		{"support.reply", "large-1-2026", 0.3},
		{"support.reply", "other-model", DefaultTokensPerByte},   // unknown pair
		{"support.triage", "small-1-2026", DefaultTokensPerByte}, // 0 bytes
		{"support.summary", "small-1-2026", 2},                   // 5, clamped
		{"support.tiny", "small-1-2026", 0.02},                   // 0.0001, clamped
	} {
		if got := r.TokensPerByte(c.op, c.model); got != c.want {
			t.Errorf("%s on %s: %v, want %v", c.op, c.model, got, c.want)
		}
	}
	if got := (Ratios{}).TokensPerByte("support.reply", "small-1-2026"); got != DefaultTokensPerByte {
		t.Errorf("the zero Ratios: %v, want %v", got, DefaultTokensPerByte)
	}
	if _, err := LoadRatios(context.Background(), fakeRatios{err: errors.New("down")}, "demo", fpT0); err == nil {
		t.Error("a store error is not returned")
	}
}
