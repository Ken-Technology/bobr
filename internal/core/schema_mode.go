// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

// SchemaModer is an adapter that says how it sends a request's response format to a target, for
// CallRow.SchemaMode: "json_schema", "json_object", "tool", or "" when no JSON output is asked. It depends only
// on the request and the target, so the pipeline records it on every attempt, a failed or streamed one too.
type SchemaModer interface {
	SchemaMode(req *Request, t Target) string
}
