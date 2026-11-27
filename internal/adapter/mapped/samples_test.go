// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package mapped

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// judgeX is the judge-x spec of testdata/judgex.json.
func judgeX(t *testing.T) core.VendorSpec {
	t.Helper()
	raw, err := os.ReadFile("testdata/judgex.json")
	if err != nil {
		t.Fatal(err)
	}
	var spec core.VendorSpec
	if err := decodeStrictBytes(raw, &spec); err != nil {
		t.Fatal(err)
	}
	return spec
}

// withMapping is spec with the evaluation mapping changed by f.
func withMapping(spec core.VendorSpec, f func(m *core.Mapping)) core.VendorSpec {
	m := spec.Mapping[core.TypeEvaluation]
	f(&m)
	spec.Mapping = map[core.OperationType]core.Mapping{core.TypeEvaluation: m}
	return spec
}

func TestCheckAcceptsJudgeX(t *testing.T) {
	spec := judgeX(t)
	if err := check(spec); err != nil {
		t.Fatalf("check: %v", err)
	}
	// Through core's own validation too, as a vendor write runs it.
	raw, _ := json.Marshal(spec)
	if _, err := core.DecodeSpec(core.KindVendor, raw); err != nil {
		t.Fatalf("DecodeSpec: %v", err)
	}
}

func TestCheckNamesFieldAndSample(t *testing.T) {
	spec := withMapping(judgeX(t), func(m *core.Mapping) {
		m.Response = strings.ReplaceAll(m.Response, "resp.body.results", "resp.body.result")
	})
	err := check(spec)
	if err == nil || !strings.Contains(err.Error(), "mapping.evaluation.response: sample 1: no such key: result") {
		t.Fatalf("check: %v", err)
	}
	raw, _ := json.Marshal(spec)
	_, err = core.DecodeSpec(core.KindVendor, raw)
	if err == nil || !strings.Contains(err.Error(), "mapping.evaluation.response: sample 1:") {
		t.Fatalf("DecodeSpec: %v", err)
	}
}

func TestCheckRunsTheTypeCheck(t *testing.T) {
	spec := withMapping(judgeX(t), func(m *core.Mapping) {
		m.Response = `{"verdicts": [{"item": "a", "answers": [{"question": "q1", "kind": "boolean", "boolean": true}]}]}`
	})
	spec.Samples[0].Request = json.RawMessage(`{"items": [{"id": "a", "text": "hello"}, {"id": "b", "text": "bye"}],
		"questions": [{"id": "q1", "kind": "boolean", "instructions": "Is it a greeting?"}]}`)
	spec.Samples[0].Response = json.RawMessage(`{"results": [], "billing": {"credits": 2}}`)
	err := check(spec)
	if err == nil || !strings.Contains(err.Error(), "mapping.evaluation.response: sample 1: item 2 question 1 has no answer") {
		t.Fatalf("check: %v", err)
	}
}

func TestCheckUsageOptional(t *testing.T) {
	spec := withMapping(judgeX(t), func(m *core.Mapping) {
		m.Usage = ""
		m.Response = strings.TrimSuffix(m.Response, "}") + `, "usage": {"units": 3.0, "unit_kind": "vendor_unit"}}`
	})
	if err := check(spec); err != nil {
		t.Fatalf("check: %v", err)
	}
	res, err := RunSamples(context.Background(), spec, core.TypeEvaluation)
	if err != nil || len(res) != 1 || !res[0].Passed {
		t.Fatalf("RunSamples: %+v %v", res, err)
	}
	if u := res[0].Usage; u == nil || u.Units != 3 || u.UnitKind != core.UnitVendorUnit {
		t.Fatalf("usage %+v", res[0].Usage)
	}
	var answer core.EvalResponse
	if err := json.Unmarshal(res[0].Answer, &answer); err != nil || answer.Usage.Units != 3 {
		t.Fatalf("answer %s: %v", res[0].Answer, err)
	}

	// With no usage anywhere, the usage is zero.
	spec = withMapping(judgeX(t), func(m *core.Mapping) { m.Usage = "" })
	res, err = RunSamples(context.Background(), spec, "")
	if u := res[0].Usage; err != nil || !res[0].Passed || u.Units != 0 || u.UnitKind != "" || u.InputTokens != 0 {
		t.Fatalf("no usage: %+v %v", res, err)
	}
}

