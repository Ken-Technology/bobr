// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// The example specs of the evals contract, as JSON.
const (
	evRubric = `{"instructions":"Judge only the reply to the customer's last message.",` +
		`"criteria":[{"name":"helpful","question":"Does the reply answer what the customer asked?",` +
		`"choices":[{"key":"yes","score":1},{"key":"no","score":0}],"ordinal":false,"weight":1}],` +
		`"codes":[{"key":"invented_fact","description":"States something the input does not support"}],` +
		`"calibration":{"min_labels":30,"min_kappa":0.6,"double_label_share":0}}`
	evJudge = `{"rubric":"helpful","kind":"classify","model":"judge-1","thinking":"low","max_tokens":400,` +
		`"temperature":0,"reasoning":true,"template":""}`
	evSuite = `{"operation":"support.reply","dataset":"support-gold",` +
		`"scorers":[{"name":"non-empty","type":"regex","pattern":"\\S","required":true},{"name":"helpful","type":"judge","judge":"helpful"}],` +
		`"item_pass":0.5,"repeats":1,"cap_usd":0,` +
		`"gate":{"split":"holdout","max_drop":0.05,"min":0.5,"min_n":20,"max_grader_errors":0.1,"max_errors":0.1,` +
		`"max_cost_usd":0,"max_latency_ms":0,"sample":0,"seed":1},` +
		`"online":{"share":0.02,"every":"1h","label_per_day":5},"default":true,"promotes":[],"floor":0}`
)

var evSpecs = map[Kind]string{KindRubric: evRubric, KindJudge: evJudge, KindSuite: evSuite}

func TestDecodeEvalSpecs(t *testing.T) {
	want := map[Kind]any{
		KindRubric: &RubricSpec{
			Instructions: "Judge only the reply to the customer's last message.",
			Criteria: []Criterion{{Name: "helpful", Question: "Does the reply answer what the customer asked?",
				Choices: []Choice{{Key: "yes", Score: 1}, {Key: "no", Score: 0}}, Weight: 1}},
			Codes:       []Code{{Key: "invented_fact", Description: "States something the input does not support"}},
			Calibration: CalibrationBar{MinLabels: 30, MinKappa: f(0.6)},
		},
		KindJudge: &JudgeSpec{Rubric: "helpful", Kind: JudgeClassify, Model: "judge-1", Thinking: ThinkingLow, MaxTokens: 400,
			Temperature: f(0), Reasoning: true},
		KindSuite: &SuiteSpec{
			Operation: "support.reply", Dataset: "support-gold",
			Scorers: []ScorerSpec{
				{Name: "non-empty", Type: ScorerRegex, Pattern: `\S`, Required: true},
				{Name: "helpful", Type: ScorerJudge, Judge: "helpful"},
			},
			ItemPass: 0.5, Repeats: 1,
			Gate: GateSpec{Split: SplitHoldout, MaxDrop: 0.05, Min: f(0.5), MinN: 20, MaxGraderErrors: f(0.1), MaxErrors: f(0.1),
				Seed: 1},
			Online:   &OnlineSpec{Share: 0.02, Every: "1h", LabelPerDay: 5},
			Default:  true,
			Promotes: []string{},
		},
	}
	for kind, spec := range evSpecs {
		got, err := DecodeSpec(kind, json.RawMessage(spec))
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		if !reflect.DeepEqual(got, want[kind]) {
			t.Errorf("%s:\n got  %#v\n want %#v", kind, got, want[kind])
		}

		_, err = DecodeSpec(kind, json.RawMessage(`{"colour":1,`+spec[1:]))
		if err == nil || !strings.HasPrefix(err.Error(), "invalid "+string(kind)+" spec") {
			t.Errorf("%s with an unknown field: %v", kind, err)
		}
	}

	// The spot checks the contract names.
	r, _ := DecodeSpec(KindRubric, json.RawMessage(evRubric))
	if rs := r.(*RubricSpec); rs.Criteria[0].Choices[1].Key != "no" || rs.Calibration.MinKappaOrDefault() != 0.6 {
		t.Errorf("rubric: %+v", rs)
	}
	j, _ := DecodeSpec(KindJudge, json.RawMessage(evJudge))
	if js := j.(*JudgeSpec); js.Temperature == nil || *js.Temperature != 0 {
		t.Errorf("judge temperature: %v", js.Temperature)
	}
	s, _ := DecodeSpec(KindSuite, json.RawMessage(evSuite))
	if ss := s.(*SuiteSpec); !ss.Scorers[0].Required || *ss.Gate.MaxGraderErrors != 0.1 || ss.Online.Every != "1h" {
		t.Errorf("suite: %+v", ss)
	}
}

func TestNeedsAdminEvalKinds(t *testing.T) {
	for kind, spec := range evSpecs {
		after := json.RawMessage(spec)
		edited := json.RawMessage(strings.Replace(spec, "helpful", "helpful-2", 1))
		for _, c := range []struct {
			name          string
			before, after json.RawMessage
		}{{"create", nil, after}, {"same", after, after}, {"edit", after, edited}, {"delete", after, nil}} {
			if NeedsAdmin(kind, c.before, c.after) {
				t.Errorf("NeedsAdmin(%s) on %s = true, want false: a change key may write it", kind, c.name)
			}
		}
	}
}

