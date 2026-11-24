// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

//go:build !unix

package ledger

// lockFile takes no lock where flock does not exist: there, two processes must not share a spill file.
func lockFile(string) (unlock func(), err error) { return func() {}, nil }