func TestCheckRefusesUnservedTypes(t *testing.T) {
	spec := judgeX(t)
	spec.Mapping[core.TypeSpeech] = core.Mapping{Path: "/speak", Request: `{}`, Response: `{}`}
	spec.Samples = append(spec.Samples, core.Sample{Type: core.TypeSpeech, Request: json.RawMessage(`{"input": "hi"}`),
		Response: json.RawMessage(`{}`)})
	err := check(spec)
	if err == nil || !strings.Contains(err.Error(), "mapping.speech: speech needs a wire vendor or a built-in adapter") {
		t.Fatalf("check: %v", err)
	}
	if got := served(spec); !slices.Equal(got, []core.OperationType{core.TypeEvaluation}) {
		t.Fatalf("served %v", got)
	}
}

func TestCheckErrorMappingKinds(t *testing.T) {
	limited := core.Sample{Type: core.TypeEvaluation, Status: 429,
		Request:  json.RawMessage(`{"items": [{"id": "a", "text": "x"}], "questions": [{"id": "q1", "kind": "boolean", "instructions": "?"}]}`),
		Response: json.RawMessage(`{"error": "slow down"}`)}

	spec := withMapping(judgeX(t), func(m *core.Mapping) { m.Error = `resp.status == 429 ? "rate_limit" : ""` })
	spec.Samples = append(spec.Samples, limited)
	if err := check(spec); err != nil {
		t.Fatalf("rate_limit: %v", err)
	}
	res, _ := RunSamples(context.Background(), spec, core.TypeEvaluation)
	if len(res) != 2 || !res[1].Passed || res[1].ErrorKind != "rate_limit" || res[1].Answer != nil {
		t.Fatalf("rate_limit result %+v", res)
	}

	spec = withMapping(judgeX(t), func(m *core.Mapping) { m.Error = `resp.status == 429 ? "budget" : ""` })
	spec.Samples = append(spec.Samples, limited)
	err := check(spec)
	if err == nil || !strings.Contains(err.Error(), `mapping.evaluation.error: sample 2: gave "budget", which is not a kind a vendor may name`) {
		t.Fatalf("budget: %v", err)
	}

	// With no error mapping, the kind is the standard table's.
	spec = judgeX(t)
	spec.Samples = append(spec.Samples, limited)
	res, _ = RunSamples(context.Background(), spec, core.TypeEvaluation)
	if !res[1].Passed || res[1].ErrorKind != "rate_limit" {
		t.Fatalf("table result %+v", res[1])
	}
}

