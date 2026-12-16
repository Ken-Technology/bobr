// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package thinking_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registryfile"
	"github.com/Ken-Technology/bobr/internal/thinking"
)

// TestExamplesAskOnlyLevelsTheirModelsHave: no object of an example registry, applied over the demo registry, sets a
// level its own model lacks, so applying it is never refused. Only the file's own objects count, as a write is
// refused only for the objects it puts: a file applied to a project of its own (examples/batch) may name a model of
// the demo's again without its levels.
func TestExamplesAskOnlyLevelsTheirModelsHave(t *testing.T) {
	read := func(path string) []registryfile.Document {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		docs, err := registryfile.Decode(data)
		if err != nil {
			return nil // not a registry file
		}
		return docs
	}
	demo := read("../../examples/demo/registry.yaml")
	if len(demo) == 0 {
		t.Fatal("the demo registry does not decode")
	}
	files, err := filepath.Glob("../../examples/*/*.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		byKey, own := map[string]core.Object{}, map[string]bool{}
		for _, d := range demo {
			byKey[string(d.Kind)+"/"+d.Name] = core.Object{Kind: d.Kind, Name: d.Name, Spec: d.Spec}
		}
		for _, d := range read(f) {
			byKey[string(d.Kind)+"/"+d.Name] = core.Object{Kind: d.Kind, Name: d.Name, Spec: d.Spec}
			own[string(d.Kind)+"/"+d.Name] = true
		}
		objs := make([]core.Object, 0, len(byKey))
		for _, o := range byKey {
			objs = append(objs, o)
		}
		for _, m := range thinking.Mismatches(thinking.FromObjects(objs)) {
			if own[string(m.Kind)+"/"+m.Name] && m.OwnLevel && (m.Kind == core.KindOperation || m.OwnModel) {
				t.Errorf("%s: %s", f, m.Refusal())
			}
		}
	}
}