func TestEvalKindsInLists(t *testing.T) {
	r, j, s := slices.Index(AllKinds, KindRubric), slices.Index(AllKinds, KindJudge), slices.Index(AllKinds, KindSuite)
	if r < 0 || j < r || s < j {
		t.Errorf("AllKinds %v: want rubric, judge, suite in that order", AllKinds)
	}
	for _, k := range []Kind{KindDataset, KindJudgeStatus} {
		if !slices.Contains(ChangeOnlyKinds, k) {
			t.Errorf("ChangeOnlyKinds %v has no %s", ChangeOnlyKinds, k)
		}
	}
}

// An imported output expires tests.imported_output_days after the import, and never when it is 0. With it absent,
// it follows tests.output_days when the project set it, and is kept when it did not.
func TestImportedOutputExpiry(t *testing.T) {
	now := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	zero, thirty := 0, 30
	for _, c := range []struct {
		ts   *TestSettings
		days int // 0: never
	}{
		{nil, 0},
		{&TestSettings{}, 0},
		{&TestSettings{RunCapUSD: 3}, 0},
		{&TestSettings{OutputDays: 7}, 7},
		{&TestSettings{OutputDays: 7, ImportedOutputDays: &zero}, 0},
		{&TestSettings{ImportedOutputDays: &zero}, 0},
		{&TestSettings{OutputDays: 7, ImportedOutputDays: &thirty}, 30},
		{&TestSettings{ImportedOutputDays: &thirty}, 30},
	} {
		got := c.ts.ImportedOutputExpiry(now)
		switch {
		case c.days == 0 && got != nil:
			t.Errorf("%+v: expires at %v, want never", c.ts, got)
		case c.days > 0 && (got == nil || !got.Equal(now.AddDate(0, 0, c.days))):
			t.Errorf("%+v: expires at %v, want %s", c.ts, got, now.AddDate(0, 0, c.days))
		}
	}
}

func TestEvalDefaults(t *testing.T) {
	var none *TestSettings
	zero, set := &TestSettings{}, &TestSettings{RunCapUSD: 1, DailyCapUSD: 2, PlaygroundDailyCapUSD: 3, OutputDays: 4}
	below := &TestSettings{RunCapUSD: -1, DailyCapUSD: -1, PlaygroundDailyCapUSD: -1, OutputDays: -1}
	for _, c := range []struct {
		name string
		got  []any
		want []any
	}{
		{"nil tests", []any{none.RunCapOrDefault(), none.DailyCapOrDefault(), none.PlaygroundDailyCapOrDefault(), none.OutputDaysOrDefault()},
			[]any{5.0, 50.0, 5.0, 90}},
		{"zero tests", []any{zero.RunCapOrDefault(), zero.DailyCapOrDefault(), zero.PlaygroundDailyCapOrDefault(), zero.OutputDaysOrDefault()},
			[]any{5.0, 50.0, 5.0, 90}},
		{"tests below 0", []any{below.RunCapOrDefault(), below.DailyCapOrDefault(), below.PlaygroundDailyCapOrDefault(), below.OutputDaysOrDefault()},
			[]any{5.0, 50.0, 5.0, 90}},
		{"set tests", []any{set.RunCapOrDefault(), set.DailyCapOrDefault(), set.PlaygroundDailyCapOrDefault(), set.OutputDaysOrDefault()},
			[]any{1.0, 2.0, 3.0, 4}},
		{"zero bar", []any{CalibrationBar{}.MinLabelsOrDefault(), CalibrationBar{}.MinKappaOrDefault()}, []any{30, 0.6}},
		{"bar below 0", []any{CalibrationBar{MinLabels: -1}.MinLabelsOrDefault()}, []any{30}},
		{"set bar", []any{CalibrationBar{MinLabels: 12, MinKappa: f(0)}.MinLabelsOrDefault(), CalibrationBar{MinKappa: f(0)}.MinKappaOrDefault()},
			[]any{12, 0.0}},
		{"zero suite", []any{(&SuiteSpec{}).ItemPassOrDefault(), (&SuiteSpec{}).RepeatsOrDefault(), (&SuiteSpec{Repeats: -1}).RepeatsOrDefault()},
			[]any{0.5, 1, 1}},
		{"set suite", []any{(&SuiteSpec{ItemPass: 0.8}).ItemPassOrDefault(), (&SuiteSpec{Repeats: 3}).RepeatsOrDefault()}, []any{0.8, 3}},
		{"labels dataset", []any{LabelsDataset("helpful")}, []any{"labels.helpful"}},
	} {
		if !reflect.DeepEqual(c.got, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, c.got, c.want)
		}
	}
}

func TestResultID(t *testing.T) {
	const run = "0190a8e2-0000-7000-8000-000000000001"
	id := ResultID(run, "case-1", "variant:concise", 2)
	// Worked out apart from this code: sha256 of the four parts, cut to 16 bytes, version 8, variant 10.
	if want := "6e87334b-8757-8521-b018-4a64b4904ae6"; id != want {
		t.Errorf("ResultID = %s, want %s", id, want)
	}
	if again := ResultID(run, "case-1", "variant:concise", 2); again != id {
		t.Errorf("ResultID is not stable: %s then %s", id, again)
	}
	if !ValidID(id) || id[14] != '8' || !strings.ContainsRune("89ab", rune(id[19])) {
		t.Errorf("ResultID %s: want a UUID of version 8 and variant 10", id)
	}
	for _, other := range []string{
		ResultID(run, "case-1", "variant:concise", 3),
		ResultID(run, "case-1", "variant:default", 2),
		ResultID(run, "case-2", "variant:concise", 2),
		ResultID("0190a8e2-0000-7000-8000-000000000002", "case-1", "variant:concise", 2),
	} {
		if other == id {
			t.Errorf("a different run, case, candidate or repeat gave the same id %s", id)
		}
	}
}

