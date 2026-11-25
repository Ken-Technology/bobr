// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

func genRows(t *testing.T, args ...string) []byte {
	t.Helper()
	var out bytes.Buffer
	if err := run(args, &out, &bytes.Buffer{}, time.Date(2026, 11, 25, 9, 41, 0, 0, time.UTC)); err != nil {
		t.Fatalf("gen-rows %v: %v", args, err)
	}
	return out.Bytes()
}

func TestGenRows(t *testing.T) {
	end := time.Date(2026, 11, 24, 0, 0, 0, 0, time.UTC)
	out := genRows(t, "--count", "500", "--days", "2", "--end", "2026-11-24T00:00:00Z")
	lines := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
	if len(lines) != 500 {
		t.Fatalf("%d lines, want 500", len(lines))
	}
	attempts := map[string][]core.CallRow{}
	ids := map[string]bool{}
	for i, line := range lines {
		dec := json.NewDecoder(strings.NewReader(line))
		dec.DisallowUnknownFields()
		var r core.CallRow
		if err := dec.Decode(&r); err != nil {
			t.Fatalf("line %d: %v", i+1, err)
		}
		if r.ExternalID == "" || !core.ValidID(r.ID) || !core.ValidID(r.CallID) || ids[r.ID] {
			t.Fatalf("line %d: ids %q %q %q", i+1, r.ID, r.CallID, r.ExternalID)
		}
		ids[r.ID] = true
		if r.StartedAt.Before(end.Add(-48*time.Hour)) || !r.StartedAt.Before(end) {
			t.Fatalf("line %d: started at %v, outside the two days", i+1, r.StartedAt)
		}
		if !strings.HasPrefix(r.Operation, "load.") || r.Model != "small-1" || r.Source != "import" || !r.Trusted ||
			r.CostSource != core.CostPriceTable || r.LatencyMS < 50 || r.LatencyMS > 5000 {
			t.Fatalf("line %d: %+v", i+1, r)
		}
		if r.Stream && (r.TTFTMS < 20 || r.TTFTMS > r.LatencyMS) {
			t.Fatalf("line %d: ttft %d of latency %d", i+1, r.TTFTMS, r.LatencyMS)
		}
		attempts[r.CallID] = append(attempts[r.CallID], r)
	}
	twice := 0
	for id, rows := range attempts {
		first := rows[0]
		if first.Attempt != 1 || first.ID != id || first.ExternalID != "gen:"+id {
			t.Fatalf("call %s: first row %+v", id, first)
		}
		switch len(rows) {
		case 1:
			if first.Status != "ok" || first.Vendor != "fake-a" || first.VendorModel != "fake-a-small" || first.Tier != 0 {
				t.Fatalf("call %s: %+v", id, first)
			}
			want := float64(first.Usage.InputTokens)*1e-6 + float64(first.Usage.OutputTokens)*2e-6
			if d := first.CostUSD - want; d > 1e-12 || d < -1e-12 {
				t.Fatalf("call %s: cost %v, want %v", id, first.CostUSD, want)
			}
		case 2:
			twice++
			second := rows[1]
			if first.Status != "error" || first.ErrorKind != core.ErrServer || first.CostUSD != 0 || second.Attempt != 2 ||
				second.Status != "ok" || second.Vendor != "fake-b" || second.VendorModel != "fake-b-small" || second.Tier != 1 ||
				!second.FellBack || second.ExternalID != "gen:"+id+":2" || second.ID == id ||
				second.StartedAt.Sub(first.StartedAt) != time.Second {
				t.Fatalf("call %s: %+v then %+v", id, first, second)
			}
			if !first.StartedAt.Truncate(time.Hour).Equal(second.StartedAt.Truncate(time.Hour)) {
				t.Fatalf("call %s: attempts in two hours, %v and %v", id, first.StartedAt, second.StartedAt)
			}
		default:
			t.Fatalf("call %s: %d rows", id, len(rows))
		}
	}
	// About one call in twenty: 500 rows hold about 476 calls, about 24 of them with two attempts.
	if twice < 10 || twice > 45 {
		t.Fatalf("%d of %d calls fell back, want about one in twenty", twice, len(attempts))
	}

	// The same flags give the same bytes; another seed gives others.
	if again := genRows(t, "--count", "500", "--days", "2", "--end", "2026-11-24T00:00:00Z"); !bytes.Equal(out, again) {
		t.Fatal("the same flags gave different files")
	}
	if other := genRows(t, "--count", "500", "--days", "2", "--end", "2026-11-24T00:00:00Z", "--seed", "2"); bytes.Equal(out, other) {
		t.Fatal("another seed gave the same file")
	}
	// The defaults: 1,000 rows over the 7 days before now's hour.
	out = genRows(t)
	sc := bufio.NewScanner(bytes.NewReader(out))
	n := 0
	for sc.Scan() {
		var r core.CallRow
		if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
			t.Fatal(err)
		}
		if !r.StartedAt.Before(time.Date(2026, 11, 25, 9, 0, 0, 0, time.UTC)) ||
			r.StartedAt.Before(time.Date(2026, 11, 18, 9, 0, 0, 0, time.UTC)) {
			t.Fatalf("default range: %v", r.StartedAt)
		}
		n++
	}
	if n != 1000 {
		t.Fatalf("default count: %d rows", n)
	}
	for _, args := range [][]string{{"--end", "tomorrow"}, {"--days", "0"}, {"--count", "-1"}, {"extra"}} {
		if err := run(args, &bytes.Buffer{}, &bytes.Buffer{}, time.Now()); err == nil {
			t.Errorf("gen-rows %v: no error", args)
		}
	}
	// -h prints the usage, every flag with its help.
	var rows, errOut bytes.Buffer
	if err := run([]string{"-h"}, &rows, &errOut, time.Now()); !errors.Is(err, flag.ErrHelp) || rows.Len() != 0 {
		t.Fatalf("gen-rows -h: %v, %d bytes of rows", err, rows.Len())
	}
	for _, part := range []string{"-count", "the rows to write", "-days", "-end", "-seed"} {
		if !strings.Contains(errOut.String(), part) {
			t.Errorf("gen-rows -h: the usage lacks %q:\n%s", part, errOut.String())
		}
	}
}

// TestGenRowsImport: bobr ledger import takes the file as it is.
func TestGenRowsImport(t *testing.T) {
	srv := servertest.Start(t)
	path := filepath.Join(t.TempDir(), "rows.ndjson")
	if err := os.WriteFile(path, genRows(t, "--count", "300", "--days", "1", "--end", "2026-11-24T00:00:00Z"), 0o600); err != nil {
		t.Fatal(err)
	}
	out := srv.MustCLI(t, "ledger", "import", path, "--json")
	var got struct {
		Inserted int64 `json:"inserted"`
		Skipped  int64 `json:"skipped"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil || got.Inserted != 300 || got.Skipped != 0 {
		t.Fatalf("import: %v %s", err, out)
	}
}
