// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package bedrock

import (
	"encoding/json"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// TestSchemaModeMatchesEncodeRequest: SchemaMode, which the pipeline records on every attempt, is the mode
// encodeRequest returns for the answer, for every response format.
func TestSchemaModeMatchesEncodeRequest(t *testing.T) {
	for _, rf := range []*core.ResponseFormat{nil, {Type: ""}, {Type: "text"}, {Type: "json_object"},
		{Type: "json_schema", Schema: json.RawMessage(`{"type":"object"}`)}} {
		req := &core.Request{ResponseFormat: rf,
			Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: "hi"}}}}}
		_, want, err := encodeRequest(req, core.Target{})
		if err != nil {
			t.Fatalf("%+v: %v", rf, err)
		}
		if got := (&Adapter{}).SchemaMode(req, core.Target{}); got != want {
			t.Errorf("%+v: SchemaMode %q, encodeRequest %q", rf, got, want)
		}
	}
}
