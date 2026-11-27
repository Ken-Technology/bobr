// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"fmt"
	"io"
	"text/tabwriter"
)

func init() {
	register(Command{
		Path:    []string{"catalog", "status"},
		Summary: "Show each catalog source's state and whether the catalog is ready",
		Build: func(Values) (Request, error) {
			return Request{Method: "GET", Path: "/admin/v1/catalog/status"}, nil
		},
		Print: sourceStatusPrint,
	})
}

// sourceStatusPrint prints one line per source (its name, its state and the time of its last good run), then
// the catalog's size and whether it is ready, marked offline when a source is skipped because
// BOBR_CATALOG_OFFLINE is set.
func sourceStatusPrint(w io.Writer, body []byte) error {
	var ans struct {
		Ready   bool         `json:"ready"`
		Models  int64        `json:"models"`
		Offers  int64        `json:"offers"`
		Sources []sourceInfo `json:"sources"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	offline := false
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "SOURCE\tSTATE\tLAST OK")
	for _, s := range ans.Sources {
		offline = offline || s.Skipped == "offline"
		fmt.Fprintf(tw, "%s\t%s\t%s\n", s.Name, sourceStatusState(s), minuteUTC(s.State.LastOKAt))
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	ready := "no"
	if ans.Ready {
		ready = "yes"
	}
	if offline {
		ready += " (offline)"
	}
	_, err := fmt.Fprintf(w, "Catalog: %d models, %d offers. Ready: %s\n", ans.Models, ans.Offers, ready)
	return err
}

// sourceStatusState is one source's state: skipped: <reason> when it does not run; never when it never ran;
// guarded when its last run tripped a guard and wrote nothing; failed (<n> in a row): <last error> while its last
// runs failed; no good run yet when it ran but never wrote (only dry runs); else ok, a run that found nothing new
// (304) included.
func sourceStatusState(s sourceInfo) string {
	switch st := s.State; {
	case s.Skipped != "":
		return "skipped: " + s.Skipped
	case st.LastRun == 0:
		return "never"
	case s.LastStatus == "guarded":
		return "guarded"
	case st.Failures > 0:
		return fmt.Sprintf("failed (%d in a row): %s", st.Failures, cutRunes(oneLine(st.LastError), maxRunError))
	case st.LastOKRun == 0:
		return "no good run yet"
	}
	return "ok"
}
