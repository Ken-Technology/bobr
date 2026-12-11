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
	return withClaimBody(body, extra, func(have, want json.RawMessage, path string) (json.RawMessage, error) {
		if !SameJSON(have, want) {
			return nil, claimConflict(path)
		}
		return have, nil
	})
}

// WithClaimBodyDeep is WithClaimBody for a body whose vendor options and a privacy claim's can share one nested
// object, such as an AI-SDK gateway's providerOptions, which holds a model maker's options next to the gateway's
// own no-training switch. Where body and the claim both hold a JSON object under the same key, the two merge key by
// key, recursively. Any other value both hold must be the same JSON (SameJSON), else the error names its dotted
// path: "writes providerOptions.gateway.disallowPromptTraining, which a privacy claim sets to another value".
// Arrays compare whole. Every leaf of the claim is in the result, so the claim always holds. It is a separate
// function because elsewhere a body's object that shares a key with a claim's is refused, not merged.
func WithClaimBodyDeep(body []byte, extra map[string]json.RawMessage) ([]byte, error) {
	return withClaimBody(body, extra, mergeClaim)
}

// withClaimBody adds each top-level field of extra to body, the JSON object an adapter built; for a field body
// already holds, merge returns the value to keep or an error.
func withClaimBody(body []byte, extra map[string]json.RawMessage, merge func(have, want json.RawMessage, path string) (json.RawMessage, error)) ([]byte, error) {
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
			kept, err := merge(have, v, k)
			if err != nil {
				return nil, err
			}
			top[k] = kept
			continue
		}
		top[k] = v
	}
	return json.Marshal(top)
}

// mergeClaim is the value at path when the body holds have and the claim want: two objects merge key by key, in
// sorted key order, with mergeClaim on each key both hold; any other pair must be the same JSON.
func mergeClaim(have, want json.RawMessage, path string) (json.RawMessage, error) {
	h, okH := jsonObject(have)
	w, okW := jsonObject(want)
	if !okH || !okW {
		if !SameJSON(have, want) {
			return nil, claimConflict(path)
		}
		return have, nil
	}
	for _, k := range slices.Sorted(maps.Keys(w)) {
		if hv, written := h[k]; written {
			kept, err := mergeClaim(hv, w[k], path+"."+k)
			if err != nil {
				return nil, err
			}
			h[k] = kept
			continue
		}
		h[k] = w[k]
	}
	return json.Marshal(h)
}

// jsonObject decodes raw when it is a JSON object, a value whose first non-space byte is "{".
func jsonObject(raw json.RawMessage) (map[string]json.RawMessage, bool) {
	if t := bytes.TrimLeft(raw, " \t\r\n"); len(t) == 0 || t[0] != '{' {
		return nil, false
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil || m == nil {
		return nil, false
	}
	return m, true
}

// claimConflict is the error of a body that writes path, which a privacy claim sets to another value.
func claimConflict(path string) error {
	return fmt.Errorf("writes %s, which a privacy claim sets to another value", path)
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
