// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package prompts

import (
	"cmp"
	"context"
	"errors"
	"slices"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Binding is one settings block that binds a prompt.
type Binding struct {
	Kind    core.Kind // settings, group, operation or override
	Name    string    // the object's name; "project" for settings
	Variant string    // the variant, for a variant's block; "" otherwise
	Ref     core.PromptRef
}

// Bindings returns every binding in project's live objects, sorted by kind, name and variant.
func Bindings(ctx context.Context, st core.Store, project string) ([]Binding, error) {
	s, err := loadState(ctx, st, project, nil)
	if err != nil {
		return nil, err
	}
	out := make([]Binding, 0, len(s.bindings))
	for _, b := range s.bindings {
		out = append(out, Binding{Kind: b.kind, Name: b.name, Variant: b.variant, Ref: b.ref})
	}
	slices.SortFunc(out, func(a, b Binding) int {
		return cmp.Or(cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Name, b.Name), cmp.Compare(a.Variant, b.Variant))
	})
	return out, nil
}

// Protected reports whether label is protected in project (its settings object's prompts.protected_labels,
// default production).
func Protected(ctx context.Context, st core.Store, project, label string) (bool, error) {
	s, err := promptSettings(ctx, st, project)
	if err != nil {
		return false, err
	}
	return protected(s, label), nil
}

// Locked reports whether prompt name is locked in project (its settings object's prompts.locked), the test the
// guard's lock rule makes.
func Locked(ctx context.Context, st core.Store, project, name string) (bool, error) {
	s, err := promptSettings(ctx, st, project)
	if err != nil {
		return false, err
	}
	return locked(s, name), nil
}

// promptSettings reads the prompts block of project's settings object: nil when there is no settings object.
func promptSettings(ctx context.Context, st core.Store, project string) (*core.PromptSettings, error) {
	obj, err := st.GetObject(ctx, project, core.KindSettings, "project")
	switch {
	case errors.Is(err, core.ErrNotFound):
		return nil, nil
	case err != nil:
		return nil, err
	}
	spec, ok := decode[core.SettingsSpec](core.KindSettings, obj.Spec)
	if !ok {
		return nil, core.Errorf(core.ErrUnreadable, "settings project does not decode")
	}
	return spec.Prompts, nil
}