// evBox is a SecretBox for the tests: AES-GCM with a fixed key. It records the last aad it was given.
// (internal/secretbox imports core, so core's tests cannot import it.)
type evBox struct {
	aead    cipher.AEAD
	lastAAD *[]byte
}

func newEvBox(t *testing.T) evBox {
	t.Helper()
	block, err := aes.NewCipher(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	return evBox{aead: aead, lastAAD: new([]byte)}
}

func (b evBox) Seal(plaintext, aad []byte) ([]byte, error) {
	*b.lastAAD = slices.Clone(aad)
	nonce := make([]byte, b.aead.NonceSize())
	_, _ = rand.Read(nonce)
	return b.aead.Seal(nonce, nonce, plaintext, aad), nil
}

func (b evBox) Open(sealed, aad []byte) ([]byte, error) {
	*b.lastAAD = slices.Clone(aad)
	n := b.aead.NonceSize()
	if len(sealed) < n {
		return nil, errors.New("sealed text too short")
	}
	return b.aead.Open(nil, sealed[:n], sealed[n:], aad)
}

func TestEvalKeys(t *testing.T) {
	box := newEvBox(t)
	master := bytes.Repeat([]byte{0x42}, 32)
	k := NewEvalKeys(box, master)
	if !k.Ready() || (EvalKeys{}).Ready() {
		t.Fatalf("Ready: made %v, zero %v", k.Ready(), (EvalKeys{}).Ready())
	}

	secret := []byte("the customer's private order text")
	sealed, err := k.Seal("p1", FieldResultOutput, secret)
	if err != nil {
		t.Fatal(err)
	}
	if want := "bobr evals v1\x00p1\x00result.output"; string(*box.lastAAD) != want {
		t.Errorf("Seal aad %q, want %q", *box.lastAAD, want)
	}
	if bytes.Contains(sealed, secret) {
		t.Fatal("the sealed text holds the plaintext")
	}
	opened, err := k.Open("p1", FieldResultOutput, sealed)
	if err != nil || !bytes.Equal(opened, secret) {
		t.Fatalf("Open = %q, %v", opened, err)
	}
	for _, c := range []struct {
		project string
		field   EvalField
	}{{"p2", FieldResultOutput}, {"p1", FieldCaseInput}} {
		_, err := k.Open(c.project, c.field, sealed)
		if err == nil {
			t.Fatalf("Open for %s %s opened a text sealed for p1 result.output", c.project, c.field)
		}
		if !strings.Contains(err.Error(), string(c.field)) || strings.Contains(err.Error(), "private order") {
			t.Errorf("Open error %q: want the field named and no text", err)
		}
	}

	if s, err := k.Seal("p1", FieldScoreReason, nil); s != nil || err != nil {
		t.Errorf("Seal(nil) = %v, %v; want nil", s, err)
	}
	if o, err := k.Open("p1", FieldScoreReason, nil); o != nil || err != nil {
		t.Errorf("Open(nil) = %v, %v; want nil", o, err)
	}
	var zero EvalKeys
	if _, err := zero.Seal("p1", FieldCaseInput, secret); err == nil || err.Error() != "eval keys are not set" {
		t.Errorf("zero Seal: %v", err)
	}
	if _, err := zero.Open("p1", FieldCaseInput, sealed); err == nil || err.Error() != "eval keys are not set" {
		t.Errorf("zero Open: %v", err)
	}
	func() {
		defer func() {
			if recover() == nil {
				t.Error("zero MAC did not panic")
			}
		}()
		zero.MAC("p1", []byte("x"))
	}()

	mac := k.MAC("p1", []byte("ab"), []byte("c"))
	// Worked out apart from this code: HKDF-SHA256 of the master key, then HMAC-SHA256 of length-prefixed parts.
	if want := "cf3ef59df9d159ba09bfd071d95dd8e3ddb732fde4925cc8bf506957f80609d9"; mac != want {
		t.Errorf("MAC = %s, want %s", mac, want)
	}
	other := NewEvalKeys(box, bytes.Repeat([]byte{0x43}, 32))
	for name, m := range map[string]string{
		"again":           k.MAC("p1", []byte("ab"), []byte("c")),
		"another project": k.MAC("p2", []byte("ab"), []byte("c")),
		"another key":     other.MAC("p1", []byte("ab"), []byte("c")),
		"other parts":     k.MAC("p1", []byte("a"), []byte("bc")),
		"one part":        k.MAC("p1", []byte("abc")),
	} {
		if (m == mac) != (name == "again") {
			t.Errorf("MAC %s: %s against %s", name, m, mac)
		}
	}

	out := &Response{ID: "r1", VendorModel: "vm1", Content: []ContentPart{{Type: PartText, Text: "hi"}}, FinishReason: "stop",
		Usage: Usage{InputTokens: 3, OutputTokens: 1}}
	same := &Response{ID: "r2", VendorModel: "vm2", Content: []ContentPart{{Type: PartText, Text: "hi"}}, ToolCalls: []ToolCall{},
		FinishReason: "length", Usage: Usage{InputTokens: 9, OutputTokens: 7}}
	if want := "3a095d4d39719fff0571a87ae4d8eb457c5885ba047f93dd5f834c0d1c828506"; k.OutputMAC("p1", out) != want {
		t.Errorf("OutputMAC = %s, want %s", k.OutputMAC("p1", out), want)
	}
	if k.OutputMAC("p1", out) != k.OutputMAC("p1", same) {
		t.Error("two outputs with the same text have different fingerprints")
	}
	withTool := &Response{Content: out.Content, ToolCalls: []ToolCall{{ID: "tc1", Name: "lookup", Arguments: json.RawMessage(`{}`)}}}
	if k.OutputMAC("p1", withTool) == k.OutputMAC("p1", out) || k.OutputMAC("p2", out) == k.OutputMAC("p1", out) {
		t.Error("OutputMAC does not tell tool calls or projects apart")
	}
	if got := k.OutputMAC("p1", nil); got != "" {
		t.Errorf("OutputMAC(nil) = %q", got)
	}
	if got := k.OutputMAC("p1", &Response{ToolCalls: []ToolCall{{Name: "lookup", Arguments: json.RawMessage("{")}}}); got != "" {
		t.Errorf("OutputMAC of an output whose JSON fails = %q, want \"\"", got)
	}
}

// The vendor picks a new tool call id and thinking signature on every call: two outputs that differ
// only in those share a fingerprint, so a verdict on one is reused for the other.
func TestOutputMACIgnoresCallIDsAndSignatures(t *testing.T) {
	k := NewEvalKeys(newEvBox(t), bytes.Repeat([]byte{0x42}, 32))
	output := func(sig, id, thought, args string) *Response {
		return &Response{
			Content:   []ContentPart{{Type: PartThinking, Text: thought, Signature: sig}, {Type: PartText, Text: "hi"}},
			ToolCalls: []ToolCall{{ID: id, Name: "lookup", Arguments: json.RawMessage(args)}},
		}
	}
	first := output("sig-1", "call_1", "step", `{"q":"a"}`)
	mac := k.OutputMAC("p1", first)
	if again := k.OutputMAC("p1", output("sig-2", "call_2", "step", `{"q":"a"}`)); again != mac {
		t.Errorf("same text, other call id and signature: %s, want %s", again, mac)
	}
	if first.ToolCalls[0].ID != "call_1" || first.Content[0].Signature != "sig-1" {
		t.Errorf("OutputMAC changed its argument: %+v", first)
	}
	for name, out := range map[string]*Response{
		"other thinking":  output("sig-1", "call_1", "other step", `{"q":"a"}`),
		"other arguments": output("sig-1", "call_1", "step", `{"q":"b"}`),
	} {
		if k.OutputMAC("p1", out) == mac {
			t.Errorf("%s: the same fingerprint as a different output", name)
		}
	}
}

// A master key shorter than 32 bytes would give fingerprints anyone can compute: the keys are not ready.
func TestEvalKeysShortMasterKey(t *testing.T) {
	box := newEvBox(t)
	for _, master := range [][]byte{nil, {}, bytes.Repeat([]byte{0x42}, 31)} {
		k := NewEvalKeys(box, master)
		if k.Ready() {
			t.Errorf("NewEvalKeys with a %d-byte master key is ready", len(master))
		}
		if _, err := k.Seal("p1", FieldCaseInput, []byte("x")); err == nil || err.Error() != "eval keys are not set" {
			t.Errorf("Seal with a %d-byte master key: %v", len(master), err)
		}
	}
	if !NewEvalKeys(box, bytes.Repeat([]byte{0x42}, 32)).Ready() {
		t.Error("NewEvalKeys with a 32-byte master key is not ready")
	}
	if NewEvalKeys(nil, bytes.Repeat([]byte{0x42}, 32)).Ready() {
		t.Error("NewEvalKeys with no box is ready")
	}
}

// Printing or logging EvalKeys, or a struct that holds it in an exported or unexported field,
// never prints the fingerprint key.
func TestEvalKeysNeverPrintTheKey(t *testing.T) {
	master := bytes.Repeat([]byte{0x42}, 32)
	k := NewEvalKeys(newEvBox(t), master)
	key, err := hkdf.Key(sha256.New, master, nil, "bobr evals fingerprint v1", 32)
	if err != nil {
		t.Fatal(err)
	}
	forms := []string{
		fmt.Sprintf("%02x%02x%02x%02x", key[0], key[1], key[2], key[3]),
		fmt.Sprintf("%d %d %d %d", key[0], key[1], key[2], key[3]),
		fmt.Sprintf("%#x, %#x, %#x, %#x", key[0], key[1], key[2], key[3]),
	}
	type exported struct{ Keys EvalKeys }
	type unexported struct{ keys EvalKeys }
	var out []string
	for _, v := range []any{k, &k, exported{k}, &exported{k}, unexported{k}, &unexported{k}} {
		for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%x", "%d"} {
			out = append(out, fmt.Sprintf(verb, v))
		}
	}
	for _, h := range []func(*bytes.Buffer) slog.Handler{
		func(b *bytes.Buffer) slog.Handler { return slog.NewTextHandler(b, nil) },
		func(b *bytes.Buffer) slog.Handler { return slog.NewJSONHandler(b, nil) },
	} {
		var b bytes.Buffer
		slog.New(h(&b)).Info("run", "keys", k, "exported", exported{k}, "unexported", unexported{k})
		out = append(out, b.String())
	}
	if got := fmt.Sprint(k); got != "EvalKeys{...}" {
		t.Errorf("fmt.Sprint(k) = %q, want EvalKeys{...}", got)
	}
	for _, o := range out {
		for _, f := range forms {
			if strings.Contains(o, f) {
				t.Errorf("%q holds the fingerprint key (%s)", o, f)
			}
		}
	}
}

