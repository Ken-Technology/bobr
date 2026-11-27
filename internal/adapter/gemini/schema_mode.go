// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package gemini

import "github.com/Ken-Technology/bobr/internal/core"

var _ core.SchemaModer = (*Adapter)(nil)

// SchemaMode is how req's response format is sent, as encodeRequest returns it: the type, "json_object" or
// "json_schema", in generationConfig, or "" when no JSON output is asked.
func (*Adapter) SchemaMode(req *core.Request, _ core.Target) string {
	if rf := req.ResponseFormat; rf != nil && (rf.Type == "json_object" || rf.Type == "json_schema") {
		return rf.Type
	}
	return ""
}
