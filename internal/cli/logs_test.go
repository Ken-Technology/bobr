// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli_test

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"maps"
	"strings"
	"sync"
	"testing"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// syncBuffer is a bytes.Buffer that handlers on several goroutines can write.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// The server log never holds a key, a secret value or a reason.
func TestLogsHoldNoKeySecretOrReason(t *testing.T) {
	var logs syncBuffer
	srv := servertest.StartEmpty(t, func(p *api.Parts) {
		p.Log = slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	})

	stdout, stderr, code := run(srv.Env, "", "init", "--project", "demo", "--json")
	var created struct {
		Key string `json:"key"`
	}
	if code != 0 || json.Unmarshal([]byte(stdout), &created) != nil || created.Key == "" {
		t.Fatalf("init: exit %d, %q %q", code, stdout, stderr)
	}

	const secret = "sk-live-0123456789-not-for-logs"
	const reason = "rotate the vendor key for ticket QX-77"
	if _, stderr, code := run(srv.Env, secret+"\n", "vendor", "key", "set", "fake-a", "--value", "-", "--reason", reason); code != 0 {
		t.Fatalf("vendor key set: exit %d, %q", code, stderr)
	}

	wrong := "bobr_" + strings.Repeat("W", 40)
	env := maps.Clone(srv.Env)
	env["BOBR_KEY"] = wrong
	if _, stderr, code := run(env, "", "status"); code != 3 || !strings.Contains(stderr, "invalid API key") {
		t.Fatalf("status with a wrong key: exit %d, %q", code, stderr)
	}

	got := logs.String()
	for _, want := range []string{`"msg":"project created"`, `"msg":"secret stored"`, `"status":401`} {
		if !strings.Contains(got, want) {
			t.Errorf("the log has no %s:\n%s", want, got)
		}
	}
	for what, never := range map[string]string{
		"the admin key": created.Key[len("bobr_"):], "the secret value": secret, "the reason": reason,
		"the wrong key": wrong[len("bobr_"):], "an Authorization header": "Bearer",
	} {
		if strings.Contains(got, never) {
			t.Errorf("the log holds %s:\n%s", what, got)
		}
	}
}
