// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

//go:build unix

package cli

import (
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A folder another user could have made first is refused before bobr up touches Docker or a key file: one
// others can open, or a symlink. A symlink in place of up.lock is refused, and the file it points at is kept.
func TestUpFolderMustBePrivate(t *testing.T) {
	pg := useFakePostgres(t)
	recordBrowser(t)
	f := newUpFixture(t)
	if err := os.Mkdir(f.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(f.dir, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(f.dir, link); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ dir, why string }{
		{f.dir, "it is mode 0755; run chmod 700 " + f.dir},
		{link, "it is a symlink"},
	} {
		r := startUp(t, f.vars, "--dir", c.dir, "--port", strconv.Itoa(f.port), "--no-open")
		code := r.exit(t, 10*time.Second)
		want := "error: " + c.dir + " must be a folder only you can open (mode 0700): " + c.why + "\n"
		if code != ExitConfig || r.stdout.String() != "" || r.stderr.String() != want {
			t.Errorf("bobr up --dir %s: exit %d\nstdout: %s\nstderr: %s\nwant exit 3 and %q", c.dir, code, r.stdout, r.stderr, want)
		}
	}
	if starts, _ := pg.counts(); starts != 0 || pg.checked() != 0 {
		t.Fatalf("Start ran %d times and Check %d times, want 0 and 0", starts, pg.checked())
	}
	noKeyFiles(t, f.dir)

	if err := os.Chmod(f.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(t.TempDir(), "other")
	if err := os.WriteFile(other, []byte("keep\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, filepath.Join(f.dir, "up.lock")); err != nil {
		t.Fatal(err)
	}
	r := startUp(t, f.vars, f.args("--no-open")...)
	if code := r.exit(t, 10*time.Second); code != ExitError || !strings.Contains(r.stderr.String(), "up.lock") {
		t.Fatalf("bobr up with up.lock a symlink: exit %d\nstderr: %s\nwant exit 1 naming up.lock", code, r.stderr)
	}
	if b, _ := os.ReadFile(other); string(b) != "keep\n" {
		t.Fatalf("the file up.lock points at holds %q, want it kept", b)
	}
}

// The fakevendor child runs in a process group of its own, so a terminal's Ctrl-C does not reach it before
// bobr up stops it.
func TestFakevendorOwnProcessGroup(t *testing.T) {
	path := stubFakevendorOnPath(t, "echo 'fake vendor at http://127.0.0.1:1'; exec sleep 60")
	c, err := startFakevendor(path, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	defer c.stop()
	pid := c.cmd.Process.Pid
	pgid, err := syscall.Getpgid(pid)
	if err != nil {
		t.Fatal(err)
	}
	if pgid != pid || pgid == syscall.Getpgrp() {
		t.Fatalf("the child %d is in process group %d, and bobr up in %d; want a group of its own", pid, pgid, syscall.Getpgrp())
	}
}
