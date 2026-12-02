// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"reflect"
	"strconv"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	register(Command{
		Path:    []string{"prompt", "bind"},
		Summary: "Bind a prompt to a chat operation or one of its variants: name, name@label or name@vN",
		Args: []Arg{
			{Name: "operation", Kind: ArgString, Positional: true, Required: true, Help: "operation name, like support.reply"},
			{Name: "prompt", Kind: ArgString, Positional: true, Required: true,
				Help: "the prompt: name (its production label), name@label, or name@vN to pin version N"},
			{Name: "variant", Kind: ArgString, Help: "bind it to this variant of the operation instead of the operation itself"},
		},
		Write: true,
		Build: func(v Values) (Request, error) {
			ref, err := parsePromptRef(v.String("prompt"))
			if err != nil {
				return Request{}, err
			}
			return bindRequest(v, ref), nil
		},
		Print: printPromptBind,
	})
	register(Command{
		Path:    []string{"prompt", "unbind"},
		Summary: "Remove the prompt binding of an operation or one of its variants",
		Args: []Arg{
			{Name: "operation", Kind: ArgString, Positional: true, Required: true, Help: "operation name, like support.reply"},
			{Name: "variant", Kind: ArgString, Help: "unbind this variant of the operation instead of the operation itself"},
		},
		Write: true,
		Build: func(v Values) (Request, error) { return bindRequest(v, nil), nil },
		Print: printPromptBind,
	})
}

// bindRequest is the PUT /admin/v1/operations/{name}/prompt of bind (ref set) or unbind (ref nil).
func bindRequest(v Values, ref *core.PromptRef) Request {
	body := map[string]any{"prompt": ref}
	if s := v.String("variant"); s != "" {
		body["variant"] = s
	}
	return Request{Method: "PUT", Path: "/admin/v1/operations/" + url.PathEscape(v.String("operation")) + "/prompt", Body: body}
}

// parsePromptRef reads name, name@label or name@vN. It splits at the last @: none is the name alone (its production
// label); v and digits with no leading zero is a version; anything else is a label.
func parsePromptRef(s string) (*core.PromptRef, error) {
	name, after, found := s, "", false
	if i := strings.LastIndexByte(s, '@'); i >= 0 {
		name, after, found = s[:i], s[i+1:], true
	}
	if !core.ValidPromptName(name) {
		return nil, fmt.Errorf("%q is not a prompt name: segments of a-z, 0-9, '.', '_' and '-', joined by '/'", name)
	}
	ref := &core.PromptRef{Name: name}
	switch {
	case !found:
	case after == "":
		return nil, fmt.Errorf("%q has nothing after @: give a label (name@production) or a version (name@v3)", s)
	case isVersion(after):
		ref.Version, _ = strconv.ParseInt(after[1:], 10, 64)
	case core.ValidPromptLabel(after) || after == core.LatestLabel:
		ref.Label = after
	default:
		return nil, fmt.Errorf("%q after @ is neither a label nor a version like v3", after)
	}
	return ref, nil
}

// isVersion reports whether s is v and a whole number of 1 or more with no leading zero.
func isVersion(s string) bool {
	if len(s) < 2 || s[0] != 'v' || s[1] == '0' || len(s) > 19 {
		return false
	}
	return strings.Trim(s[1:], "0123456789") == ""
}

// printPromptBind prints a bind or an unbind: "operation <op> now binds <ref>" (with " (variant <v>)") or "operation
// <op> binds no prompt", then " (change <id>)"; "operation <op> is unchanged (v<N>)", or "dry run: operation <op>
// would be version N; nothing was written".
func printPromptBind(w io.Writer, body []byte) error {
	var a writeAnswer
	if err := json.Unmarshal(body, &a); err != nil {
		return err
	}
	o := a.Object
	switch {
	case a.unchanged():
		_, err := fmt.Fprintf(w, "operation %s is unchanged (v%d)\n", o.Name, o.Version)
		return err
	case a.Change.ID == 0:
		_, err := fmt.Fprintf(w, "dry run: operation %s would be version %d; nothing was written\n", o.Name, o.Version)
		return err
	}
	variant, ref, err := movedBinding(a.Change)
	if err != nil {
		return err
	}
	line := "operation " + o.Name + " binds no prompt"
	if ref != nil {
		line = "operation " + o.Name + " now binds " + core.PromptKey(*ref)
	}
	if variant != "" {
		line += " (variant " + variant + ")"
	}
	_, err = fmt.Fprintf(w, "%s (change %d)\n", line, a.Change.ID)
	return err
}

// movedBinding finds the block whose binding a change of an operation changed: "" for the operation's own settings,
// else the variant; and the binding after, nil for none. A change that moved no binding reads as the operation's own.
func movedBinding(c core.Change) (string, *core.PromptRef, error) {
	var before, after core.OperationSpec
	if !absent(c.Before) {
		if err := json.Unmarshal(c.Before, &before); err != nil {
			return "", nil, err
		}
	}
	if err := json.Unmarshal(c.After, &after); err != nil {
		return "", nil, err
	}
	if !reflect.DeepEqual(before.Settings.Prompt, after.Settings.Prompt) {
		return "", after.Settings.Prompt, nil
	}
	for _, v := range after.Variants {
		var was *core.PromptRef
		for _, b := range before.Variants {
			if b.Name == v.Name {
				was = b.Settings.Prompt
			}
		}
		if !reflect.DeepEqual(was, v.Settings.Prompt) {
			return v.Name, v.Settings.Prompt, nil
		}
	}
	return "", after.Settings.Prompt, nil
}
