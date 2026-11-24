// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/server"
)

const serveUsage = `Usage: bobr serve

Run the bobr server. Settings come from the environment:

  BOBR_DATABASE_URL     Postgres URL (required)
  BOBR_MASTER_KEY       base64 of 32 bytes that encrypt secrets (required)
  BOBR_LISTEN           address to serve on (default :8080)
  BOBR_BOOTSTRAP_TOKEN  needed to create projects, when set
  BOBR_LOG_LEVEL        debug, info, warn or error (default info)
  BOBR_SHUTDOWN_TIMEOUT how long a stop waits for the calls in flight, as a
                        duration like 120s or 5m (default 120s)
  BOBR_STREAM_IDLE_TIMEOUT how long a streamed answer may go without a chunk, as
                        a duration like 60s (default 60s)
  BOBR_OUTBOUND_PRIVATE allow or deny: whether vendor and webhook URLs may reach
                        loopback and private addresses (default allow)
  BOBR_BODY_BUDGET      the request bodies the process holds at once, in bytes
                        or with a MiB or GiB suffix (default 512MiB, at least 32MiB)
  BOBR_LEDGER_SPILL     file for call rows the database cannot take yet; keep it
                        on a disk that survives a restart (default
                        <user cache folder>/bobr/ledger-<port>.ndjson)
`

// runServe is `bobr serve`. It logs JSON lines to stderr.
func runServe(ctx context.Context, env Env, args []string) int {
	if len(args) > 0 {
		if args[0] == "-h" || args[0] == "-help" || args[0] == "--help" {
			fmt.Fprint(env.Stdout, serveUsage)
			return ExitOK
		}
		fmt.Fprintf(env.Stderr, "bobr serve: unexpected %q; settings come from BOBR_* variables\n\n%s", args[0], serveUsage)
		return ExitUsage
	}
	cfg, err := config.Load(env.Getenv)
	if err != nil {
		fmt.Fprintln(env.Stderr, err)
		return ExitUsage
	}
	var level slog.Level
	_ = level.UnmarshalText([]byte(cfg.LogLevel)) // config.Load allows only valid levels
	log := slog.New(slog.NewJSONHandler(env.Stderr, &slog.HandlerOptions{Level: level}))
	if err := server.Serve(ctx, cfg, log, env.Version); err != nil {
		log.Error("bobr serve failed", "err", err)
		return ExitError
	}
	return ExitOK
}