func TestSeesHoldout(t *testing.T) {
	for _, c := range []struct {
		p    Principal
		want bool
	}{
		{Principal{Kind: "user", Role: RoleRead}, true},
		{Principal{Kind: "key", Role: RoleAdmin}, true},
		{Principal{Kind: "key", Role: RoleChange}, false},
		{Principal{Kind: "key", Role: RoleRead}, false},
	} {
		if got := SeesHoldout(c.p); got != c.want {
			t.Errorf("SeesHoldout(%+v) = %v", c.p, got)
		}
	}
}

// The JSON contract of the evals types, run by TestJSONContract with the foundation's cases.
func init() { contractCases = append(contractCases, evContractCases...) }

var (
	evResp      = Response{ID: "r1", VendorModel: "vm1", Content: []ContentPart{part}, ToolCalls: []ToolCall{call}, FinishReason: "stop", Usage: usage, Format: "openai", Extra: map[string]json.RawMessage{"x": raw}}
	evChoice    = Choice{Key: "yes", Score: 1}
	evCriterion = Criterion{Name: "helpful", Question: "q", Choices: []Choice{evChoice}, Ordinal: true, Weight: 2}
	evBar       = CalibrationBar{MinLabels: 40, MinKappa: f(0.7), DoubleLabelShare: 0.1}
	evRubricV   = RubricSpec{Instructions: "i", Criteria: []Criterion{evCriterion}, Codes: []Code{{Key: "invented_fact", Description: "d"}}, Calibration: evBar}
	evJudgeV    = JudgeSpec{Rubric: "helpful", Kind: JudgePairwise, Model: "judge-1", Runner: "claude/sonnet", Panel: []string{"judge-1", "judge-2"},
		Thinking: ThinkingLow, MaxTokens: 400, Temperature: f(0), Reasoning: true, Template: "t"}
	evScorer = ScorerSpec{Name: "s", Type: ScorerNumeric, Required: true, Sufficient: true, Weight: 2, Pattern: `\S`, Value: "v", Schema: raw,
		Fields: []string{"a"}, Min: f(0), Max: f(1), Judge: "helpful"}
	evGate = GateSpec{Split: SplitDev, MaxDrop: 0.05, Min: f(0.5), MinN: 30, MaxGraderErrors: f(0.2), MaxErrors: f(0.2), MaxCostUSD: 0.01,
		MaxLatencyMS: 2000, Sample: 50, Seed: 7}
	evOnline = OnlineSpec{Share: 0.02, Every: "1h", LabelPerDay: 5}
	evSuiteV = SuiteSpec{Operation: "support.reply", Dataset: "support-gold", Scorers: []ScorerSpec{evScorer}, ItemPass: 0.6, Repeats: 3, CapUSD: 2,
		Gate: evGate, Online: &evOnline, Default: true, Promotes: []string{"reply"}, Floor: 0.4}
	evMeta  = CaseMeta{Tenant: "t", Entity: "e", Unit: "u", CallID: "c1", SourceCase: "case-0"}
	evLabel = CaseLabel{Labeler: "ana@example.com", Choices: map[string]string{"helpful": "yes"}, Codes: []string{"invented_fact"}, At: t0}
	evCand  = Candidate{Kind: CandidateSettings, Raw: "model:small-2", Variant: "concise", Override: &sett, File: "f.yaml", Operation: "support.reply",
		Runner: "claude", Model: "haiku", RecordedRun: "run-1", RecordedCandidate: "stable", Ran: &evRan}
	evCalls    = RunCalls{Since: t0, Until: t1, Share: 0.5}
	evRunJudge = RunJudge{Version: 3, Spec: evJudgeV, Rubric: evRubricV, RubricVersion: 2, ModelVersions: map[string]int64{"judge-1": 4}}
	evSpecsV   = RunSpecs{Suite: &evSuiteV, Judges: map[string]RunJudge{"helpful": evRunJudge}}
	evScore    = Score{ID: "s1", ResultID: "res1", CallID: "c1", RunID: "run-1", Name: "helpful", Criterion: "helpful", Source: ScoreSourceJudge,
		Rubric: "helpful", RubricVersion: 2, Judge: "helpful", JudgeVersion: 3, JudgeModelVersion: 4, Labeler: "ana@example.com", State: StateScored,
		Choice: "yes", Codes: []string{CodePanelSplit}, Value: f(1), Reason: "r", Comment: "c", ExternalID: "x1", CreatedAt: t0}
	evCandSum = CandidateSummary{Candidate: "stable", N: 10, Scored: 9, Passed: 8, GraderErrors: 1, Unscored: 1, Errors: 1, Skipped: 1, Reused: 2,
		Score: f(0.8), Low: f(0.7), High: f(0.9), Interval: "wilson", Noise: f(0.05), CodeScored: 9, CodeScore: f(0.9), CodeLow: f(0.8),
		CodeHigh: f(1), CostUSD: 0.2, Generated: 7, GenCostPerItemUSD: 0.02, LatencyP50MS: 900, LatencyP95MS: 1500}
	evFlip     = Flip{CaseID: "case-1", Split: SplitHoldout, Passes: "stable"}
	evDiff     = PairedDiff{Candidate: "variant:concise", Baseline: "stable", N: 9, Diff: f(-0.1), Low: f(-0.2), High: f(0), Flips: []Flip{evFlip}, HoldoutFlips: 1}
	evPairwise = PairwiseSummary{Judge: "prefer", Candidate: "variant:concise", Baseline: "stable", Pairs: 9, Wins: 4, Losses: 3, Ties: 2, Flips: 1,
		FlipRate: f(0.1), GraderErrors: 1}
	evFunnel  = Funnel{Sampled: 10, SkippedSampling: 90, SkippedNoCapture: 2}
	evSummary = RunSummary{Candidates: []CandidateSummary{evCandSum}, Diffs: []PairedDiff{evDiff}, CodeDiffs: []PairedDiff{evDiff},
		Pairwise: []PairwiseSummary{evPairwise}, PanelAlpha: map[string]float64{"helpful": 0.7}, Funnel: &evFunnel}
	evCritMetrics = CriterionMetrics{Criterion: "helpful", HeldOut: 30, Weighted: true, Kappa: f(0.7), KappaLower: f(0.6), KappaUpper: f(0.8),
		Accuracy: f(0.9), Choices: []string{"yes", "no"}, Confusion: [][]int{{10, 1}, {2, 17}}, Precision: map[string]*float64{"yes": f(0.8)},
		Recall: map[string]*float64{"yes": f(0.9)}, Codes: map[string]*float64{"invented_fact": f(0.5)}}
	evBias    = CalibrationBias{LengthCorrDiff: f(0.1), SameFamily: &yes, FlipRate: f(0.05)}
	evDev     = CalibrationDev{Pairs: 20, Disagreements: 3, GraderErrors: 1}
	evMetrics = CalibrationMetrics{Criteria: []CriterionMetrics{evCritMetrics}, PeopleAlpha: f(0.8), PeopleItems: 12, Bias: evBias, Dev: evDev,
		ChoiceKeys: map[string][]string{"helpful": {"yes", "no"}}}
)

