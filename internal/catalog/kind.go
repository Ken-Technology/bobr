// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"slices"
	"strconv"
	"text/tabwriter"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The generic object commands: get, list, set, delete and revert, for an object of any kind.

// settingsName is the name of the one settings object of a project.
const settingsName = "project"

var (
	kindArg = Arg{Name: "kind", Kind: ArgString, Positional: true, Required: true,
		Help: "the object kind: " + core.JoinKinds(core.AllKinds)}
	nameArg = Arg{Name: "name", Kind: ArgString, Positional: true,
		Help: "the object name; for settings it is project, the default"}
	expectedVersionArg = Arg{Name: "expected-version", Kind: ArgInt,
		Help: "write only when the object is at this version, else answer conflict; 0 means it must not exist yet"}
)

func init() {
	register(Command{
		Path:    []string{"get"},
		Summary: "Show one registry object of any kind",
		Args:    []Arg{kindArg, nameArg},
		Build: func(v Values) (Request, error) {
			kind, name, err := kindAndName(v, "get")
			if err != nil {
				return Request{}, err
			}
			return getObject(kind, name), nil
		},
		Print: printGot,
	})
	register(Command{
		Path:    []string{"list"},
		Summary: "List the registry objects of one kind",
		Args:    []Arg{kindArg},
		Build: func(v Values) (Request, error) {
			kind, err := objectKind(v)
			if err != nil {
				return Request{}, err
			}
			return Request{Method: "GET", Path: "/admin/v1/objects/" + string(kind)}, nil
		},
		Print: printObjects,
	})
	register(Command{
		Path:    []string{"set"},
		Summary: "Change a registry object of any kind: merge a JSON patch into it, or write its whole spec",
		Args: []Arg{kindArg, nameArg,
			{Name: "patch", Kind: ArgString, Help: `a JSON merge patch: one JSON object, given as text, like {"price":{"input":2}}; ` +
				`null removes a field; give this or --spec`},
			{Name: "spec", Kind: ArgString, Help: "the whole spec: one JSON object, given as text; creates the object when it does not exist; " +
				"give this or --patch"},
			expectedVersionArg,
		},
		Write:       true,
		NeedsReason: true,
		Build: func(v Values) (Request, error) {
			kind, name, err := kindAndName(v, "set")
			if err != nil {
				return Request{}, err
			}
			if v.Has("patch") == v.Has("spec") {
				return Request{}, errors.New("give exactly one of --patch and --spec")
			}
			field, method := "patch", "PATCH"
			if v.Has("spec") {
				field, method = "spec", "PUT"
			}
			obj, err := jsonObject(v.String(field))
			if err != nil {
				return Request{}, fmt.Errorf("--%s must be a JSON object: %v", field, err)
			}
			body := map[string]any{field: obj}
			if v.Has("expected-version") {
				body["expected_version"] = v.Int("expected-version")
			}
			return Request{Method: method, Path: objectPath(kind, name), Body: body}, nil
		},
		Print: printWrite,
	})
	register(Command{
		Path:        []string{"delete"},
		Summary:     "Delete a registry object of any kind; revert brings it back",
		Args:        []Arg{kindArg, nameArg, expectedVersionArg},
		Write:       true,
		NeedsReason: true,
		Build: func(v Values) (Request, error) {
			kind, name, err := kindAndName(v, "delete")
			if err != nil {
				return Request{}, err
			}
			req := Request{Method: "DELETE", Path: objectPath(kind, name)}
			if v.Has("expected-version") {
				req.Query = url.Values{"expected_version": {strconv.Itoa(v.Int("expected-version"))}}
			}
			return req, nil
		},
		Print: printWrite,
	})
	register(Command{
		Path:    []string{"revert"},
		Summary: "Undo the newest change of a registry object of any kind",
		Args:    []Arg{kindArg, nameArg},
		Write:   true,
		Build: func(v Values) (Request, error) {
			kind, name, err := kindAndName(v, "revert")
			if err != nil {
				return Request{}, err
			}
			return Request{Method: "POST", Path: objectPath(kind, name) + "/revert"}, nil
		},
		Print: printWrite,
	})
}

// objectKind reads the kind argument: one of core.AllKinds.
func objectKind(v Values) (core.Kind, error) {
	k := core.Kind(v.String("kind"))
	if slices.Contains(core.AllKinds, k) {
		return k, nil
	}
	return "", fmt.Errorf("kind must be one of %s, not %q", core.JoinKinds(core.AllKinds), k)
}

// kindAndName reads the kind and name arguments of the command named word. name defaults to project for settings.
func kindAndName(v Values, word string) (core.Kind, string, error) {
	kind, err := objectKind(v)
	if err != nil {
		return "", "", err
	}
	name := v.String("name")
	if name == "" && kind == core.KindSettings {
		name = settingsName
	}
	if name == "" {
		return "", "", fmt.Errorf("<name> is required: bobr %s <kind> <name>", word)
	}
	return kind, name, nil
}

// jsonObject returns s when it is one JSON object.
func jsonObject(s string) (json.RawMessage, error) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal([]byte(s), &obj); err != nil {
		return nil, err
	}
	if obj == nil {
		return nil, errors.New("null is not an object")
	}
	return json.RawMessage(s), nil
}

// printGot is printObject, except for the settings object when none is stored (before its first write, or after
// a delete), which bobr answers as version 0 with an empty spec, and no author or time.
func printGot(w io.Writer, body []byte) error {
	var o core.Object
	if err := json.Unmarshal(body, &o); err != nil {
		return err
	}
	if o.Version != 0 {
		if err := printObject(w, body); err != nil {
			return err
		}
		return printExemptions(w, o, time.Now())
	}
	var spec bytes.Buffer
	if err := json.Indent(&spec, o.Spec, "", "  "); err != nil {
		return err
	}
	_, err := fmt.Fprintf(w, "%s %s, version 0: not stored (never written, or deleted)\n%s\n", o.Kind, o.Name, spec.String())
	return err
}

// printObjects prints one line per object: its name, version, and when and by whom it was last written.
func printObjects(w io.Writer, body []byte) error {
	var objs []core.Object
	if err := json.Unmarshal(body, &objs); err != nil {
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tVERSION\tUPDATED_AT\tUPDATED_BY")
	for _, o := range objs {
		fmt.Fprintf(tw, "%s\t%d\t%s\t%s\n", o.Name, o.Version, o.UpdatedAt.UTC().Format(time.RFC3339), o.UpdatedBy)
	}
	return tw.Flush()
}
