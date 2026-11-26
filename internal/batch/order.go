// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import (
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"slices"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The Orderer step: a vendor batch's rows sorted so that rows sharing a prompt prefix sit together, which helps a
// vendor's prompt cache serve the rows after the first.

// prefixOrder sorts a vendor batch's rows by the hashes of their tools, system prompt and first message, compared
// in that order, so rows that share a prompt prefix sit together: rows that share tools and a system prompt sit
// next to each other even when their first messages differ, and rows that also share the first message sit
// together inside that run. At each of the three levels the groups go in the order of their first row, so rows
// that share nothing keep their sequence order, and rows with equal keys keep it too (a stable sort). Rows with no
// chat request (embeddings) all have the zero key and keep their order.
type prefixOrder struct{}

func init() { registerStep(func(s *Steps, _ Deps) { s.Orderer = prefixOrder{} }) }

func (prefixOrder) Order(items []core.BatchItem) []int {
	// rank[i][lvl] is the index of the first item whose key equals item i's on levels 0 to lvl.
	rank := make([][3]int, len(items))
	first := [3]map[[3][32]byte]int{{}, {}, {}}
	for i, it := range items {
		key := prefixKey(it.Request)
		for lvl := range 3 {
			var k [3][32]byte
			copy(k[:lvl+1], key[:lvl+1])
			r, ok := first[lvl][k]
			if !ok {
				r = i
				first[lvl][k] = i
			}
			rank[i][lvl] = r
		}
	}
	idx := make([]int, len(items))
	for i := range idx {
		idx[i] = i
	}
	slices.SortStableFunc(idx, func(a, b int) int {
		for lvl := range 3 {
			if c := cmp.Compare(rank[a][lvl], rank[b][lvl]); c != 0 {
				return c
			}
		}
		return 0
	})
	return idx
}

// prefixKey is the zero key for a nil request, else the sha256 of the JSON of the tools, of the system parts and
// of the first message, each the zero hash when the request has none.
func prefixKey(r *core.Request) [3][32]byte {
	var k [3][32]byte
	if r == nil {
		return k
	}
	if len(r.Tools) > 0 {
		k[0] = hashJSON(r.Tools)
	}
	if len(r.System) > 0 {
		k[1] = hashJSON(r.System)
	}
	if len(r.Messages) > 0 {
		k[2] = hashJSON(r.Messages[0])
	}
	return k
}

// hashJSON is the sha256 of v's JSON. A value that does not encode hashes as nothing: the request was encoded
// when its row was stored, so that never happens.
func hashJSON(v any) [32]byte {
	b, _ := json.Marshal(v)
	return sha256.Sum256(b)
}
