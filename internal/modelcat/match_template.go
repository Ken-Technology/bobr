// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"errors"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// templateVar stands for an identity's model id, the part after the "/", in a vendor's id template.
const templateVar = "{model}"

func init() {
	registerMatchRule(30, "template", templateMatch)
}

// templateMatch is the template rule, for a vendor that serves lab ids verbatim or with a fixed prefix or
// suffix. Each of the binding's templates that splits around {model}, and whose prefix and suffix the listed
// id starts and ends with, leaves a middle part m; each lab of that template names the candidate <lab>/<m>,
// kept when the catalog has it. Exactly one distinct candidate across every template matches; none or more
// than one gives nothing, so the rule never guesses. Everything is compared byte for byte.
func templateMatch(ctx context.Context, s *Service, in matchInput) (string, error) {
	found := ""
	for _, tm := range in.Catalog.Templates {
		prefix, suffix, ok := splitTemplate(tm.Template)
		if !ok || len(in.ID) <= len(prefix)+len(suffix) || !strings.HasPrefix(in.ID, prefix) || !strings.HasSuffix(in.ID, suffix) {
			continue
		}
		m := in.ID[len(prefix) : len(in.ID)-len(suffix)]
		if strings.Contains(m, "/") {
			continue
		}
		for _, lab := range tm.Labs {
			candidate := lab + "/" + m
			if candidate == found || !core.ValidIdentity(candidate) {
				continue // the catalog only holds valid identities
			}
			if _, err := s.store.GetCatalogModel(ctx, candidate); errors.Is(err, core.ErrNotFound) {
				continue
			} else if err != nil {
				return "", err
			}
			if found != "" {
				return "", nil // two identities render to the id
			}
			found = candidate
		}
	}
	return found, nil
}

// splitTemplate splits a template around its {model}; ok is false when it does not hold {model} exactly once.
func splitTemplate(t string) (prefix, suffix string, ok bool) {
	prefix, suffix, found := strings.Cut(t, templateVar)
	if !found || strings.Contains(suffix, templateVar) {
		return "", "", false
	}
	return prefix, suffix, true
}
