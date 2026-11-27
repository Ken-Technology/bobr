// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/adapter/anthropic"
	"github.com/Ken-Technology/bobr/internal/core"
)

// The limits of an Anthropic model list.
const (
	anthropicPageSize = 1000 // the most entries Anthropic gives in one page
	anthropicMaxPages = 10
	anthropicMaxID    = 200 // bytes
)

func init() {
	registerLister("anthropic", func(s *Service) core.Lister { return anthropicLister{s: s} })
}

// anthropicLister lists an Anthropic vendor: GET <base_url>/v1/models, page after page.
type anthropicLister struct{ s *Service }

// anthropicPage is one page of GET /v1/models.
type anthropicPage struct {
	Data    []json.RawMessage `json:"data"`
	HasMore *bool             `json:"has_more"`
	LastID  *string           `json:"last_id"`
}

// anthropicModel is every key of an entry this lister reads.
type anthropicModel struct {
	ID           *string `json:"id"`
	Lifecycle    *string `json:"lifecycle"`
	DeprecatedAt *string `json:"deprecated_at"`
	RetiresAt    *string `json:"retires_at"`
	CanonicalID  *string `json:"canonical_id"`
}

// List asks for pages of up to 1000 entries while the answer says has_more and gives a last_id, at most ten
// pages and 10,000 entries. The headers are the adapter's: anthropic-version, then the key (in key_header, else
// x-api-key, whatever the vendor's adapter is), then the vendor's headers.
func (l anthropicLister) List(ctx context.Context, t core.Target) ([]core.ListedModel, error) {
	t.BaseURL = strings.TrimRight(t.BaseURL, "/") // t is the caller's copy
	header := http.Header{"anthropic-version": {anthropic.Version}}
	var out []core.ListedModel
	entries, after := 0, ""
	for page := 0; ; page++ {
		if page == anthropicMaxPages {
			return nil, fmt.Errorf("anthropic list: more than %d pages from vendor %s", anthropicMaxPages, t.Vendor)
		}
		path := fmt.Sprintf("/v1/models?limit=%d", anthropicPageSize)
		if after != "" {
			path += "&after_id=" + url.QueryEscape(after)
		}
		body, err := l.s.fetchListing(ctx, t, path, header, "x-api-key")
		if err != nil {
			return nil, fmt.Errorf("anthropic list: vendor %s: %w", t.Vendor, err)
		}
		var p anthropicPage
		if err := json.Unmarshal(body, &p); err != nil || p.Data == nil || p.HasMore == nil {
			return nil, fmt.Errorf("anthropic list: vendor %s: the answer is not an Anthropic model list page", t.Vendor)
		}
		if entries += len(p.Data); entries > maxListed {
			return nil, fmt.Errorf("anthropic list: vendor %s: more than %d entries", t.Vendor, maxListed)
		}
		for _, raw := range p.Data {
			if m, ok := anthropicEntry(raw); ok {
				out = append(out, m)
			}
		}
		if !*p.HasMore || p.LastID == nil || *p.LastID == "" {
			return out, nil
		}
		after = *p.LastID
	}
}

// anthropicEntry is one entry as a listed model; ok is false for an entry that does not decode, or whose id
// is missing, empty, longer than 200 bytes or holds a space, a control or a format character. Its canonical_id
// is kept only when it is an identity (<lab>/<model>): the offer rule then links the id to it. Anthropic's own
// canonical_id today is a dated vendor id, which is not one.
func anthropicEntry(raw json.RawMessage) (core.ListedModel, bool) {
	var e anthropicModel
	if json.Unmarshal(raw, &e) != nil || e.ID == nil {
		return core.ListedModel{}, false
	}
	id := *e.ID
	if id == "" || len(id) > anthropicMaxID || strings.ContainsFunc(id, badIDRune) {
		return core.ListedModel{}, false
	}
	l := core.ListedModel{ID: id, Status: anthropicStatus(e.Lifecycle, e.RetiresAt),
		DeprecatedAt: utcDay(e.DeprecatedAt), RetiresAt: utcDay(e.RetiresAt)}
	if e.CanonicalID != nil && core.ValidIdentity(*e.CanonicalID) {
		l.Canonical = *e.CanonicalID
	}
	return l, true
}

// anthropicStatus is an entry's status: retired when lifecycle says so; deprecated when lifecycle says so or
// retires_at is set; ga when lifecycle is absent, null, "" or active; preview for preview, beta and any state
// bobr does not know, so an unknown state never counts as generally available.
func anthropicStatus(lifecycle, retiresAt *string) string {
	lc := ""
	if lifecycle != nil {
		lc = *lifecycle
	}
	switch {
	case lc == "retired":
		return "retired"
	case lc == "deprecated" || (retiresAt != nil && *retiresAt != ""):
		return "deprecated"
	case lc == "" || lc == "active":
		return "ga"
	default:
		return "preview"
	}
}

// utcDay is the UTC day (YYYY-MM-DD) of an RFC 3339 time or a YYYY-MM-DD date, and "" for anything else.
func utcDay(s *string) string {
	if s == nil {
		return ""
	}
	if t, err := time.Parse(time.RFC3339, *s); err == nil {
		return t.UTC().Format(time.DateOnly)
	}
	if t, err := time.Parse(time.DateOnly, *s); err == nil {
		return t.Format(time.DateOnly)
	}
	return ""
}
