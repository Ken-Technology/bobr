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

func (l openAILister) List(ctx context.Context, t core.Target) ([]core.ListedModel, error) {
	body, err := l.s.fetchListing(ctx, t, "/models", nil)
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
		if d.ID == "" || len(d.ID) > maxIDBytes || strings.ContainsFunc(d.ID, unicode.IsControl) {
			continue
		}
		out = append(out, core.ListedModel{ID: d.ID})
	}
	return out, nil
}
