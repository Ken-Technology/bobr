// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "encoding/json"

// pageBytes is the most JSON a page of a list answers, beyond its first item: 16 MiB. A route whose items can be large
// caps its pages by this as well as by count, so a page fits in the 64 MiB of an answer the CLI reads.
const pageBytes = 16 << 20

// fitPage answers how many of items, from the first, fit in budget bytes of JSON; the first always fits, so a page
// that holds anything holds at least one item. It measures each item with json.Marshal, which writes '<', '>' and '&'
// as six bytes each, as writeJSON does, so an item counts the bytes it takes in the answer. An item that does not
// encode counts nothing here; writeJSON fails on it.
func fitPage[T any](items []T, budget int) int {
	size := 0
	for i, item := range items {
		b, _ := json.Marshal(item)
		if size += len(b); i > 0 && size > budget {
			return i
		}
	}
	return len(items)
}
