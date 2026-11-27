// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"strings"
	"testing"
)

// After a dataset is created, the next step is a file of cases for a call dataset and --from-traces for a trace
// or session dataset, which refuses a file.
func TestPrintDatasetCreateNext(t *testing.T) {
	for subject, want := range map[string]string{
		"call":    "next: bobr dataset add gold --file cases.jsonl\n",
		"trace":   "next: bobr dataset add gold --from-traces --where 'tag:vip' --since 24h\n",
		"session": "next: bobr dataset add gold --from-traces --where 'tag:vip' --since 24h\n",
	} {
		var out strings.Builder
		body := `{"dataset":{"name":"gold","kind":"cases","subject":"` + subject + `","created_at":"2026-11-01T00:00:00Z"},"change":{"id":7}}`
		if err := printDatasetCreate(&out, []byte(body)); err != nil || out.String() != "dataset gold created\n"+want {
			t.Errorf("%s: %q (%v), want the line %q", subject, out.String(), err, want)
		}
	}
}
