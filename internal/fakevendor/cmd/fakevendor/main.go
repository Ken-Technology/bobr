// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Command fakevendor runs the fake vendor outside tests, for manual checks.
// Every request gets the default reply.
//
//	fakevendor -listen 127.0.0.1:9901
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

func main() {
	listen := flag.String("listen", "127.0.0.1:9901", "the address to listen on")
	flag.Parse()
	v, err := fakevendor.New(*listen)
	if err != nil {
		fmt.Fprintln(os.Stderr, "fakevendor:", err)
		os.Exit(1)
	}
	fmt.Printf("fake vendor at %s\n", v.URL)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	<-ctx.Done()
	v.Close()
}
