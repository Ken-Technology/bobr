// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

func objectPath(kind core.Kind, name string) string {
	return "/admin/v1/objects/" + string(kind) + "/" + url.PathEscape(name)
}

// putObject is the PUT for one registry object. create sends expected_version 0, so it fails with 409 when the object exists.
func putObject(kind core.Kind, name string, spec any, create bool) Request {
	body := map[string]any{"spec": spec}
	if create {
		body["expected_version"] = 0
	}
	return Request{Method: "PUT", Path: objectPath(kind, name), Body: body}
}

// getObject is the GET for one registry object.
func getObject(kind core.Kind, name string) Request {
	return Request{Method: "GET", Path: objectPath(kind, name)}
}

// settingsArgs are --model, --thinking, --max-tokens and --temperature.
var settingsArgs = []Arg{
	{Name: "model", Kind: ArgString, Help: "the model to run"},
	{Name: "thinking", Kind: ArgString, Help: "how much the model reasons: none, minimal, low, medium, high or max"},
	{Name: "max-tokens", Kind: ArgInt, Help: "the most output tokens a call may use"},
	{Name: "temperature", Kind: ArgFloat, Help: "the sampling temperature"},
}

// settingsFrom reads settingsArgs into a core.Settings, setting only the fields that were given.
func settingsFrom(v Values) core.Settings {
	s := core.Settings{
		Model:     v.String("model"),
		Thinking:  core.ThinkingLevel(v.String("thinking")),
		MaxTokens: v.Int("max-tokens"),
	}
	if v.Has("temperature") {
		t := v.Float("temperature")
		s.Temperature = &t
	}
	return s
}

// printWrite prints a write's answer: "<kind> <name> is now version N (change C)",
// "dry run: <kind> <name> would be version N; nothing was written", "<kind> <name> was deleted (change C)",
// or "<kind> <name> is unchanged" for a no_change answer.
func printWrite(w io.Writer, body []byte) error {
	var ans struct {
		Object  core.Object `json:"object"`
		Change  core.Change `json:"change"`
		Changed *bool       `json:"changed"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	o, c := ans.Object, ans.Change
	var err error
	switch {
	case ans.Changed != nil && !*ans.Changed:
		_, err = fmt.Fprintf(w, "%s %s is unchanged\n", o.Kind, o.Name)
	case c.ID == 0 && o.Deleted:
		_, err = fmt.Fprintf(w, "dry run: %s %s would be deleted; nothing was written\n", o.Kind, o.Name)
	case c.ID == 0:
		_, err = fmt.Fprintf(w, "dry run: %s %s would be version %d; nothing was written\n", o.Kind, o.Name, o.Version)
	case o.Deleted:
		_, err = fmt.Fprintf(w, "%s %s was deleted (change %d)\n", o.Kind, o.Name, c.ID)
	default:
		_, err = fmt.Fprintf(w, "%s %s is now version %d (change %d)\n", o.Kind, o.Name, o.Version, c.ID)
	}
	return err
}

// printObject prints "<kind> <name>, version N, updated by X at T" and then the spec as indented JSON.
func printObject(w io.Writer, body []byte) error {
	var o core.Object
	if err := json.Unmarshal(body, &o); err != nil {
		return err
	}
	var spec bytes.Buffer
	if err := json.Indent(&spec, o.Spec, "", "  "); err != nil {
		return err
	}
	_, err := fmt.Fprintf(w, "%s %s, version %d, updated by %s at %s\n%s\n",
		o.Kind, o.Name, o.Version, o.UpdatedBy, o.UpdatedAt.UTC().Format(time.RFC3339), spec.String())
	return err
}
