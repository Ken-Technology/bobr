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

const serveUsage = `Usage: bobr serve [--json]

Run the bobr server. Settings come from the environment:

  BOBR_DATABASE_URL     Postgres URL (required)
  BOBR_MASTER_KEY       base64 of 32 bytes that encrypt secrets (required)
  BOBR_LISTEN           address to serve on (default :8080)
  BOBR_BOOTSTRAP_TOKEN  needed to create projects, when set
  BOBR_LOG_LEVEL        debug, info, warn or error (default info)
  BOBR_SHUTDOWN_TIMEOUT how long a stop waits for the calls in flight, as a
                        duration like 120s or 5m (default 120s)
  BOBR_STREAM_IDLE_TIMEOUT
                        how long a streamed answer may go without a chunk, as
                        a duration like 60s (default 60s)
  BOBR_OUTBOUND_PRIVATE allow or deny: whether vendor and webhook URLs may reach
                        loopback and private addresses (default allow)
  BOBR_BODY_BUDGET      the request bodies the process holds at once, in bytes
                        or with a MiB or GiB suffix (default 512MiB, at least 32MiB)
  BOBR_MEDIA_MAX_BYTES  the largest body a media route reads, like 100MiB
                        (default 100MiB, or BOBR_BODY_BUDGET when smaller;
                        from 1MiB to BOBR_BODY_BUDGET)
  BOBR_SPEECH_MAX_BYTES the largest speech answer bobr buffers, like 25MiB
                        (default 25MiB, from 1MiB to 1GiB)
  BOBR_REALTIME_MAX_SOCKETS
                        the realtime sockets one process holds at once
                        (default 256, from 1 to 100000)
  BOBR_MEDIA_FETCH      on or off: whether bobr fetches a media URL for a vendor
                        that needs the bytes (default on)
  BOBR_LEDGER_SPILL     file for call rows the database cannot take yet; keep it
                        on a disk that survives a restart (default
                        <user cache folder>/bobr/ledger-<port>.ndjson)
  BOBR_BATCH_TICK       how often the batch scheduler runs, as a duration
                        (default 10s, at least 1s)
  BOBR_BATCH_WORKERS    sync and flex batch rows run at once (default 32)
`

// runServe is `bobr serve`. It logs JSON lines to stderr. It takes no word but --help and --json:
// its settings come from BOBR_* variables.
func runServe(ctx context.Context, env Env, args []string) int {
	asJSON := jsonWanted(args)
	for _, a := range args {
		if a == "-h" || a == "-help" || a == "--help" {
			fmt.Fprint(env.Stdout, serveUsage)
			return ExitOK
		}
		if _, ok := jsonFlagValue(a); !ok {
			return fail(env, asJSON, ExitUsage, CodeUsage,
				fmt.Sprintf("bobr serve: unexpected %q; settings come from BOBR_* variables", a), serveUsage)
		}
	}
	cfg, err := config.Load(env.Getenv)
	if err != nil {
		return fail(env, asJSON, ExitUsage, CodeUsage, err.Error(), "")
	}
	var level slog.Level
	_ = level.UnmarshalText([]byte(cfg.LogLevel)) // config.Load allows only valid levels
	log := slog.New(slog.NewJSONHandler(env.Stderr, &slog.HandlerOptions{Level: level}))
	if err := server.Serve(ctx, cfg, log, env.Version); err != nil {
		log.Error("bobr serve failed", "err", err)
		if asJSON {
			return fail(env, true, ExitError, CodeLocal, "bobr serve failed: "+err.Error(), "")
		}
		return ExitError
	}
	if asJSON {
		writeJSONValue(env.Stdout, struct{}{})
	}
	return ExitOK
}
