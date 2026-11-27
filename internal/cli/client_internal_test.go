// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// TestConnectionKeyControlKeepsURL checks that a key HTTP cannot carry is errKeyControl, with the URL connection
// read still returned, so init, which sends no key, reaches the saved server rather than the default one.
func TestConnectionKeyControlKeepsURL(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, ".config", "bobr", "config.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		what     string
		envKey   string
		savedKey string
	}{
		{"a BOBR_KEY with a line break", "bobr_a\nb", "bobr_saved"},
		{"a saved key with a line break", "", "bobr_a\nb"},
	} {
		raw, _ := json.Marshal(fileConfig{URL: "http://saved.example:9000/", Key: c.savedKey})
		if err := os.WriteFile(path, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		env := map[string]string{"HOME": home, "BOBR_KEY": c.envKey}
		got, err := connection(func(k string) string { return env[k] })
		if !errors.Is(err, errKeyControl) || got.url != "http://saved.example:9000" || got.key != "" {
			t.Errorf("%s: connection = %+v, %v; want the saved URL, no key, and errKeyControl", c.what, got, err)
		}
	}
}
