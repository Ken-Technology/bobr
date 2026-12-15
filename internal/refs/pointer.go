// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package refs

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// Rewrite sets the value at the RFC 6901 pointer path of spec and returns the new spec. A missing object key on the
// way is created, so an operation with no settings gets them; an array index must exist, or be "-" to append. Numbers
// keep their text; object keys come back sorted, as encoding/json writes a map.
func Rewrite(spec json.RawMessage, path string, value any) (json.RawMessage, error) {
	return change(spec, path, value, false)
}

// Remove deletes the object key or the array element at path. A missing object key, on the way or at the end, is no
// error; a missing array element is.
func Remove(spec json.RawMessage, path string) (json.RawMessage, error) {
	return change(spec, path, nil, true)
}

// unescape turns a pointer token back into the key it names: "~1" is "/" and "~0" is "~", in that order.
var unescape = strings.NewReplacer("~1", "/", "~0", "~")

func change(spec json.RawMessage, path string, value any, remove bool) (json.RawMessage, error) {
	if !strings.HasPrefix(path, "/") {
		return nil, fmt.Errorf("pointer %q must start with /", path)
	}
	tokens := strings.Split(path[1:], "/")
	for i, tok := range tokens {
		tokens[i] = unescape.Replace(tok)
	}
	var root any = map[string]any{}
	if len(bytes.TrimSpace(spec)) > 0 {
		dec := json.NewDecoder(bytes.NewReader(spec))
		dec.UseNumber() // numbers keep their text
		if err := dec.Decode(&root); err != nil {
			return nil, err
		}
	}
	out, err := set(root, tokens, value, remove, path)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false) // "<" and ">" stay as written, as in an alert's condition
	if err := enc.Encode(out); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

// set returns node with the value at tokens set, or removed.
func set(node any, tokens []string, value any, remove bool, path string) (any, error) {
	tok, last := tokens[0], len(tokens) == 1
	switch n := node.(type) {
	case map[string]any:
		if last {
			if remove {
				delete(n, tok)
			} else {
				n[tok] = value
			}
			return n, nil
		}
		child, ok := n[tok]
		if !ok || child == nil {
			if remove {
				return n, nil
			}
			child = map[string]any{}
		}
		c, err := set(child, tokens[1:], value, remove, path)
		if err != nil {
			return nil, err
		}
		n[tok] = c
		return n, nil
	case []any:
		if tok == "-" && last && !remove {
			return append(n, value), nil
		}
		i, ok := index(tok)
		if !ok || i >= len(n) {
			return nil, fmt.Errorf("pointer %s: no element %s", path, tok)
		}
		if last {
			if remove {
				return slices.Delete(n, i, i+1), nil
			}
			n[i] = value
			return n, nil
		}
		c, err := set(n[i], tokens[1:], value, remove, path)
		if err != nil {
			return nil, err
		}
		n[i] = c
		return n, nil
	}
	return nil, fmt.Errorf("pointer %s: %q is inside a value that is not an object or a list", path, tok)
}

// index reads an array index token: "0", or digits with no leading zero.
func index(tok string) (int, bool) {
	if tok == "" || len(tok) > 1 && tok[0] == '0' || strings.TrimLeft(tok, "0123456789") != "" {
		return 0, false
	}
	i, err := strconv.Atoi(tok)
	return i, err == nil
}
