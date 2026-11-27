// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"unicode"

	"github.com/Ken-Technology/bobr/internal/core"
)

// maxListed is the most entries a vendor's list may give; the rest are left out.
const maxListed = 10000

func init() {
	registerLister("openai", func(s *Service) core.Lister { return openAILister{s: s} })
}

// openAILister lists an OpenAI-compatible vendor: GET <base_url>/models.
type openAILister struct{ s *Service }

// List lists the vendor with the key as Authorization: Bearer, or in key_header when set, whatever the vendor's
// adapter is. An entry whose id is empty, longer than 256 bytes or holds a space, a control or a format character
// is left out.
func (l openAILister) List(ctx context.Context, t core.Target) ([]core.ListedModel, error) {
	body, err := l.s.fetchListing(ctx, t, "/models", nil, "")
	if err != nil {
		return nil, err
	}
	var ans struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return nil, fmt.Errorf("vendor %s: the model list is not an OpenAI model list: %v", t.Vendor, err)
	}
	if ans.Data == nil {
		return nil, fmt.Errorf("vendor %s: the model list has no data", t.Vendor)
	}
	out := make([]core.ListedModel, 0, min(len(ans.Data), maxListed))
	for _, d := range ans.Data {
		if len(out) == maxListed {
			break
		}
		if d.ID == "" || len(d.ID) > maxIDBytes || strings.ContainsFunc(d.ID, badIDRune) {
			continue
		}
		out = append(out, core.ListedModel{ID: d.ID})
	}
	return out, nil
}

// badIDRune reports a rune no listed id may hold: a space or a control character, which catalog.map refuses, so
// an id a person could never map is not listed; or a format character such as U+202E, which reorders the text an
// admin reads.
func badIDRune(r rune) bool {
	return unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Cf, r)
}
