// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

//go:build !unix

package cli

import "os/exec"

// privateFolder, ownProcessGroup, noLoopback6 and noLoopback4 are up_unix.go's on Linux and macOS. Elsewhere
// bobr up does not run: lockFolder refuses. A CLI there always dials 127.0.0.1 for localhost.
func privateFolder(string) error { return nil }

func ownProcessGroup(*exec.Cmd) {}

func noLoopback6(error) bool { return false }

func noLoopback4(error) bool { return false }