var evContractCases = []contractCase{
	{name: "TestSettings", value: TestSettings{RunCapUSD: 5, DailyCapUSD: 50, PlaygroundDailyCapUSD: 5, OutputDays: 90, ImportedOutputDays: new(365)},
		keys: "run_cap_usd daily_cap_usd playground_daily_cap_usd output_days imported_output_days", always: ""},
	{name: "RubricSpec", value: func() RubricSpec { r := evRubricV; r.Subject = SubjectTrace; return r }(),
		keys: "instructions criteria codes calibration subject", always: "criteria"},
	{name: "Criterion", value: evCriterion, keys: "name question choices ordinal weight", always: "name question choices ordinal"},
	{name: "Choice", value: evChoice, keys: "key score", always: "key score"},
	{name: "Code", value: Code{Key: "invented_fact", Description: "d"}, keys: "key description", always: "key"},
	{name: "CalibrationBar", value: evBar, keys: "min_labels min_kappa double_label_share", always: ""},
	{name: "JudgeSpec", value: evJudgeV,
		keys: "rubric kind model runner panel thinking max_tokens temperature reasoning template", always: "rubric kind"},
	{name: "SuiteSpec", value: func() SuiteSpec { s := evSuiteV; s.Subject, s.Where = SubjectTrace, "tag:vip"; return s }(),
		keys:   "operation dataset scorers item_pass repeats cap_usd gate online default promotes floor subject where",
		always: "operation dataset scorers"},
	{name: "ScorerSpec", value: func() ScorerSpec {
		sc := evScorer
		sc.Tools, sc.Match, sc.Limits = []string{"refund"}, ToolMatchInOrder, &evTraceLimits
		return sc
	}(),
		keys: "name type required sufficient weight pattern value schema fields min max judge tools match limits", always: "name type"},
	{name: "GateSpec", value: evGate,
		keys:   "split max_drop min min_n max_grader_errors max_errors max_cost_usd max_latency_ms sample seed",
		always: ""},
	{name: "OnlineSpec", value: func() OnlineSpec { o := evOnline; o.Settle = "2m"; return o }(),
		keys: "share every label_per_day settle", always: "share every"},
	{name: "Dataset",
		value: Dataset{Name: "support-gold", Kind: DatasetCases, Subject: SubjectCall, Operation: "support.reply", Rubric: "helpful", Description: "d", CreatedAt: t0,
			Cases: 10, Dev: 6, Holdout: 4},
		keys:   "name kind subject operation rubric description created_at cases dev holdout",
		always: "name kind created_at cases dev holdout"},
	{name: "Case",
		value: Case{ID: "case-1", Split: SplitDev, Input: reqVal, Expected: raw, Recorded: &evResp, Meta: evMeta, Trace: &evTranscript, ValidFrom: t0},
		keys:  "id split input expected recorded meta trace valid_from", always: "id input"},
	{name: "CaseMeta", value: func() CaseMeta {
		m := evMeta
		m.TraceID, m.SessionID = "0af7651916cd43dd8448eb211c80319c", "sess-42"
		return m
	}(),
		keys: "tenant entity unit call_id source_case trace_id session_id", always: ""},
	{name: "CaseLabel", value: evLabel, keys: "labeler choices codes at", always: "labeler choices at"},
	{name: "CaseCounts", value: CaseCounts{Added: 1, Changed: 2, Unchanged: 3, Removed: 4}, keys: "added changed unchanged removed", always: "added changed unchanged"},
	{name: "Candidate", value: evCand,
		keys: "kind raw variant override file operation runner model recorded_run recorded_candidate ran", always: "kind raw"},
	{name: "StartRun",
		value: StartRun{Kind: RunKindRun, Suite: "support-quality", Dataset: "support-gold", Judge: "helpful", Candidates: []string{"stable"}, Baseline: "stable",
			Split: SplitHoldout, Repeats: 2, CapUSD: 1, Sample: 10, Seed: 3, Precision: 0.05, Fresh: true, Executor: ExecutorClient,
			Files: map[string]string{"f.yaml": "x"}, Calls: &evCalls, Parent: "run-0"},
		keys:   "kind suite dataset judge candidates baseline split repeats cap_usd sample seed precision fresh executor files calls parent",
		always: ""},
	{name: "RunCalls", value: evCalls, keys: "since until share", always: "since"},
	{name: "EvalRun",
		value: EvalRun{ID: "run-1", Project: "p", Kind: RunKindRun, Suite: "support-quality", SuiteVersion: 2, Specs: evSpecsV,
			Dataset: "support-gold", DatasetAsOf: &t0, Split: SplitAll, SampleN: 10, SampleSeed: 3, Repeats: 2, Fresh: true, StopPrecision: 0.05,
			Candidates: []Candidate{evCand}, Baseline: "stable", CallFilter: &evCalls, Executor: ExecutorServer, Status: RunStopped,
			StopReason: StopBudget, ResumeAt: &t1, CapUSD: 5, SpentUSD: 1.5, Owner: "host-1", HeartbeatAt: &t1, ParentRun: "run-0", Context: raw,
			Summary: &evSummary, CreatedBy: "ci", CreatedByKind: "key", CreatedAt: t0, FinishedAt: &t1, ExternalID: "exp-7",
			Tenant: "acme"},
		keys: "id project kind suite suite_version specs dataset dataset_as_of split sample_n sample_seed repeats fresh stop_precision " +
			"candidates baseline call_filter executor status stop_reason resume_at cap_usd spent_usd parent_run context summary " +
			"created_by created_by_kind created_at finished_at external_id tenant",
		always: "id project kind specs split repeats candidates executor status cap_usd spent_usd created_by created_by_kind created_at"},
	{name: "RunSpecs", value: evSpecsV, keys: "suite judges", always: ""},
	{name: "RunJudge", value: evRunJudge,
		keys: "version spec rubric rubric_version model_versions", always: "version spec rubric rubric_version"},
	{name: "EvalResult",
		value: EvalResult{ID: "res1", RunID: "run-1", Project: "p", CaseID: "case-1", CaseValidFrom: &t0, CallID: "c1",
			TraceID: "0af7651916cd43dd8448eb211c80319c", SessionID: "sess-42", Candidate: "stable",
			Repeat: 1, Split: SplitDev, ConfigHash: "h", Status: ResultOK, ErrorKind: "timeout", GenCallID: "c2", Score: f(1), CodeScore: f(1),
			State: StateScored, DecidedBy: "non-empty", CostUSD: 0.02, GenCostUSD: 0.01, LatencyMS: 900, ReusedFrom: "res0", Output: &evResp,
			OutputMAC: "m", OutputExpiresAt: &t1, Scores: []Score{evScore}, CreatedAt: t0},
		keys: "id run_id case_id case_valid_from call_id trace_id session_id candidate repeat split config_hash status error_kind gen_call_id score code_score " +
			"state decided_by cost_usd gen_cost_usd latency_ms reused_from output scores created_at",
		always: "id run_id case_id candidate repeat split status score code_score state cost_usd gen_cost_usd latency_ms created_at"},
	{name: "Score",
		value: func() Score {
			s := evScore
			s.Project, s.OutputMAC = "p", "m"
			s.TraceID, s.SpanID, s.SessionID = "4bf92f3577b34da6a3ce929d0e0e4736", "00f067aa0ba902b7", "sess-42" // observability task 50
			return s
		}(),
		keys: "id result_id call_id trace_id span_id session_id run_id name criterion source rubric rubric_version judge judge_version judge_model_version labeler " +
			"state choice codes value reason comment external_id created_at",
		always: "id name source state created_at"},
	{name: "RunSummary", value: evSummary, keys: "candidates diffs code_diffs pairwise panel_alpha funnel", always: "candidates"},
	{name: "CandidateSummary", value: evCandSum,
		keys: "candidate n scored passed grader_errors unscored errors skipped reused score low high interval noise code_scored " +
			"code_score code_low code_high cost_usd generated gen_cost_per_item_usd latency_p50_ms latency_p95_ms",
		always: "candidate n scored passed grader_errors unscored errors skipped reused score low high code_scored " +
			"code_score code_low code_high cost_usd generated gen_cost_per_item_usd latency_p50_ms latency_p95_ms"},
	{name: "PairedDiff", value: evDiff,
		keys: "candidate baseline n diff low high flips holdout_flips", always: "candidate baseline n diff low high"},
	{name: "Flip", value: evFlip, keys: "case_id split passes", always: "case_id split passes"},
	{name: "PairwiseSummary", value: evPairwise,
		keys:   "judge candidate baseline pairs wins losses ties flips flip_rate grader_errors",
		always: "judge candidate baseline pairs wins losses ties flips flip_rate grader_errors"},
	{name: "Funnel", value: evFunnel,
		keys: "sampled skipped_sampling skipped_no_capture", always: "sampled skipped_sampling skipped_no_capture"},
	{name: "GateDecision", value: GateDecision{Answer: GateUndecided, Reasons: []string{"too few cases"}, NeedMore: 12},
		keys: "answer reasons need_more", always: "answer"},
	{name: "LabelItem",
		value: LabelItem{ID: "l1", Project: "p", Rubric: "helpful", SubjectKey: "result:res1", ResultID: "res1", CallID: "c1",
			TraceID: "0af7651916cd43dd8448eb211c80319c", SessionID: "sess-42", Priority: 2,
			Reason: "disagreement", LabelsNeeded: 2, LabelsDone: 1, Labelers: []string{"ana@example.com"}, LockedBy: "ana@example.com",
			LockedUntil: &t1, Status: LabelPending, CreatedAt: t0},
		keys: "id rubric subject_key result_id call_id trace_id session_id priority reason labels_needed labels_done labelers locked_by locked_until " +
			"status created_at",
		always: "id rubric subject_key priority reason labels_needed labels_done status created_at"},
	{name: "LabelQueue", value: LabelQueue{Rubric: "helpful", Pending: 4, Done: 3, Skipped: 2, Locked: 1,
		Judges: []LabelQueueJudge{{Judge: "helpful", ToGo: 11}}},
		keys: "rubric pending done skipped locked judges", always: "rubric pending done skipped locked judges"},
	{name: "LabelQueueJudge", value: LabelQueueJudge{Judge: "helpful", ToGo: 11}, keys: "judge to_go", always: "judge to_go"},
	{name: "LabelTask",
		value: LabelTask{ID: "l1", Rubric: "helpful", Reason: "disagreement", Input: reqVal, Output: "o", Trace: &evTranscript, CallID: "c1", RunID: "run-1",
			CaseID: "case-1", Operation: "support.reply", Variant: "concise", Model: "small-2", LockedUntil: t1},
		keys:   "id rubric reason input output trace call_id run_id case_id operation variant model locked_until",
		always: "id rubric reason input output locked_until"},
	{name: "Calibration",
		value: Calibration{ID: "cal1", Project: "p", Judge: "helpful", JudgeVersion: 3, RubricVersion: 2, JudgeModelVersion: 4, RunID: "run-1",
			Metrics: evMetrics, Status: JudgeGate, Reason: "kappa lower bound above the bar", CreatedAt: t0},
		keys:   "id judge judge_version rubric_version judge_model_version run_id metrics status reason created_at",
		always: "id judge judge_version rubric_version judge_model_version metrics status created_at"},
	{name: "CalibrationMetrics", value: evMetrics,
		keys:   "criteria people_alpha people_items bias dev choice_keys",
		always: "criteria people_alpha people_items bias dev choice_keys"},
	{name: "CriterionMetrics", value: evCritMetrics,
		keys:   "criterion held_out weighted kappa kappa_lower kappa_upper accuracy choices confusion precision recall codes",
		always: "criterion held_out weighted kappa kappa_lower kappa_upper accuracy choices confusion precision recall"},
	{name: "CalibrationBias", value: evBias, keys: "length_corr_diff same_family flip_rate", always: "length_corr_diff same_family flip_rate"},
	{name: "CalibrationDev", value: evDev, keys: "pairs disagreements grader_errors", always: "pairs disagreements grader_errors"},
}

