// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package base

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
)

// WithClaimBody adds each top-level field of a privacy claim's request body (Target.ExtraBody) to body, the JSON
// object the adapter built. A field body already holds must hold the same JSON value: a different one is an error,
// since sending either value breaks the claim or the request, and the adapter returns it as kind privacy before
// anything is sent. With no fields, body comes back as it is. The error message follows the name of what wrote
// body, such as "mapping.evaluation.request writes zdr, which a privacy claim sets to another value".
func WithClaimBody(body []byte, extra map[string]json.RawMessage) ([]byte, error) {
	if len(extra) == 0 {
		return body, nil
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(body, &top); err != nil || top == nil {
		return nil, errors.New("is not a JSON object")
	}
	for _, k := range slices.Sorted(maps.Keys(extra)) {
		v := extra[k]
		if !json.Valid(v) {
			return nil, fmt.Errorf("cannot add %s, which a privacy claim sets: its value is not JSON", k)
		}
		if have, written := top[k]; written {
			if !SameJSON(have, v) {
				return nil, fmt.Errorf("writes %s, which a privacy claim sets to another value", k)
			}
			continue
		}
		top[k] = v
	}
	return json.Marshal(top)
}

// SameJSON reports whether a and b are the same JSON value. Numbers compare by their text, so two numbers a float64
// cannot tell apart still differ, and 1 and 1.0 differ too: a doubt fails closed.
func SameJSON(a, b json.RawMessage) bool {
	x, okA := exactJSON(a)
	y, okB := exactJSON(b)
	return okA && okB && reflect.DeepEqual(x, y)
}

// exactJSON decodes raw with its numbers as json.Number.
func exactJSON(raw json.RawMessage) (any, bool) {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var v any
	return v, d.Decode(&v) == nil
}
