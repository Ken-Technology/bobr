// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package config

import (
	"os"
	"regexp"
	"strconv"
	"testing"
	"time"
)

// closeWaits is how long bobr serve may still run after BOBR_SHUTDOWN_TIMEOUT:
// Server.Background's stop in internal/server/server.go waits up to 10s for the
// calls in flight, 10s to close the capture writer and 10s to close the ledger.
const closeWaits = 30 * time.Second

// TestComposeStopGraceCoversShutdown checks that Docker does not kill bobr while
// it still closes the ledger: stop_grace_period in compose.yaml must be at least
// the default shutdown timeout plus the waits that follow it.
func TestComposeStopGraceCoversShutdown(t *testing.T) {
	b, err := os.ReadFile("../../compose.yaml")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^\s*stop_grace_period:\s*(\d+)s\s*$`).FindSubmatch(b)
	if m == nil {
		t.Fatal("compose.yaml has no stop_grace_period: <n>s line")
	}
	n, err := strconv.Atoi(string(m[1]))
	if err != nil {
		t.Fatal(err)
	}
	grace := time.Duration(n) * time.Second

	c, err := Load(env(map[string]string{"BOBR_DATABASE_URL": "postgres://localhost/bobr", "BOBR_MASTER_KEY": key32}))
	if err != nil {
		t.Fatal(err)
	}
	if want := c.ShutdownTimeout + closeWaits; grace < want {
		t.Errorf("compose.yaml stop_grace_period is %s, want at least %s: the default BOBR_SHUTDOWN_TIMEOUT (%s) "+
			"plus %s, up to 10s each for the calls in flight, the capture writer and the ledger", grace, want, c.ShutdownTimeout, closeWaits)
	}
}
