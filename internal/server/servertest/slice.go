// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package servertest

import (
	"testing"

	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

// RegisterSlice registers acceptance step 2 through the CLI, each command required to exit 0:
// vendor fake-a (openai, base URL a.URL + "/v1", key "sk-fake-a", which a then demands: a.Key is set);
// vendor fake-b (anthropic, base URL b.URL, or "http://127.0.0.1:9" when b is nil); model small-1 routed
// fake-a then fake-b at 1 USD per million input tokens and 2 per million output tokens, with the thinking
// levels low, medium and high; group support; operation support.reply on small-1 with thinking low and max
// tokens 512.
func (s *Server) RegisterSlice(t testing.TB, a, b *fakevendor.Vendor) {
	t.Helper()
	bURL := "http://127.0.0.1:9"
	if b != nil {
		bURL = b.URL
	}
	s.MustCLI(t, "vendor", "add", "fake-a", "--adapter", "openai", "--base-url", a.URL+"/v1")
	s.MustCLI(t, "vendor", "key", "set", "fake-a", "--value", "sk-fake-a")
	a.Key = "sk-fake-a"
	s.MustCLI(t, "vendor", "add", "fake-b", "--adapter", "anthropic", "--base-url", bURL)
	s.MustCLI(t, "model", "add", "small-1", "--tier", "fake-a", "--tier", "fake-b", "--price-input", "1", "--price-output", "2",
		"--thinking-levels", "low,medium,high")
	s.MustCLI(t, "group", "add", "support")
	s.MustCLI(t, "op", "add", "support.reply", "--group", "support", "--model", "small-1", "--thinking", "low", "--max-tokens", "512")
}
