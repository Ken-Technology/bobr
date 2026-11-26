// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package promptcache

import (
	"context"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// DefaultTokensPerByte is the ratio of an operation and model with no data yet (spec 4.1).
const DefaultTokensPerByte = 0.25

// The bounds a learned ratio is clamped to, so one odd row cannot make a prediction absurd.
const (
	minTokensPerByte = 0.02
	maxTokensPerByte = 2
)

// Ratios are tokens per fingerprinted byte, per operation and vendor model. The zero Ratios answers the default.
type Ratios struct {
	m map[ratioKey]float64
}

type ratioKey struct{ operation, model string }

// LoadRatios reads a project's ratios from the ledger since a time: the prompt tokens the vendor reported
// over the prompt bytes fingerprinted, for each operation and vendor model with both above 0.
func LoadRatios(ctx context.Context, st interface {
	PromptTokenRatios(ctx context.Context, project string, since time.Time) ([]core.PromptTokenRatio, error)
}, project string, since time.Time) (Ratios, error) {
	rows, err := st.PromptTokenRatios(ctx, project, since)
	if err != nil {
		return Ratios{}, err
	}
	r := Ratios{m: make(map[ratioKey]float64, len(rows))}
	for _, row := range rows {
		if row.PromptBytes <= 0 || row.PromptTokens <= 0 {
			continue
		}
		ratio := float64(row.PromptTokens) / float64(row.PromptBytes)
		r.m[ratioKey{row.Operation, row.Model}] = min(max(ratio, minTokensPerByte), maxTokensPerByte)
	}
	return r, nil
}

// TokensPerByte is the ratio of an operation and vendor model, DefaultTokensPerByte when unknown.
func (r Ratios) TokensPerByte(operation, vendorModel string) float64 {
	if v, ok := r.m[ratioKey{operation, vendorModel}]; ok {
		return v
	}
	return DefaultTokensPerByte
}
