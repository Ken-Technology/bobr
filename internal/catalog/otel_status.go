// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The otel status and exporter list and delete commands. Exporters are entries of the settings object: list
// reads it, and delete sends one merge patch of it that sets the exporter to null, which removes it.

func init() {
	register(Command{
		Path:    []string{"otel", "status"},
		Summary: "Show each exporter's health as each bobr process sees it, and today's ingest funnel",
		Build: func(v Values) (Request, error) {
			return Request{Method: "GET", Path: "/admin/v1/otel/status"}, nil
		},
		Print: printOtelStatus,
	})
	register(Command{
		Path:    []string{"otel", "exporter", "list"},
		Summary: "List the exporters: where each sends spans, and how",
		Build: func(v Values) (Request, error) {
			return getObject(core.KindSettings, settingsName), nil
		},
		Print: printExporters,
	})
	register(Command{
		Path:        []string{"otel", "exporter", "delete"},
		Summary:     "Remove an exporter: bobr stops sending it spans",
		Args:        []Arg{{Name: "name", Kind: ArgString, Positional: true, Required: true, Help: "exporter name"}},
		Write:       true,
		NeedsReason: true,
		Build: func(v Values) (Request, error) {
			return observabilityPatch(map[string]any{"exporters": map[string]any{v.String("name"): nil}}), nil
		},
		Print: printWrite,
	})
}

// exportState is a health row's state: failing when its last error is after its last success, ok when it
// has a success and no later error, idle when it has neither.
func exportState(h core.ExportHealth) string {
	switch {
	case !h.LastErrorAt.IsZero() && h.LastErrorAt.After(h.LastSuccessAt):
		return "failing"
	case !h.LastSuccessAt.IsZero():
		return "ok"
	}
	return "idle"
}

// shortInstance is the last 8 characters of an instance id. Instance ids are UUIDv7, whose first characters
// are a timestamp that processes started in the same minute share; the last ones are random.
func shortInstance(id string) string {
	if len(id) <= 8 {
		return id
	}
	return id[len(id)-8:]
}

// statusTime is t in RFC 3339, or "-" when it is zero.
func statusTime(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	return t.UTC().Format(time.RFC3339)
}

// printOtelStatus prints one line per exporter and process, then each failing row's last error, then today's
// ingest funnel with the trace store's outcomes.
func printOtelStatus(w io.Writer, body []byte) error {
	var st core.OtelStatus
	if err := json.Unmarshal(body, &st); err != nil {
		return err
	}
	if len(st.Exporters) == 0 {
		fmt.Fprintln(w, "no exporter has sent anything in the last 24 hours")
	} else {
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "EXPORTER\tINSTANCE\tSTATE\tLAST_SUCCESS\tLAST_ERROR\tSENT\tDROPPED\tFAILED")
		for _, h := range st.Exporters {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%d\t%d\t%d\n", h.Exporter, shortInstance(h.Instance), exportState(h),
				statusTime(h.LastSuccessAt), statusTime(h.LastErrorAt), h.Sent, h.Dropped, h.Failed)
		}
		if err := tw.Flush(); err != nil {
			return err
		}
		for _, h := range st.Exporters {
			if exportState(h) == "failing" {
				fmt.Fprintf(w, "last error (%s, %s): %s\n", h.Exporter, shortInstance(h.Instance), h.LastError)
			}
		}
	}
	var counts []string
	for _, o := range slices.Concat(core.IngestOutcomes, core.SpanOutcomes) {
		if n := st.Ingest.Counts[o]; n > 0 {
			counts = append(counts, o+" "+strconv.FormatInt(n, 10))
		}
	}
	if len(counts) == 0 {
		_, err := fmt.Fprintf(w, "ingest %s: no spans ingested today\n", st.Ingest.Day)
		return err
	}
	_, err := fmt.Fprintf(w, "ingest %s: %s\n", st.Ingest.Day, strings.Join(counts, ", "))
	return err
}

// printExporters prints one line per exporter of the settings object, sorted by name, with the defaults shown.
func printExporters(w io.Writer, body []byte) error {
	var o core.Object
	if err := json.Unmarshal(body, &o); err != nil {
		return err
	}
	var spec core.SettingsSpec
	if err := json.Unmarshal(o.Spec, &spec); err != nil {
		return err
	}
	if spec.Observability == nil || len(spec.Observability.Exporters) == 0 {
		_, err := fmt.Fprintln(w, "no exporters; add one with bobr otel exporter set")
		return err
	}
	exporters := spec.Observability.Exporters
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tENDPOINT\tPROTOCOL\tCONTENT\tSAMPLE\tSTATE")
	for _, name := range slices.Sorted(maps.Keys(exporters)) {
		e := exporters[name]
		protocol, content, sample, state := e.Protocol, e.Content, e.Sample, "enabled"
		if protocol == "" {
			protocol = core.ProtocolProtobuf
		}
		if content == "" {
			content = core.ContentRef
		}
		if sample == 0 {
			sample = 1
		}
		if e.Disabled {
			state = "disabled"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", name, e.Endpoint, protocol, content,
			strconv.FormatFloat(sample, 'g', -1, 64), state)
	}
	return tw.Flush()
}
