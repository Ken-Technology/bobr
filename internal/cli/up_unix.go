// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

//go:build unix

package cli

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"
)

// privateFolder checks that dir is a folder, not a link to one, that this user owns and no one else can open.
func privateFolder(dir string) error {
	st, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	sys, _ := st.Sys().(*syscall.Stat_t)
	var why string
	switch {
	case st.Mode()&os.ModeSymlink != 0:
		why = "it is a symlink"
	case !st.IsDir():
		why = "it is not a folder"
	case sys == nil || int(sys.Uid) != os.Getuid():
		why = "another user owns it"
	case st.Mode().Perm()&0o077 != 0:
		why = fmt.Sprintf("it is mode %04o; run chmod 700 %s", st.Mode().Perm(), dir)
	default:
		return nil
	}
	return fmt.Errorf("%s must be a folder only you can open (mode 0700): %s", dir, why)
}

// ownProcessGroup runs cmd in a process group of its own. The Ctrl-C of a terminal goes to its foreground
// process group, so it then reaches bobr up alone, and bobr up stops the child after the server.
func ownProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// noLoopback6 reports whether err, from a listen on [::1], says the machine has no IPv6 loopback: IPv6 is
// off for the loopback interface (address not available) or in the kernel (address family not supported).
// An address in use is not one of them.
func noLoopback6(err error) bool {
	return errors.Is(err, syscall.EADDRNOTAVAIL) || errors.Is(err, syscall.EAFNOSUPPORT)
}

// noLoopback4 reports whether err, from a dial to 127.0.0.1, can say the machine has no IPv4 loopback: no route
// to it (network unreachable), no address on it (address not available) or no IPv4 in the kernel (address
// family not supported). A refused connection is not one of them: the loopback is there and nothing listens.
// On Linux "address not available" also means the ephemeral ports ran out, so localhostIPv4 checks the
// interface addresses too before it dials ::1.
func noLoopback4(err error) bool {
	return errors.Is(err, syscall.ENETUNREACH) || errors.Is(err, syscall.EADDRNOTAVAIL) || errors.Is(err, syscall.EAFNOSUPPORT)
}
