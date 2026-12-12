// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Command traffic sends many chat calls through a bobr gateway, for the cache
// acceptance run. Each call is POST <gateway>/v1/chat/completions with the
// operation and tenant headers and a body of two messages: a system message
// with one of --signatures long static texts (round-robin by call number) and
// a user message unique to the call. The texts are invented words from a
// seeded random source, so the same flags send the same texts; --fresh salts
// the static texts so no cache has seen them. It prints how many calls got
// each HTTP status and exits 0 when every call answered 2xx, 1 when any did
// not, and 2 on a usage error. It never prints the key.
//
//	traffic --gateway http://127.0.0.1:8080 --key $KEY --tenant t1 --static-tokens 2000 \
//	  --dynamic-tokens 100 --op support.reply --signatures 20 --calls 600 --parallel 10
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"syscall"

	"github.com/Ken-Technology/bobr/internal/fakevendor/traffic"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

const usageHead = `usage: traffic --gateway URL --key KEY --op OPERATION [--tenant T] [--signatures N] [--static-tokens N]
               [--dynamic-tokens N] [--calls N] [--parallel N] [--gap D] [--fresh]

Sends --calls chat calls to <gateway>/v1/chat/completions, --parallel at a time.
Call i carries static text i mod --signatures, then a text unique to the call.

`

// run parses args, sends the calls and prints the summary to stdout. It returns the exit code.
func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("traffic", flag.ContinueOnError)
	fs.SetOutput(io.Discard) // run prints its own errors and help
	var cfg traffic.Config
	fs.StringVar(&cfg.Gateway, "gateway", "http://127.0.0.1:8080", "bobr's base URL")
	fs.StringVar(&cfg.Key, "key", "", "the bearer key (default: $BOBR_KEY)")
	fs.StringVar(&cfg.Op, "op", "", "the operation, sent as X-Bobr-Operation")
	fs.StringVar(&cfg.Tenant, "tenant", "", "the tenant, sent as X-Bobr-Tenant; none when empty")
	fs.IntVar(&cfg.Signatures, "signatures", 1, "how many different static texts")
	fs.IntVar(&cfg.StaticTokens, "static-tokens", 1000, "about this many tokens per static text, at 4 bytes a token; 0 sends no system message")
	fs.IntVar(&cfg.DynamicTokens, "dynamic-tokens", 50, "about this many tokens per call's own text")
	fs.IntVar(&cfg.Calls, "calls", 100, "how many calls in all")
	fs.IntVar(&cfg.Parallel, "parallel", 1, "how many calls in flight at once")
	fs.DurationVar(&cfg.Gap, "gap", 0, "each worker's wait after each answer, a Go duration such as 2s")
	fs.BoolVar(&cfg.Fresh, "fresh", false, "salt the static texts at random, so no cache has seen them")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			usage(fs, stdout)
			return 0
		}
		fmt.Fprintf(stderr, "traffic: %v\n\n", err)
		usage(fs, stderr)
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "traffic: unexpected argument %q\n", fs.Arg(0))
		return 2
	}
	if cfg.Key == "" {
		cfg.Key = os.Getenv("BOBR_KEY")
	}

	sum, err := traffic.Run(ctx, cfg)
	stopped := errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
	if err != nil && !stopped {
		fmt.Fprintln(stderr, err) // a check error, already "traffic: ..."
		return 2
	}
	printSummary(stdout, sum)
	if err != nil {
		fmt.Fprintf(stderr, "traffic: stopped after %d of %d calls: %v\n", sum.Calls, cfg.Calls, err)
		return 1
	}
	if !sum.OK() {
		return 1
	}
	return 0
}

// printSummary writes the calls, the time taken, one line per HTTP status in ascending order and the
// transport errors.
func printSummary(w io.Writer, sum traffic.Summary) {
	secs := sum.Elapsed.Seconds()
	if secs > 0 {
		fmt.Fprintf(w, "traffic: %d calls in %.1fs (%.1f a second)\n", sum.Calls, secs, float64(sum.Calls)/secs)
	} else {
		fmt.Fprintf(w, "traffic: %d calls in %.1fs\n", sum.Calls, secs)
	}
	statuses := make([]int, 0, len(sum.Statuses))
	for status := range sum.Statuses {
		statuses = append(statuses, status)
	}
	slices.Sort(statuses)
	for _, status := range statuses {
		fmt.Fprintf(w, "  %d: %d\n", status, sum.Statuses[status])
	}
	if sum.Errors > 0 {
		fmt.Fprintf(w, "  error: %d (first: %s)\n", sum.Errors, sum.FirstErr)
	}
}

// usage writes the help, with the flags in the double-dash style (Go accepts one dash or two).
func usage(fs *flag.FlagSet, w io.Writer) {
	fmt.Fprint(w, usageHead)
	fs.VisitAll(func(f *flag.Flag) {
		kind, text := flag.UnquoteUsage(f)
		line := "  --" + f.Name
		if kind != "" {
			line += " " + kind
		}
		fmt.Fprintf(w, "%s\n    \t%s", line, text)
		switch f.DefValue {
		case "", "0", "0s", "false":
		default:
			fmt.Fprintf(w, " (default %s)", f.DefValue)
		}
		fmt.Fprintln(w)
	})
}
