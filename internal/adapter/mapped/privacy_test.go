// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package mapped

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// A privacy claim's headers are sent and its body fields go to the top level of the mapped body.
func TestEvaluateSendsPrivacyClaim(t *testing.T) {
	url, got := testVendor(t, 200, golden(t, "judgex_answer.json"))
	tg := target(url, judgeX(t))
	tg.Headers = map[string]string{"X-Zero-Retention": "on"}
	tg.ExtraBody = map[string]json.RawMessage{"zdr": json.RawMessage(`true`), "options": json.RawMessage(`{"store": false}`)}
	if _, err := New(nil).Evaluate(context.Background(), tg, evalReq(t)); err != nil {
		t.Fatal(err)
	}
	r := got()[0]
	if r.Header.Get("X-Zero-Retention") != "on" || r.Header.Get("X-Judge-Key") != "k-j" {
		t.Fatalf("headers %v", r.Header)
	}
	want := `{"checks":[{"ask":"Is it a greeting?","name":"q1"}],"options":{"store":false},"subjects":[{"ref":"a","text":"hello"}],"zdr":true}`
	if string(r.Body) != want {
		t.Fatalf("body\n got  %s\n want %s", r.Body, want)
	}
}

// A mapping that writes a claim's field with another value fails closed: kind privacy, nothing sent. The same value
// is no conflict. A security rule.
func TestEvaluateRefusesAClaimTheMappingContradicts(t *testing.T) {
	url, got := testVendor(t, 200, golden(t, "judgex_answer.json"))
	spec := withMapping(judgeX(t), func(m *core.Mapping) {
		m.Request = `{"subjects": req.items.map(i, {"ref": i.id, "text": i.text}), "zdr": false}`
	})
	tg := target(url, spec)
	tg.ExtraBody = map[string]json.RawMessage{"zdr": json.RawMessage(`true`)}
	_, err := New(nil).Evaluate(context.Background(), tg, evalReq(t))
	var ve *core.VendorError
	if !errors.As(err, &ve) || ve.Kind != core.ErrPrivacy || !ve.NotSent ||
		ve.Message != "bobr: mapping.evaluation.request writes zdr, which a privacy claim sets to another value: the call was not sent" {
		t.Fatalf("conflict: %v", err)
	}
	if n := len(got()); n != 0 {
		t.Fatalf("%d requests sent, want none", n)
	}
	tg.ExtraBody = map[string]json.RawMessage{"zdr": json.RawMessage(`false`)}
	if _, err := New(nil).Evaluate(context.Background(), tg, evalReq(t)); err != nil {
		t.Fatalf("the same value: %v", err)
	}
}
