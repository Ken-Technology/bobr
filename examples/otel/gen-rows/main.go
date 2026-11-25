// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Command gen-rows writes invented ledger rows as NDJSON, one core.CallRow per line, in the format bobr ledger import
// reads: a load to try the hourly rollups on. The same flags give the same file.
//
//	go run ./examples/otel/gen-rows --count 2000000 --days 60 > big.ndjson
//	bobr ledger import big.ndjson
//	bobr analytics rebuild --since 60d
package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"os"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// operations are the invented operation names the rows spread over.
var operations = []string{"load.chat", "load.search", "load.summarize", "load.classify", "load.extract", "load.translate",
	"load.rewrite", "load.answer"}

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr, time.Now()); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			os.Exit(0)
		}
		fmt.Fprintln(os.Stderr, "gen-rows:", err)
		os.Exit(2)
	}
}

// run parses args and writes the rows to out; -h and a flag it cannot parse print the usage to errOut. now is the
// clock --end defaults from.
func run(args []string, out, errOut io.Writer, now time.Time) error {
	fs := flag.NewFlagSet("gen-rows", flag.ContinueOnError)
	fs.SetOutput(errOut)
	count := fs.Int("count", 1000, "the rows to write")
	days := fs.Int("days", 7, "the days back from --end the rows spread over")
	end := fs.String("end", "", "the end of the range, RFC 3339 (default: now rounded down to the hour)")
	seed := fs.Uint64("seed", 1, "the random seed: the same flags give the same file")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	if *count < 0 || *days < 1 {
		return errors.New("--count must be 0 or more and --days 1 or more")
	}
	until := now.UTC().Truncate(time.Hour)
	if *end != "" {
		t, err := time.Parse(time.RFC3339, *end)
		if err != nil {
			return fmt.Errorf("--end takes an RFC 3339 time: %v", err)
		}
		until = t.UTC()
	}
	w := bufio.NewWriterSize(out, 1<<20)
	if err := generate(w, *count, until.Add(-time.Duration(*days)*24*time.Hour), until, *seed); err != nil {
		return err
	}
	return w.Flush()
}

// generate writes count rows of calls started uniformly in [since, until). One call in twenty fails on fake-a and
// answers on fake-b a second later, in the same hour: two rows. A failing call is drawn only while two rows are left,
// so the file holds exactly count rows.
func generate(out io.Writer, count int, since, until time.Time, seed uint64) error {
	rng := rand.New(rand.NewPCG(seed, seed))
	enc := json.NewEncoder(out)
	spanMS := until.Sub(since).Milliseconds()
	for written := 0; written < count; {
		at := since.Add(time.Duration(rng.Int64N(spanMS)) * time.Millisecond)
		if at.Add(time.Second).Truncate(time.Hour) != at.Truncate(time.Hour) {
			at = at.Add(-time.Second) // the second attempt stays in the call's hour
		}
		callID := newID(rng, at)
		op := operations[rng.IntN(len(operations))]
		rows := []core.CallRow{answer(rng, callID, callID, 1, op, at)}
		if count-written >= 2 && rng.IntN(20) == 0 {
			failed := rows[0]
			failed.Status, failed.ErrorKind, failed.FinishReason, failed.CostUSD = "error", core.ErrServer, "", 0
			failed.Usage, failed.Stream, failed.TTFTMS = core.Usage{}, false, 0
			second := answer(rng, newID(rng, at.Add(time.Second)), callID, 2, op, at.Add(time.Second))
			second.Vendor, second.VendorModel, second.Tier, second.FellBack = "fake-b", "fake-b-small", 1, true
			rows = []core.CallRow{failed, second}
		}
		for _, r := range rows {
			if err := enc.Encode(r); err != nil {
				return err
			}
			written++
		}
	}
	return nil
}

// answer is one ok attempt on fake-a: its usage, its cost at $1 and $2 per million input and output tokens, a
// latency from 50 to 5,000 ms that is mostly low, and in one of three a stream with its time to first chunk.
func answer(rng *rand.Rand, id, callID string, attempt int, op string, at time.Time) core.CallRow {
	externalID := "gen:" + callID
	if attempt > 1 {
		externalID += fmt.Sprintf(":%d", attempt)
	}
	in, out := 50+rng.Int64N(1951), 10+rng.Int64N(491)
	u := rng.Float64()
	latency := 50 + int64(4950*u*u*u)
	r := core.CallRow{ID: id, CallID: callID, Attempt: attempt, StartedAt: at, Operation: op, Type: core.TypeChat,
		Model: "small-1", Vendor: "fake-a", VendorModel: "fake-a-small", Status: "ok", FinishReason: "stop",
		Usage:   core.Usage{InputTokens: in, OutputTokens: out},
		CostUSD: math.Round(float64(in)*1e3+float64(out)*2e3) / 1e9, CostSource: core.CostPriceTable,
		LatencyMS: latency, CacheStatus: "off", Trusted: true, Source: "import", ExternalID: externalID}
	if rng.IntN(3) == 0 {
		r.Stream, r.TTFTMS = true, 20+rng.Int64N(latency-19)
	}
	return r
}

// newID is a UUIDv7 drawn from rng: at's Unix milliseconds, then random bits, so ids sort by time and the same seed
// gives the same ids.
func newID(rng *rand.Rand, at time.Time) string {
	var b [16]byte
	ms := uint64(at.UnixMilli())
	for i := range 6 {
		b[i] = byte(ms >> (40 - 8*i))
	}
	hi, lo := rng.Uint64(), rng.Uint64()
	for i := range 2 {
		b[6+i] = byte(hi >> (8 * i))
	}
	for i := range 8 {
		b[8+i] = byte(lo >> (8 * i))
	}
	b[6] = b[6]&0x0f | 0x70 // version 7
	b[8] = b[8]&0x3f | 0x80 // variant 10
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
