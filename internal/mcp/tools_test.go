// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package mcp_test

import (
	"testing"

	"github.com/Ken-Technology/bobr/internal/catalog"
	"github.com/Ken-Technology/bobr/internal/mcp"
)

// TestSendingToolsAreNotReadOnly checks that the tools that send stored data or a test message to an outside
// endpoint are not listed as read-only, so a client that runs read-only tools without asking still asks for these.
// They change no config, so they are not destructive either.
func TestSendingToolsAreNotReadOnly(t *testing.T) {
	byName := map[string]mcp.Tool{}
	for _, tool := range mcp.New(catalog.All(), "test").Tools() {
		byName[tool.Name] = tool
	}
	for _, name := range []string{"otel_replay", "traces_send", "otel_test", "channel_test"} {
		tool, ok := byName[name]
		if !ok {
			t.Errorf("no tool %s", name)
			continue
		}
		if a := tool.Annotations; a.ReadOnlyHint || a.DestructiveHint {
			t.Errorf("%s: annotations %+v, want neither read-only nor destructive", name, a)
		}
	}
}
