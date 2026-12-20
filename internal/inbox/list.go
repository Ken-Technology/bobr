// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package inbox

import (
	"cmp"
	"context"
	"encoding/base64"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// ListQuery selects one page of the inbox.
type ListQuery struct {
	State  string    // "": open
	Kinds  []string  // nil: every kind
	Since  time.Time // updated at or after; zero: any time
	Limit  int       // 0: 50; at most 500
	Cursor string    // "" or the NextCursor of the previous page
}

// Counts are the project's inbox totals, whatever a query's filters.
type Counts struct {
	Open        int            `json:"open"`         // items that need a person
	AutoApplied int            `json:"auto_applied"` // items bobr applied on its own, updated in the last 7 days
	Dismissed   int            `json:"dismissed"`    // stored dismissed items
	ByKind      map[string]int `json:"by_kind"`      // open items per kind; a kind with none is left out
	ByGroup     map[string]int `json:"by_group"`     // open items per group; a group with none is left out
}

// Page is one page of the inbox.
type Page struct {
	Items       []core.InboxItem `json:"items"` // newest first; never nil
	Counts      Counts           `json:"counts"`
	NextCursor  string           `json:"next_cursor"` // "" on the last page
	Unavailable []string         `json:"unavailable"` // the kinds whose items could not be read; never nil
	Truncated   bool             `json:"truncated"`   // the stored read reached storedCap: older stored items may be left out
	// ReviewUnrouted is how many open unmatched ids of the review queue the inbox leaves out because no route of the
	// project sends them (reviewSplit), whatever the query.
	ReviewUnrouted int `json:"review_unrouted"`
	// ReviewUnroutedPrices is how many open guard items about one offer's price a catalog source held the inbox leaves
	// out because no model of the project uses the offer (reviewSplitLeft), whatever the query.
	ReviewUnroutedPrices int `json:"review_unrouted_prices"`
}

const (
	defaultLimit = 50
	maxLimit     = 500
	storedCap    = 1000 // the most rows one store read answers: the newest stored items of one state a list reads
	autoWindow   = 7 * 24 * time.Hour
)

// List answers one page of the project's inbox:
//  1. run every collector (cached cacheTTL per project) and drop each derived item whose key has a stored row,
//     in any state: that row (a dismissal, or the stored item itself) wins;
//  2. read the stored rows of the state, kinds and since asked (the newest storedCap; Truncated says when the read
//     reached it);
//  3. keep the derived items of that state and kinds updated at or after since (only open and auto_applied
//     derived items exist; every other state lists stored rows only);
//  4. sort newest first (UpdatedAt; a derived item's is its CreatedAt), then by id;
//  5. cut the page at the cursor's offset, and run the enrichers on the page's items.
//
// The counts, ReviewUnrouted and ReviewUnroutedPrices cover the whole project, whatever the filters.
func (s *Service) List(ctx context.Context, project string, q ListQuery) (Page, error) {
	state := cmp.Or(q.State, core.InboxOpen)
	if !slices.Contains(core.InboxStates, state) {
		return Page{}, core.Errorf(core.ErrInvalid, "state must be open, auto_applied, applied, dismissed or undone")
	}
	for _, k := range q.Kinds {
		if !slices.Contains(core.InboxKinds, k) {
			return Page{}, core.Errorf(core.ErrInvalid, "kind must be one of %s", strings.Join(core.InboxKinds, ", "))
		}
	}
	limit := q.Limit
	if limit <= 0 {
		limit = defaultLimit
	}
	limit = min(limit, maxLimit)
	offset, err := decodeCursor(q.Cursor)
	if err != nil {
		return Page{}, err
	}

	set := s.collect(ctx, project)
	live, err := s.undismissed(ctx, project, set.items)
	if err != nil {
		return Page{}, err
	}
	stored, err := s.d.Store.ListInboxItems(ctx, core.InboxQuery{Project: project, States: []string{state}, Kinds: q.Kinds,
		Since: q.Since, Limit: storedCap})
	if err != nil {
		return Page{}, err
	}
	all := make([]core.InboxItem, 0, len(stored)+len(live))
	for _, it := range stored {
		all = append(all, present(it))
	}
	for _, it := range live {
		if it.State == state && (len(q.Kinds) == 0 || slices.Contains(q.Kinds, it.Kind)) && !it.UpdatedAt.Before(q.Since) {
			all = append(all, it)
		}
	}
	slices.SortStableFunc(all, func(a, b core.InboxItem) int {
		if c := b.UpdatedAt.Compare(a.UpdatedAt); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})

	counts, err := s.counts(ctx, project, live)
	if err != nil {
		return Page{}, err
	}
	page := Page{Items: []core.InboxItem{}, Counts: counts, Unavailable: append([]string{}, set.unavailable...),
		Truncated: len(stored) >= storedCap, ReviewUnrouted: set.unrouted.IDs, ReviewUnroutedPrices: set.unrouted.Prices}
	if offset < len(all) {
		end := min(offset+limit, len(all))
		page.Items = slices.Clone(all[offset:end])
		if end < len(all) {
			page.NextCursor = encodeCursor(end)
		}
	}
	for _, e := range s.enrichers {
		e(ctx, project, page.Items)
	}
	return page, nil
}

// undismissed answers the derived items whose key has no stored row, presented. It reads the rows of their keys
// storedCap keys at a time: each key has at most one row, so no read is cut short.
func (s *Service) undismissed(ctx context.Context, project string, derived []core.InboxItem) ([]core.InboxItem, error) {
	if len(derived) == 0 {
		return nil, nil
	}
	keys := make([]string, 0, len(derived))
	for _, it := range derived {
		keys = append(keys, it.ID)
	}
	hidden := map[string]bool{}
	for chunk := range slices.Chunk(keys, storedCap) {
		rows, err := s.d.Store.ListInboxItems(ctx, core.InboxQuery{Project: project, Keys: chunk})
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			hidden[r.ID] = true
		}
	}
	live := make([]core.InboxItem, 0, len(derived))
	for _, it := range derived {
		if !hidden[it.ID] {
			live = append(live, present(it))
		}
	}
	return live, nil
}

