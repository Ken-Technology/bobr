// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package subscription

import (
	"context"
	"time"
)

// SetLimits sets a runner's time limit per call and its wait between two attempts, so a test waits
// milliseconds, not minutes.
func SetLimits(r *Runner, timeout, wait time.Duration) { r.timeout, r.wait = timeout, wait }

// StdinOf answers what a runner writes on the tool's standard input for p.
func StdinOf(r *Runner, p Prompt) string { return r.tool.stdin(p) }

// ArgsOf answers the command line a runner starts the tool with for p.
func ArgsOf(r *Runner, p Prompt, systemFile string) []string { return r.tool.args(p, systemFile) }

// EnvOf answers the environment a runner starts the tool with, in the working folder dir.
func EnvOf(r *Runner, dir string) []string { return r.env(dir) }

// ProofOf runs a runner's proof alone, without the --version that Check reads first.
func ProofOf(ctx context.Context, r *Runner) (string, error) { return r.tool.proof(ctx, r) }
