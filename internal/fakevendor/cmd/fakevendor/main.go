// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Command fakevendor runs the fake vendor outside tests, for manual checks and
// for tests in another process or container. Every request gets the default
// answer unless the control routes under /_fake/ change it: they script the
// next answers, change the default, list what it received and reset it.
// docs/fake-vendor.md describes its paths, flags and routes. Besides the
// flags below, each feature of the fake vendor adds its own, such as -keys,
// -rules and -seed, through fakevendor.DefineFlags.
//
//	fakevendor -listen 127.0.0.1:9901 -key sk-fake-a -rules rules.json
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdout); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		fmt.Fprintln(os.Stderr, errorLine(err))
		os.Exit(2)
	}
}

// errorLine is err as the command prints it, led by "fakevendor: " once: the package's own errors already
// start with it.
func errorLine(err error) string {
	msg := err.Error()
	if strings.HasPrefix(msg, "fakevendor: ") {
		return msg
	}
	return "fakevendor: " + msg
}

// run starts a fake vendor as args say, prints its URL to out and serves until ctx ends.
func run(ctx context.Context, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("fakevendor", flag.ContinueOnError)
	listen := fs.String("listen", "127.0.0.1:9901", "the address to listen on")
	key := fs.String("key", "", "the key every vendor-path request must carry, unless it carries one of -keys; a request without one gets a 401")
	delay := fs.Duration("delay", 0, "the default answer's delay, a Go duration such as 300ms; POST /_fake/reset keeps it")
	maxInFlight := fs.Int("max-inflight", 0, "above 0: a chat, messages, embeddings or rerank request that would make more than this many in flight gets a 429")
	rateRequests := fs.Int("ratelimit-requests", 0, "above 0: OpenAI-format answers carry x-ratelimit-*-requests headers for this many requests a minute")
	rateTokens := fs.Int("ratelimit-tokens", 0, "above 0: OpenAI-format answers carry x-ratelimit-*-tokens headers for this many tokens a minute")
	apply := fakevendor.DefineFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	if *delay < 0 || *maxInFlight < 0 || *rateRequests < 0 || *rateTokens < 0 {
		return errors.New("-delay, -max-inflight and the -ratelimit flags cannot be negative")
	}
	// Listen, not New: the flags are all applied before the first request is answered.
	v, err := fakevendor.Listen(*listen)
	if err != nil {
		return err
	}
	defer v.Close()
	v.Key = *key
	v.MaxInFlight = *maxInFlight
	v.RateLimit.Requests, v.RateLimit.Tokens = *rateRequests, *rateTokens
	if *delay > 0 {
		def := fakevendor.Reply{Delay: *delay}
		v.SetDefault(def)
		v.OnReset = append(v.OnReset, func() { v.SetDefault(def) }) // POST /_fake/reset keeps -delay
	}
	if err := apply(v); err != nil {
		return err
	}
	v.Serve()
	fmt.Fprintf(out, "fake vendor at %s\n", v.URL)
	<-ctx.Done()
	return nil
}
