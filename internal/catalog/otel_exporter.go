// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The otel commands set where bobr sends its spans: the exporters and the trace link of the project's settings
// object. Each write is a merge patch of that object, so the other settings stay.

// exitCheckFailed is cli.ExitCheckFailed: a check ran and failed.
const exitCheckFailed = 7

// exitUndecided is cli.ExitUndecided: a check could not decide.
const exitUndecided = 8

func init() {
	register(Command{
		Path: []string{"otel", "exporter", "set"},
		Summary: "Send every call's trace to an OTLP/HTTP endpoint; set replaces the whole exporter, " +
			"so a flag left out is removed from it",
		Args: []Arg{
			{Name: "name", Kind: ArgString, Positional: true, Required: true, Help: "exporter name, like local"},
			{Name: "endpoint", Kind: ArgString, Required: true, Help: "the OTLP traces URL, like https://otel.example.com/v1/traces"},
			{Name: "protocol", Kind: ArgString, Help: "http/protobuf (default) or http/json"},
			{Name: "headers-secret", Kind: ArgString, Help: "a secret holding the headers to send, as k=v,k=v"},
			{Name: "content", Kind: ArgString, Help: "what text the spans carry: ref (default, a link to the capture), none or full"},
			{Name: "sample", Kind: ArgFloat, Help: "the share of calls sent, more than 0 and at most 1; default 1"},
			{Name: "groups", Kind: ArgString, Help: "only calls of these groups, comma-separated; default all"},
			{Name: "operations", Kind: ArgString, Help: "only calls of these operations, comma-separated; default all"},
			{Name: "service-name", Kind: ArgString, Help: "the spans' service.name; default bobr"},
			{Name: "legacy", Kind: ArgBool, Help: "also write gen_ai.system and the older usage names"},
			{Name: "disable", Kind: ArgBool, Help: "keep the exporter but send it nothing"},
		},
		Write:       true,
		NeedsReason: true,
		Build:       buildExporterSet,
		Print:       printWrite,
	})
	register(Command{
		Path: []string{"otel", "test"},
		Summary: "Send one test span named bobr.test to an exporter and show what it answered; exits 7 when it failed, " +
			"8 when the answer cannot be read",
		Args: []Arg{{Name: "name", Kind: ArgString, Positional: true, Required: true, Help: "exporter name"}},
		// It posts to the exporter's endpoint, so its MCP tool is not read-only.
		Mutates: true,
		Build: func(v Values) (Request, error) {
			return Request{Method: "POST", Path: "/admin/v1/otel/exporters/" + url.PathEscape(v.String("name")) + "/test"}, nil
		},
		Print: printExportTest,
		Exit:  exportTestExit,
	})
	register(Command{
		Path:    []string{"otel", "trace-url"},
		Summary: "Set the link to one trace in your trace tool, which the web app shows on each call",
		Args: []Arg{{Name: "template", Kind: ArgString, Positional: true, Required: true,
			Help: "a URL holding {trace_id}, like https://traces.example.com/trace/{trace_id}"}},
		Write:       true,
		NeedsReason: true,
		Build: func(v Values) (Request, error) {
			t := v.String("template")
			if !strings.Contains(t, "{trace_id}") {
				return Request{}, errors.New("the template must hold {trace_id}, like https://traces.example.com/trace/{trace_id}")
			}
			return observabilityPatch(map[string]any{"trace_url": t}), nil
		},
		Print: printWrite,
	})
}

// buildExporterSet checks the flags and sends the whole exporter: each field is the flag's value, or null when
// the flag is left out, so the merge patch removes it.
func buildExporterSet(v Values) (Request, error) {
	if p := v.String("protocol"); v.Has("protocol") && p != core.ProtocolProtobuf && p != core.ProtocolJSON {
		return Request{}, fmt.Errorf("--protocol must be %s or %s, got %q", core.ProtocolProtobuf, core.ProtocolJSON, p)
	}
	if c := v.String("content"); v.Has("content") && c != core.ContentRef && c != core.ContentNone && c != core.ContentFull {
		return Request{}, fmt.Errorf("--content must be ref, none or full, got %q", c)
	}
	if s := v.Float("sample"); v.Has("sample") && !(s > 0 && s <= 1) {
		return Request{}, fmt.Errorf("--sample must be more than 0 and at most 1, got %v", s)
	}
	str := func(flag string) any {
		if v.Has(flag) {
			return v.String(flag)
		}
		return nil
	}
	list := func(flag string) any {
		if !v.Has(flag) {
			return nil
		}
		var out []string
		for _, s := range strings.Split(v.String(flag), ",") {
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, s)
			}
		}
		if len(out) == 0 {
			return nil
		}
		return out
	}
	yes := func(flag string) any {
		if v.Bool(flag) {
			return true
		}
		return nil
	}
	var sample any
	if v.Has("sample") {
		sample = v.Float("sample")
	}
	spec := map[string]any{
		"endpoint":     v.String("endpoint"),
		"protocol":     str("protocol"),
		"headers_ref":  str("headers-secret"),
		"content":      str("content"),
		"sample":       sample,
		"groups":       list("groups"),
		"operations":   list("operations"),
		"service_name": str("service-name"),
		"legacy":       yes("legacy"),
		"disabled":     yes("disable"),
	}
	return observabilityPatch(map[string]any{"exporters": map[string]any{v.String("name"): spec}}), nil
}

// observabilityPatch is the PATCH of the settings object that merges obs into its observability block.
func observabilityPatch(obs map[string]any) Request {
	return Request{Method: "PATCH", Path: objectPath(core.KindSettings, settingsName),
		Body: map[string]any{"patch": map[string]any{"observability": obs}}}
}

// exportTestExit is 0 when the exporter took the span, exitCheckFailed when it did not, and exitUndecided for an
// answer with no ok, which this CLI cannot read: the test never passes on it.
func exportTestExit(body []byte) int {
	var ans struct {
		OK *bool `json:"ok"`
	}
	switch {
	case json.Unmarshal(body, &ans) != nil || ans.OK == nil:
		return exitUndecided
	case !*ans.OK:
		return exitCheckFailed
	}
	return 0
}

// printExportTest prints "ok <status>" or "failed <status>: <message>".
func printExportTest(w io.Writer, body []byte) error {
	var ans core.ExportTest
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	if ans.OK {
		_, err := fmt.Fprintf(w, "ok %d\n", ans.Status)
		return err
	}
	_, err := fmt.Fprintf(w, "failed %d: %s\n", ans.Status, ans.Message)
	return err
}
