// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package anthropic

import "github.com/Ken-Technology/bobr/internal/core"

var _ core.SchemaModer = (*Adapter)(nil)

// SchemaMode is how req's response format is sent to t: jsonOutputMode.
func (*Adapter) SchemaMode(req *core.Request, t core.Target) string { return jsonOutputMode(req, t) }
