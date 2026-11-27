// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

// TestPutCasesLimits: an NDJSON body refuses a line over 4 MiB, naming it, and a body over 32 MiB, and writes
// nothing.
func TestPutCasesLimits(t *testing.T) {
	srv, _ := dsStart(t)
	const path = "/admin/v1/eval/datasets/gold"
	resp, body := srv.Do(t, "PUT", path, `{"operation":"support.reply"}`, dsReason, "test")
	dsWant(t, "create", resp, body, http.StatusOK)

	lines := dsCaseLine("c01", "one") + "\n" + dsCaseLine("c02", strings.Repeat("x", 5<<20)) + "\n"
	resp, body = srv.Do(t, "POST", path+"/cases", lines, dsReason, "test", "Content-Type", ndjson)
	dsWant(t, "a 5 MiB second line", resp, body, http.StatusBadRequest, `"invalid"`, "line 2: longer than 4 MiB")

	// Eleven lines of 3 MiB each: every line fits, the body does not.
	var b strings.Builder
	for range 11 {
		b.WriteString(dsCaseLine("c01", strings.Repeat("y", 3<<20)) + "\n")
	}
	resp, body = srv.Do(t, "POST", path+"/cases", b.String(), dsReason, "test", "Content-Type", ndjson)
	dsWant(t, "a 33 MiB body", resp, body, http.StatusBadRequest, `"invalid"`, "the body is larger than 33554432 bytes")

	d, err := srv.Store.GetDataset(context.Background(), "demo", "gold")
	if err != nil || d.Cases != 0 {
		t.Fatalf("after the refused writes: %+v %v; want no case", d, err)
	}
}
