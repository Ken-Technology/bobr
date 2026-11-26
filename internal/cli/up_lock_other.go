// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

//go:build !unix

package cli

import "errors"

// lockFolder is up_lock_unix.go's on Linux and macOS. Elsewhere bobr up does not run.
func lockFolder(dir string) (release func(), err error) {
	return nil, errors.New("bobr up runs on Linux and macOS")
}
