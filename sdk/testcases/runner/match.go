// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package runner

import (
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"sort"
)

const (
	AnyValue      = "<any>"      // matches any value but a missing key or null
	AbsentValue   = "<absent>"   // matches only a missing key or null
	PositiveValue = "<positive>" // matches only a number greater than zero
)

// Match returns one line per difference between the pattern want and got, each starting with its
// JSON path ("$.usage.input_tokens: want 12, got 11"); none means they match.
//
// got is decoded JSON. An object matches when every key of want matches the same key of got (other
// keys of got are ignored); "<any>" matches any value but a missing key or null; "<absent>" matches
// only a missing key or null; "<positive>" matches only a number greater than zero; an array matches
// an array of the same length, element by element; numbers match when they differ by at most 1e-9;
// anything else must be equal.
func Match(want, got any) []string {
	var out []string
	match("$", want, got, &out)
	return out
}

func match(path string, want, got any, out *[]string) {
	switch w := want.(type) {
	case string:
		switch w {
		case AnyValue:
			if got == nil {
				*out = append(*out, path+": want a value, got none")
			}
			return
		case AbsentValue:
			if got != nil {
				*out = append(*out, fmt.Sprintf("%s: want no value, got %s", path, show(got)))
			}
			return
		case PositiveValue:
			if g, ok := got.(float64); !ok || g <= 0 {
				*out = append(*out, fmt.Sprintf("%s: want a number greater than zero, got %s", path, show(got)))
			}
			return
		}
	case map[string]any:
		g, ok := got.(map[string]any)
		if !ok {
			*out = append(*out, fmt.Sprintf("%s: want an object, got %s", path, show(got)))
			return
		}
		keys := make([]string, 0, len(w))
		for k := range w {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			match(path+"."+k, w[k], g[k], out)
		}
		return
	case []any:
		g, ok := got.([]any)
		if !ok || len(g) != len(w) {
			*out = append(*out, fmt.Sprintf("%s: want %s, got %s", path, show(want), show(got)))
			return
		}
		for i := range w {
			match(fmt.Sprintf("%s[%d]", path, i), w[i], g[i], out)
		}
		return
	case float64:
		if g, ok := got.(float64); ok && math.Abs(g-w) <= 1e-9 {
			return
		}
		*out = append(*out, fmt.Sprintf("%s: want %s, got %s", path, show(want), show(got)))
		return
	}
	if !reflect.DeepEqual(want, got) {
		*out = append(*out, fmt.Sprintf("%s: want %s, got %s", path, show(want), show(got)))
	}
}

func show(v any) string {
	if v == nil {
		return "nothing"
	}
	b, _ := json.Marshal(v)
	return string(b)
}
