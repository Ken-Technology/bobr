// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"context"
	"encoding/json"
)

// An evaluation is a general operation: a list of items, a list of questions, and one verdict per (item,
// question) pair. POST /v1/evaluations serves it; bobr checks every answer before it accepts the attempt.

// Evaluator is an adapter that answers evaluation calls.
type Evaluator interface {
	Evaluate(ctx context.Context, t Target, req *EvalRequest) (*EvalResponse, error)
}

// EvalEncoder is an Evaluator that can build the request body its Evaluate would send at t, without sending it: what
// a route entry's max_input_tokens checks an evaluation call against before routing. An error means it cannot say,
// and the entry stays in the route.
type EvalEncoder interface {
	EncodeEval(ctx context.Context, t Target, req *EvalRequest) ([]byte, error)
}

// The question kinds.
const (
	EvalBoolean = "boolean"
	EvalChoice  = "choice"
	EvalScore   = "score"
)

// The sources of an answer's probabilities, for VerdictRow.Source.
const (
	ProbabilityVendor = "vendor" // the vendor computed them
	ProbabilityStated = "stated" // a chat model stated them through the bridge
)

// Limits of one evaluation call.
const (
	MaxEvalItems     = 100
	MaxEvalQuestions = 32
	MaxEvalPairs     = 1000
	MaxEvalIDLen     = 128 // characters of an item or question id
	MaxEvalOptions   = 32  // options of a choice, levels of a score
)

// EvalItem is one thing to judge: exactly one of Text, JSON and Parts.
type EvalItem struct {
	ID    string          `json:"id"`
	Text  string          `json:"text,omitempty"`
	JSON  json.RawMessage `json:"json,omitempty"`
	Parts []ContentPart   `json:"parts,omitempty"` // text and image parts
}

// EvalQuestion is one question every item is judged on.
type EvalQuestion struct {
	ID           string   `json:"id"`
	Kind         string   `json:"kind"` // boolean, choice or score
	Instructions string   `json:"instructions"`
	Options      []string `json:"options,omitempty"` // choice
	Levels       []string `json:"levels,omitempty"`  // score, lowest first
	Criteria     string   `json:"criteria,omitempty"`
}

// EvalRequest is the canonical evaluation request.
type EvalRequest struct {
	Items        []EvalItem      `json:"items"`
	Questions    []EvalQuestion  `json:"questions"`
	Context      string          `json:"context,omitempty"`
	AllowAbstain bool            `json:"allow_abstain,omitempty"`
	Extra        json.RawMessage `json:"extra,omitempty"` // passed to wire and mapped vendors as it is
}

// EvalAnswer is one verdict on one question. Each kind has its own typed fields.
type EvalAnswer struct {
	Question      string             `json:"question"`
	Kind          string             `json:"kind"`
	Boolean       *bool              `json:"boolean,omitempty"`
	Probability   *float64           `json:"probability,omitempty"` // boolean: P(true)
	Choice        string             `json:"choice,omitempty"`
	Probabilities map[string]float64 `json:"probabilities,omitempty"` // choice: over the options; score: over the levels
	Confidence    *float64           `json:"confidence,omitempty"`    // choice: P(chosen)
	Score         *float64           `json:"score,omitempty"`         // score: the expected level index, 0 is the first
	Level         string             `json:"level,omitempty"`         // score: the most likely level
	Abstained     bool               `json:"abstained,omitempty"`
	Reason        string             `json:"reason,omitempty"` // back to the caller only, never into verdict rows
}

// EvalVerdict is the answers on one item.
type EvalVerdict struct {
	Item    string       `json:"item"`
	Answers []EvalAnswer `json:"answers"`
}

// EvalResponse is the canonical evaluation answer.
type EvalResponse struct {
	Verdicts []EvalVerdict `json:"verdicts"`
	Usage    Usage         `json:"usage"`
	// ProbabilitySource is ProbabilityVendor, or ProbabilityStated from the bridge. It is not sent;
	// it goes into the verdict rows. "" means vendor.
	ProbabilitySource string `json:"-"`
}
