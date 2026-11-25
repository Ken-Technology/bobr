// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"cmp"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	addText("price.changed", priceTextRender)
}

// priceTextData is the data of a price.changed notice: a registry model whose prices the catalog changed.
type priceTextData struct {
	Model     string            `json:"model"`
	Catalog   string            `json:"catalog"`
	Changes   []priceTextChange `json:"changes"` // one per changed amount, the model's own first, then the route in order
	SourceURL string            `json:"source_url,omitempty"`
	AsOf      string            `json:"as_of,omitempty"`
	Predicted core.Estimate     `json:"predicted"`
}

// priceTextChange is one changed amount of one price, or a change of its unit kind.
type priceTextChange struct {
	Where      string  `json:"where"` // the route vendor whose price it is, or "model" for the model's own price
	Field      string  `json:"field"` // input, cache_read, cache_write, cache_write_long, reasoning, output, per_unit, unit_kind, ...
	Before     float64 `json:"before"`
	After      float64 `json:"after"`
	BeforeKind string  `json:"before_kind,omitempty"` // unit_kind only: the unit kinds, "" for none
	AfterKind  string  `json:"after_kind,omitempty"`
}

const (
	// priceTextWhereModel is the where of a change to the model's own price.
	priceTextWhereModel = "model"
	// priceTextUnitKind is the field of a change of the unit kind, which has no amount.
	priceTextUnitKind = "unit_kind"
)

// priceTextLabels is how a field reads in the text, as the family.moved text names the classes.
var priceTextLabels = map[string]string{
	"cache_read": "cache read", "cache_write": "cache write", "cache_write_long": "long cache write", "per_unit": "per unit",
	"audio_input": "audio input", "image_input": "image input", "audio_output": "audio output", "image_output": "image output",
	priceTextUnitKind: "unit kind",
}

// priceTextUnset are the fields whose 0 is no rate of their own: the class bills at another rate (cache reads and
// writes at input, long cache writes at the cache write rate, reasoning at output), so 0 reads "unset", not $0.
var priceTextUnset = map[string]bool{"cache_read": true, "cache_write": true, "cache_write_long": true, "reasoning": true}

// priceTextAmount is "input $3 -> $2.4", "cache read unset -> $0.3" or "unit kind image -> second"; with label
// false, the change alone: "$0.01 -> $0.02".
func priceTextAmount(c priceTextChange, label bool) string {
	var change string
	switch {
	case c.Field == priceTextUnitKind:
		change = cmp.Or(c.BeforeKind, "none") + " -> " + cmp.Or(c.AfterKind, "none")
		label = true
	default:
		value := func(v float64) string {
			if v == 0 && priceTextUnset[c.Field] {
				return "unset"
			}
			return formatPrice(v)
		}
		change = value(c.Before) + " -> " + value(c.After)
	}
	if !label {
		return change
	}
	name := c.Field
	if l, ok := priceTextLabels[c.Field]; ok {
		name = l
	}
	return name + " " + change
}

// priceTextAmounts is "input $3 -> $2.4, output $12 -> $10": a where's changes, in the order given.
func priceTextAmounts(changes []priceTextChange) string {
	parts := make([]string, len(changes))
	for i, c := range changes {
		parts[i] = priceTextAmount(c, true)
	}
	return strings.Join(parts, ", ")
}

// priceTextPerUnit reports whether a change is of the price per unit: its amount or its unit kind.
func priceTextPerUnit(c priceTextChange) bool {
	return c.Field == "per_unit" || c.Field == priceTextUnitKind
}

// priceTextByWhere groups changes by where, each where in the order it first appears.
func priceTextByWhere(changes []priceTextChange) (order []string, by map[string][]priceTextChange) {
	by = map[string][]priceTextChange{}
	for _, c := range changes {
		if _, ok := by[c.Where]; !ok {
			order = append(order, c.Where)
		}
		by[c.Where] = append(by[c.Where], c)
	}
	return order, by
}

// priceTextRender is the text of a price.changed notice, from its data only. Data that does not decode to a
// model's change is "price.changed: <subject>".
func priceTextRender(n core.Notice) string {
	var d priceTextData
	if err := json.Unmarshal(n.Data, &d); err != nil || d.Model == "" {
		return n.Type + ": " + n.Subject
	}
	lines := []string{fmt.Sprintf("%s's catalog prices changed (%s).", d.Model, d.Catalog)}
	order, by := priceTextByWhere(d.Changes)
	for _, where := range order {
		on := " on " + where
		if where == priceTextWhereModel {
			on = ""
		}
		var tokens, units []string
		for _, c := range by[where] {
			if priceTextPerUnit(c) {
				units = append(units, priceTextAmount(c, false))
			} else {
				tokens = append(tokens, priceTextAmount(c, true))
			}
		}
		if len(tokens) > 0 {
			lines = append(lines, "Price per million tokens"+on+": "+strings.Join(tokens, ", ")+".")
		}
		if len(units) > 0 {
			lines = append(lines, "Price per unit"+on+": "+strings.Join(units, ", ")+".")
		}
	}
	lines = append(lines, changeSentence(d.Predicted))
	for _, note := range d.Predicted.Notes {
		lines = append(lines, "Note: "+note+".")
	}
	switch {
	case d.SourceURL != "" && d.AsOf != "":
		lines = append(lines, fmt.Sprintf("Source: %s (as of %s).", d.SourceURL, d.AsOf))
	case d.SourceURL != "":
		lines = append(lines, "Source: "+d.SourceURL+".")
	case d.AsOf != "":
		lines = append(lines, "As of "+d.AsOf+".")
	}
	lines = append(lines, "A price with source manual is never changed by the catalog.")
	return strings.Join(lines, "\n")
}