// TestLabelsToGo: the bar minus the held-out labels of the criterion with the fewest, at least 0; with no
// calibration, the bar minus the held-out labels people gave so far.
func TestLabelsToGo(t *testing.T) {
	cal := func(held ...int) *Calibration {
		c := &Calibration{}
		for i, h := range held {
			c.Metrics.Criteria = append(c.Metrics.Criteria, CriterionMetrics{Criterion: fmt.Sprintf("c%d", i), HeldOut: h})
		}
		return c
	}
	for _, c := range []struct {
		name          string
		min           int
		cal           *Calibration
		heldNow, want int
	}{
		{"no calibration, no labels", 30, nil, 0, 30},
		{"no calibration, the labels people gave", 30, nil, 19, 11},
		{"no calibration, enough", 10, nil, 19, 0},
		{"the criterion with the fewest, not heldNow", 30, cal(31, 12), 99, 18},
		{"every criterion at the bar", 30, cal(30, 34), 0, 0},
		{"one criterion", 20, cal(32), 0, 0},
		{"a calibration with no criteria", 30, cal(), 19, 30},
	} {
		if got := LabelsToGo(c.min, c.cal, c.heldNow); got != c.want {
			t.Errorf("%s: %d, want %d", c.name, got, c.want)
		}
	}
}