func TestRunSamplesReportsEach(t *testing.T) {
	spec := judgeX(t)
	bad := spec.Samples[0]
	bad.Response = json.RawMessage(`{"results": [{"ref": "a", "name": "q1", "p": 0.8}], "billing": {}}`)
	spec.Samples = append(spec.Samples, bad)
	res, err := RunSamples(context.Background(), spec, core.TypeEvaluation)
	if err != nil || len(res) != 2 {
		t.Fatalf("RunSamples: %+v %v", res, err)
	}
	if res[0].Index != 1 || res[1].Index != 2 || !res[0].Passed || res[1].Passed {
		t.Fatalf("results %+v", res)
	}
	var first struct {
		Request struct {
			Subjects []struct {
				Ref string `json:"ref"`
			} `json:"subjects"`
		} `json:"request"`
		Answer struct {
			Verdicts []struct {
				Answers []struct {
					Boolean bool `json:"boolean"`
				} `json:"answers"`
			} `json:"verdicts"`
		} `json:"answer"`
	}
	raw, _ := json.Marshal(res[0])
	if err := json.Unmarshal(raw, &first); err != nil || first.Request.Subjects[0].Ref != "a" ||
		!first.Answer.Verdicts[0].Answers[0].Boolean {
		t.Fatalf("first result %s: %v", raw, err)
	}
	if !strings.HasPrefix(res[1].Error, "mapping.evaluation.usage: sample 2: no such key: credits") || res[1].ErrorKind != "" {
		t.Fatalf("second result %+v", res[1])
	}

	if _, err := RunSamples(context.Background(), spec, core.TypeChat); err == nil || !strings.Contains(err.Error(), "no sample of type chat") {
		t.Fatalf("no sample of the type: %v", err)
	}
	spec.Adapter = "openai"
	if _, err := RunSamples(context.Background(), spec, ""); err == nil {
		t.Fatal("an openai spec ran")
	}
}

// A sample shows an answer only when the response mapping built one: a mapping that fails or gives what does not
// decode shows none, one that decodes and fails the type's check shows it. The usage is kept in every case.
func TestRunSamplesShowsOnlyABuiltAnswer(t *testing.T) {
	response := judgeX(t).Mapping[core.TypeEvaluation].Response
	for _, c := range []struct {
		name, response, err string
		answer              bool
	}{
		{"mapping fails", strings.ReplaceAll(response, "resp.body.results", "resp.body.result"), "no such key: result", false},
		{"does not decode", `{"verdicts": [], "score": 1.0}`, "the answer does not decode", false},
		{"check fails", `{"verdicts": []}`, "has no answer", true},
	} {
		spec := withMapping(judgeX(t), func(m *core.Mapping) { m.Response = c.response })
		res, err := RunSamples(context.Background(), spec, core.TypeEvaluation)
		if err != nil || len(res) != 1 || res[0].Passed ||
			!strings.HasPrefix(res[0].Error, "mapping.evaluation.response: sample 1: ") || !strings.Contains(res[0].Error, c.err) {
			t.Fatalf("%s: %+v %v", c.name, res, err)
		}
		if got := res[0].Answer != nil; got != c.answer {
			t.Errorf("%s: answer %s, want one: %v", c.name, res[0].Answer, c.answer)
		}
		if u := res[0].Usage; u == nil || u.Units != 1 || u.UnitKind != core.UnitVendorUnit {
			t.Errorf("%s: usage %+v", c.name, res[0].Usage)
		}
	}

	// A failed usage mapping shows no answer either, and a zero usage.
	spec := withMapping(judgeX(t), func(m *core.Mapping) { m.Usage = `{"units": double(resp.body.billing.credit)}` })
	res, err := RunSamples(context.Background(), spec, core.TypeEvaluation)
	if err != nil || len(res) != 1 || res[0].Passed || res[0].Answer != nil || res[0].Usage == nil || res[0].Usage.Units != 0 ||
		!strings.HasPrefix(res[0].Error, "mapping.evaluation.usage: sample 1: ") {
		t.Fatalf("usage fails: %+v %v", res, err)
	}
}

func TestServedIsTheMappingKeys(t *testing.T) {
	spec := core.VendorSpec{Adapter: core.AdapterMapped, Mapping: map[core.OperationType]core.Mapping{
		core.TypeRerank: {}, core.TypeChat: {}, core.TypeOCR: {}, core.TypeEvaluation: {},
	}}
	want := []core.OperationType{core.TypeChat, core.TypeEvaluation, core.TypeOCR, core.TypeRerank}
	if got := served(spec); !slices.Equal(got, want) {
		t.Fatalf("served %v, want %v", got, want)
	}
	if got := core.ServedTypes(spec); !slices.Equal(got, want) {
		t.Fatalf("core.ServedTypes %v, want %v", got, want)
	}
}
