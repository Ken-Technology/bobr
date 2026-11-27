// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

//go:build unix

package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// lockFolder takes dir/up.lock (an exclusive flock, never waited for) and writes this process's pid in it.
// When another bobr up holds it, the error names that one's pid. The kernel drops the lock when the process
// ends, so a crash leaves no stale lock. release drops it. A symlink in place of up.lock is refused, so the
// truncate below never reaches the file it points at.
func lockFolder(dir string) (release func(), err error) {
	f, err := os.OpenFile(filepath.Join(dir, "up.lock"), os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	for {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if !errors.Is(err, syscall.EINTR) {
			break
		}
	}
	if errors.Is(err, syscall.EWOULDBLOCK) {
		defer f.Close()
		// The holder writes its pid right after it takes the lock: give it a moment.
		pid := ""
		for range 20 {
			b, _ := io.ReadAll(io.NewSectionReader(f, 0, 32))
			if pid = strings.TrimSpace(string(b)); pid != "" {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if pid == "" {
			pid = "unknown"
		}
		return nil, fmt.Errorf("%s is in use by another bobr up: already running (pid %s)", dir, pid)
	}
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("lock %s: %v", f.Name(), err)
	}
	if err := f.Truncate(0); err == nil {
		_, _ = f.WriteAt([]byte(strconv.Itoa(os.Getpid())+"\n"), 0)
	}
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}, nil
}
