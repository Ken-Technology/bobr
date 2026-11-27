// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package openai

import "github.com/Ken-Technology/bobr/internal/core"

var _ core.SchemaModer = (*Adapter)(nil)

// SchemaMode is how req's response format is sent: jsonOutputMode, the same for every target.
func (*Adapter) SchemaMode(req *core.Request, _ core.Target) string { return jsonOutputMode(req) }
