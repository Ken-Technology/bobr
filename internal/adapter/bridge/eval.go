// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package bridge serves a type through a chat model (Target.Via "chat").
package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Evaluate serves an evaluation through the chat model of t, with ad's Chat. It sends one chat request built
// from the eval/v1 template, asks for JSON that follows a schema built from the questions, and checks the
// answer with core.CheckEval. The answer's usage is the chat usage, with the fact bridge = eval/v1: the
// model's chat price bills it. A refused answer is bad_output and still carries that usage, so the attempt's
// row keeps the tokens the vendor billed.
func Evaluate(ctx context.Context, ad core.Adapter, t core.Target, req *core.EvalRequest) (*core.EvalResponse, error) {
	chat, err := EvalChat(req)
	if err != nil {
		return nil, &core.VendorError{Kind: core.ErrBadRequest, Message: "bobr: the evaluation schema could not be built: " + err.Error()}
	}
	chat.Temperature = temperature(t)
	resp, err := ad.Chat(ctx, t, chat)
	if err != nil {
		if resp == nil {
			return nil, err
		}
		return &core.EvalResponse{Usage: bridgeUsage(resp.Usage)}, err
	}
	if resp == nil {
		return nil, errors.New("the chat adapter returned no answer")
	}
	usage := bridgeUsage(resp.Usage)
	if resp.FinishReason == "length" {
		return &core.EvalResponse{Usage: usage}, badOutput("the model's answer was cut at its token limit; send fewer items or questions per call")
	}

	verdicts, err := decodeVerdicts(answerText(resp.Content))
	if err != nil {
		return &core.EvalResponse{Usage: usage}, badOutput("the model's answer is not the verdicts JSON: " + err.Error())
	}
	fillScores(req, verdicts)
	out := &core.EvalResponse{Verdicts: verdicts, Usage: usage, ProbabilitySource: core.ProbabilityStated}
	if err := core.CheckEval(req, out); err != nil {
		return out, badOutput(err.Error())
	}
	return out, nil
}

// EvalChat is the chat request Evaluate sends for req, before the target's temperature: the eval/v1 template's
// system prompt and user message, and the verdicts schema built from the questions. The pipeline estimates its input
// for a via chat entry's max_input_tokens. An error when the schema cannot be built.
func EvalChat(req *core.EvalRequest) (*core.Request, error) {
	system, user := evalPrompt(req)
	schema, err := evalSchema(req)
	if err != nil {
		return nil, err
	}
	return &core.Request{
		System:         []core.ContentPart{{Type: core.PartText, Text: system}},
		Messages:       []core.Message{{Role: core.RoleUser, Content: user}},
		ResponseFormat: &core.ResponseFormat{Type: "json_schema", Name: "verdicts", Schema: schema},
	}, nil
}

// temperature is the temperature a bridge sends to t: 0, or none when the model takes no temperature.
func temperature(t core.Target) *float64 {
	if t.NoTemperature {
		return nil
	}
	zero := 0.0
	return &zero
}

// badOutput is the error of an answer bobr refuses: the vendor answered 200 and billed it.
func badOutput(msg string) error {
	return &core.VendorError{Kind: core.ErrBadOutput, HTTPStatus: 200, Message: "bobr: " + msg}
}

// bridgeUsage is u with the fact bridge = EvalTemplate, on a copy of its facts.
func bridgeUsage(u core.Usage) core.Usage {
	facts := maps.Clone(u.Facts)
	if facts == nil {
		facts = map[string]string{}
	}
	facts[core.FactBridge] = EvalTemplate
	u.Facts = facts
	return u
}

// answerText is the text parts of an answer, joined and trimmed, without a Markdown code fence around the
// whole of it (a first line of ``` or ```json and a last line of ```).
func answerText(content []core.ContentPart) string {
	var b strings.Builder
	for _, p := range content {
		if p.Type == core.PartText {
			b.WriteString(p.Text)
		}
	}
	s := strings.TrimSpace(b.String())
	if !strings.HasPrefix(s, "```") || !strings.HasSuffix(s, "```") {
		return s
	}
	nl := strings.IndexByte(s, '\n')
	if nl < 0 {
		return s
	}
	if lang := strings.TrimSpace(s[3:nl]); lang != "" && !strings.EqualFold(lang, "json") {
		return s
	}
	return strings.TrimSpace(s[nl+1 : len(s)-3])
}

// decodeVerdicts reads the answer strictly: one JSON object with the canonical names only, nothing after it.
func decodeVerdicts(text string) ([]core.EvalVerdict, error) {
	var v struct {
		Verdicts []core.EvalVerdict `json:"verdicts"`
	}
	dec := json.NewDecoder(strings.NewReader(text))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&v); err != nil {
		if err == io.EOF {
			return nil, errors.New("the answer is empty")
		}
		return nil, err
	}
	if dec.Decode(&json.RawMessage{}) != io.EOF {
		return nil, errors.New("data after the JSON object")
	}
	return v.Verdicts, nil
}

// fillScores sets each score answer's score to its level's index, when it has a level and no score. An
// unknown level is left for CheckEval to refuse.
func fillScores(req *core.EvalRequest, verdicts []core.EvalVerdict) {
	levels := make(map[string][]string, len(req.Questions))
	for _, q := range req.Questions {
		if q.Kind == core.EvalScore {
			levels[q.ID] = q.Levels
		}
	}
	for i := range verdicts {
		for k := range verdicts[i].Answers {
			a := &verdicts[i].Answers[k]
			ls, ok := levels[a.Question]
			if !ok || a.Kind != core.EvalScore || a.Level == "" || a.Score != nil {
				continue
			}
			if at := slices.Index(ls, a.Level); at >= 0 {
				score := float64(at)
				a.Score = &score
			}
		}
	}
}
