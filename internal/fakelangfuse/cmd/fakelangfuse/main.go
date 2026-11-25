// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Command fakelangfuse serves a fake of Langfuse's public prompt API on a local port, for trying
// `bobr prompt import langfuse` with no network:
//
//	go run ./internal/fakelangfuse/cmd/fakelangfuse --addr 127.0.0.1:3100
//
// It serves the embedded fixture, or the one --fixture names, until it is stopped.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Ken-Technology/bobr/internal/fakelangfuse"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:3100", "the address to listen on")
	public := flag.String("public-key", "pk-test", "the public key the fake accepts")
	secret := flag.String("secret-key", "sk-test", "the secret key the fake accepts")
	fixture := flag.String("fixture", "", "a JSON file of prompts in the fixture shape (default: the embedded fixture)")
	flag.Parse()

	f := fakelangfuse.DefaultFixture()
	if *fixture != "" {
		raw, err := os.ReadFile(*fixture)
		if err == nil {
			f, err = fakelangfuse.ParseFixture(raw)
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "fakelangfuse: --fixture %s: %v\n", *fixture, err)
			os.Exit(2)
		}
	}

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "fakelangfuse: %v\n", err)
		os.Exit(1)
	}
	srv := &http.Server{Handler: fakelangfuse.Handler(f, *public, *secret), ReadHeaderTimeout: 10 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdown)
	}()
	fmt.Printf("fakelangfuse listening on http://%s\n", ln.Addr())
	if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		fmt.Fprintf(os.Stderr, "fakelangfuse: %v\n", err)
		os.Exit(1)
	}
}
