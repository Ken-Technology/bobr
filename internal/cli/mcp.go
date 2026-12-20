// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"context"
	"flag"
	"fmt"
	"strings"

	"github.com/Ken-Technology/bobr/internal/catalog"
	"github.com/Ken-Technology/bobr/internal/mcp"
)

// mcpSummary is the line bobr help prints for bobr mcp. It names every CLI-only command of the catalog and the
// local commands an agent might look for.
const mcpSummary = "serve the commands as MCP tools on stdin and stdout, for a coding agent " +
	"(not vendor key set, vendor key rotate, secret set, tenant-key set, tenant delete, tenant delete-session-scores, " +
	"label import, price set, price import or ledger import)"

func init() {
	registerLocal(localCommand{path: []string{"mcp"}, usage: "mcp", summary: mcpSummary, run: runMCP})
}

// runMCP is `bobr mcp`: the catalog as MCP tools on standard input and output, each tool call sent to
// bobr at BOBR_URL with BOBR_KEY. Once serving starts, standard output carries only MCP messages.
func runMCP(ctx context.Context, env Env, args []string) int {
	lc := localCommand{path: []string{"mcp"}, usage: "mcp", summary: mcpSummary}
	fs := flag.NewFlagSet("bobr mcp", flag.ContinueOnError)
	pos, code, ok := localParse(env, lc, fs, args)
	if !ok {
		return code
	}
	if len(pos) > 0 {
		return localUsageError(env, lc, fs, fmt.Sprintf("unexpected %q", strings.Join(pos, " ")))
	}
	c, err := connection(env.Getenv)
	if err != nil {
		fmt.Fprintf(env.Stderr, "error: %v\n", err)
		return ExitError
	}
	doer := mcp.DoerFunc(func(ctx context.Context, req catalog.Request) (int, []byte, error) {
		status, body, err := send(ctx, c, req)
		if err != nil {
			return 0, nil, fmt.Errorf("cannot reach bobr at %s: %w", c.url, err)
		}
		return status, body, nil
	})
	err = mcp.New(catalog.All(), env.Version).ServeStdio(ctx, env.Stdin, env.Stdout, doer)
	if err != nil && ctx.Err() == nil {
		fmt.Fprintf(env.Stderr, "error: %v\n", err)
		return ExitError
	}
	return ExitOK
}
