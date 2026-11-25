// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import (
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
)

// openAITestStore is a core.Store no test calls.
type openAITestStore struct{ core.Store }

type openAITestClock struct{}

func (openAITestClock) Now() time.Time { return time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC) }

// New builds the openai batch adapter that adapter_openai.go registers, with the shared client.
func TestOpenAIAdapterRegistered(t *testing.T) {
	b, err := New(Deps{Store: openAITestStore{}, Registry: new(registry.Memory), MasterKey: make([]byte, 32), Client: &http.Client{},
		Tick: 10 * time.Second, Workers: 1, Clock: openAITestClock{}, Log: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	a := b.env.Adapter("openai")
	if a == nil || a.Name() != "openai" || a.Defaults().API != "openai" {
		t.Fatalf("Adapter(openai) = %v", a)
	}
}
