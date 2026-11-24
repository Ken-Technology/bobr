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
	"strings"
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

// settingsArgs are --model, --thinking, --max-tokens and --temperature, and the tenancy flags --privacy, --pick,
// --no-picks and --tenant-keys.
var settingsArgs = []Arg{
	{Name: "model", Kind: ArgString, Help: "the model to run"},
	{Name: "thinking", Kind: ArgString, Help: "how much the model reasons: none, minimal, low, medium, high or max"},
	{Name: "max-tokens", Kind: ArgInt, Help: "the most output tokens a call may use"},
	{Name: "temperature", Kind: ArgFloat, Help: "the sampling temperature"},
	{Name: "privacy", Kind: ArgString, Help: "what the vendor must offer: zdr, no-training, region=<label>, comma-separated; none clears it"},
	{Name: "pick", Kind: ArgList, Help: "a model callers may pick, MODEL or MODEL=own-key; repeat; replaces the list"},
	{Name: "no-picks", Kind: ArgBool, Help: "callers may pick no model at this level"},
	{Name: "tenant-keys", Kind: ArgString, Help: "whether the operation uses tenant keys: use, required or off"},
}

// settingsFrom reads settingsArgs into a core.Settings, setting only the fields that were given. A bad --privacy or
// --pick, or --pick with --no-picks, is an error before any request.
func settingsFrom(v Values) (core.Settings, error) {
	s := core.Settings{
		Model:      v.String("model"),
		Thinking:   core.ThinkingLevel(v.String("thinking")),
		MaxTokens:  v.Int("max-tokens"),
		TenantKeys: core.TenantKeyUse(v.String("tenant-keys")), // the server checks the value
	}
	if v.Has("temperature") {
		t := v.Float("temperature")
		s.Temperature = &t
	}
	p := strings.TrimSpace(v.String("privacy"))
	switch {
	case v.Has("privacy") && p == "":
		// An empty value must not clear a requirement by accident: none says so.
		return core.Settings{}, errors.New("--privacy needs items (zdr, no-training, region=<label>) or none")
	case p != "none":
		need, err := core.ParsePrivacy(p)
		if err != nil {
			return core.Settings{}, fmt.Errorf("--privacy: %s", strings.TrimPrefix(err.Error(), core.HeaderPrivacy+": "))
		}
		s.Privacy = need
	}
	picks := v.List("pick")
	switch {
	case len(picks) > 0 && v.Bool("no-picks"):
		return core.Settings{}, errors.New("--pick and --no-picks do not go together: --no-picks is an empty list")
	case v.Bool("no-picks"):
		s.Picks = &core.PickPolicy{Models: []core.PickModel{}}
	case len(picks) > 0:
		s.Picks = &core.PickPolicy{Models: []core.PickModel{}}
		for _, p := range picks {
			model, opt, own := strings.Cut(strings.TrimSpace(p), "=")
			if model = strings.TrimSpace(model); model == "" {
				return core.Settings{}, fmt.Errorf("--pick %q names no model", p)
			}
			if own && opt != "own-key" {
				return core.Settings{}, fmt.Errorf("--pick %q: only own-key may follow =, as in MODEL=own-key", p)
			}
			s.Picks.Models = append(s.Picks.Models, core.PickModel{Model: model, OwnKey: own})
		}
	}
	return s, nil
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
