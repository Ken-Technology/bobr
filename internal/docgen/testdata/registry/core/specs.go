// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"encoding/json"
	"time"

	"example.com/fixture/other"
)

// Color is a color.
type Color string

const (
	ColorNone Color = "" // unset
	ColorRed  Color = "red"
	ColorBlue Color = "blue"
)

// Base holds the fields every spec shares.
type Base struct {
	Owner string `json:"owner,omitempty"` // who owns it
	Note  string `json:"note,omitempty"`  // hidden by the note of the spec that embeds it
}

// Tree is a map type that holds itself.
type Tree map[string]Tree

// ASpec is the spec of an a object.
type ASpec struct {
	Base
	// Name is the a's name.
	Name   string `json:"name"` // never empty
	Secret string `json:"-"`
	Plain  bool
	Items  []Item          `json:"items,omitempty"` // the items, in order
	Counts map[string]int  `json:"counts,omitempty"`
	Color  Color           `json:"color,omitempty"`
	When   time.Time       `json:"when,omitzero"`
	Raw    json.RawMessage `json:"raw,omitempty"`
	Wait   time.Duration   `json:"wait,omitempty"`
	Extra  *other.Extra    `json:"extra,omitempty"`
	Note   string          `json:"note,omitempty"`  // the a's own note
	Swaps  map[Color]Color `json:"swaps,omitempty"` // what each color turns into
	Tree   Tree            `json:"tree,omitempty"`
	hidden string
}

// BSpec is the spec of a b object.
type BSpec struct {
	Level uint8   `json:"level"`
	Ratio float64 `json:"ratio"`
	Item  *Item   `json:"item,omitempty"`
}

// Item is one item.
type Item struct {
	ID  string `json:"id"`
	Sub []Item `json:"sub,omitempty"` // items inside it
}
