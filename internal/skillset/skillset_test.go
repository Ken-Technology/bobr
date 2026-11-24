// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package skillset_test

import (
	"errors"
	"io/fs"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/skillset"
	"github.com/Ken-Technology/bobr/skills"
)

// TestStubsAnswerNotBuilt checks the stubs until task 04 replaces them and this test.
func TestStubsAnswerNotBuilt(t *testing.T) {
	if got := skillset.List("dev"); len(got) != 0 {
		t.Errorf("List = %v, want no skill", got)
	}
	if s, err := skillset.Get("bobr", "", "dev"); s != nil || !errors.Is(err, core.ErrNotFound) {
		t.Errorf("Get = %v, %v, want nil and an error that wraps core.ErrNotFound", s, err)
	}
	if _, err := skillset.AgentDir("claude", false); err == nil {
		t.Error("AgentDir answered no error")
	}
	if _, err := skillset.Install(t.TempDir(), "dev", false); err == nil {
		t.Error("Install answered no error")
	}
}

func TestEmbedHasTheBobrSkill(t *testing.T) {
	data, err := fs.ReadFile(skills.FS, "bobr/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(data), "---") {
		t.Errorf("bobr/SKILL.md starts with %q, want front matter", data[:min(len(data), 20)])
	}
}
