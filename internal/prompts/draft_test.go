// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package prompts

import (
	"context"
	"errors"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

func TestLoadDraft(t *testing.T) {
	ctx := context.Background()
	st := demoStore(t)
	write(t, st, text("support/reply-system", "You answer for {{product}}.\n"))

	p, err := LoadDraft(ctx, st, "demo", "support/draft", core.PromptSpec{Type: "text", Text: "Hi {{customer_name}}.\r\nPlan {{plan}}.\r\n"})
	if err != nil {
		t.Fatal(err)
	}
	if p.Name != "support/draft" || p.Version != 0 || p.Type != "text" || p.Text != "Hi {{customer_name}}.\nPlan {{plan}}.\n" {
		t.Fatalf("draft = %+v", p)
	}
	if len(p.Variables) != 2 || p.Variables[0].Name != "customer_name" || p.Variables[1].Name != "plan" ||
		!p.Variables[0].IsRequired() || len(p.Hash) != 16 {
		t.Fatalf("variables %+v, hash %q", p.Variables, p.Hash)
	}

	// A draft hashes as a saved version of the same content does.
	saved, err := Load(ctx, st, "demo", core.PromptRef{Name: "support/reply-system", Label: core.LatestLabel})
	if err != nil {
		t.Fatal(err)
	}
	same, err := LoadDraft(ctx, st, "demo", "support/reply-system", core.PromptSpec{Type: "text", Text: "You answer for {{product}}.\n"})
	if err != nil || same.Hash != saved.Hash || same.Version != 0 {
		t.Fatalf("draft of saved content: %+v, %v; saved %+v", same, err, saved)
	}

	// Declared variables keep their order and defaults.
	no := false
	p, err = LoadDraft(ctx, st, "demo", "support/draft", core.PromptSpec{Type: "text", Text: "Plan {{plan}}",
		Variables: []core.PromptVariable{{Name: "plan", Required: &no, Default: "free"}}})
	if err != nil || len(p.Variables) != 1 || p.Variables[0].IsRequired() || p.Variables[0].Default != "free" {
		t.Fatalf("declared: %+v, %v", p, err)
	}

	for name, c := range map[string]struct {
		name string
		spec core.PromptSpec
	}{
		"chat with no messages": {"support/draft", core.PromptSpec{Type: "chat"}},
		"unknown type":          {"support/draft", core.PromptSpec{Type: "poem", Text: "x"}},
		"bad name":              {"Support Draft", core.PromptSpec{Type: "text", Text: "x"}},
		"empty name":            {"", core.PromptSpec{Type: "text", Text: "x"}},
	} {
		if _, err := LoadDraft(ctx, st, "demo", c.name, c.spec); !errors.Is(err, core.ErrInvalid) {
			t.Fatalf("%s: %v, want an error wrapping ErrInvalid", name, err)
		}
	}
}

func TestLoadDraftPinnedInclude(t *testing.T) {
	// A draft may pin a version no held version names: an old one, with no label.
	st := demoStore(t)
	write(t, st, text("support/footer", "F1"), text("support/footer", "F2"))
	p, err := LoadDraft(context.Background(), st, "demo", "support/draft", core.PromptSpec{Type: "text", Text: "X {{> support/footer@v1}}"})
	if err != nil {
		t.Fatal(err)
	}
	if p.Text != "X F1" || len(p.Includes) != 1 || p.Includes[0] != (core.PromptVersionRef{Name: "support/footer", Version: 1}) {
		t.Fatalf("draft = %+v", p)
	}
}