// counts are the project's totals: open and dismissed over every stored row, auto_applied over the rows updated in
// the last 7 days, plus the derived items no stored row hides.
func (s *Service) counts(ctx context.Context, project string, live []core.InboxItem) (Counts, error) {
	now := s.d.Clock.Now()
	c := Counts{ByKind: map[string]int{}, ByGroup: map[string]int{}}
	open := func(kind string, n int) {
		if n == 0 {
			return
		}
		c.Open += n
		c.ByKind[kind] += n
		c.ByGroup[core.InboxGroupOf(kind)] += n
	}
	all, err := s.d.Store.CountInboxItems(ctx, project, time.Time{})
	if err != nil {
		return Counts{}, err
	}
	for kind, states := range all {
		open(kind, states[core.InboxOpen])
		c.Dismissed += states[core.InboxDismissed]
	}
	recent, err := s.d.Store.CountInboxItems(ctx, project, now.Add(-autoWindow))
	if err != nil {
		return Counts{}, err
	}
	for _, states := range recent {
		c.AutoApplied += states[core.InboxAutoApplied]
	}
	for _, it := range live {
		switch {
		case it.State == core.InboxOpen:
			open(it.Kind, 1)
		case it.State == core.InboxAutoApplied && !it.UpdatedAt.Before(now.Add(-autoWindow)):
			c.AutoApplied++
		}
	}
	return c, nil
}

// A cursor is the offset of the next page's first item, base64url without padding: opaque to callers.
func encodeCursor(offset int) string {
	return base64.RawURLEncoding.EncodeToString([]byte(strconv.Itoa(offset)))
}

func decodeCursor(c string) (int, error) {
	if c == "" {
		return 0, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(c)
	n, err2 := strconv.Atoi(string(raw))
	if err != nil || err2 != nil || n < 1 {
		return 0, core.Errorf(core.ErrInvalid, "cursor is not valid")
	}
	return n, nil
}
