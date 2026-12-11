// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package config

import (
	"strings"
	"testing"
)

// The media settings: their defaults, the media cap under the body budget, and the problems for bad values.
func TestAdaptersMediaConfig(t *testing.T) {
	load := func(extra map[string]string) (Config, error) {
		m := map[string]string{"BOBR_DATABASE_URL": "postgres://localhost/bobr", "BOBR_MASTER_KEY": key32}
		for k, v := range extra {
			m[k] = v
		}
		return Load(env(m))
	}

	c, err := load(nil)
	if err != nil {
		t.Fatal(err)
	}
	if c.MediaMaxBytes != 100<<20 || c.SpeechMaxBytes != 25<<20 || c.MediaFetchOff {
		t.Errorf("defaults: media %d, speech %d, fetch off %v", c.MediaMaxBytes, c.SpeechMaxBytes, c.MediaFetchOff)
	}

	if c, err := load(map[string]string{"BOBR_BODY_BUDGET": "64MiB"}); err != nil || c.MediaMaxBytes != 64<<20 {
		t.Errorf("a 64MiB budget: media %d, %v", c.MediaMaxBytes, err)
	}
	c, err = load(map[string]string{"BOBR_MEDIA_MAX_BYTES": "2097152", "BOBR_SPEECH_MAX_BYTES": "1GiB", "BOBR_MEDIA_FETCH": "off"})
	if err != nil || c.MediaMaxBytes != 2<<20 || c.SpeechMaxBytes != 1<<30 || !c.MediaFetchOff {
		t.Errorf("set: media %d, speech %d, fetch off %v, %v", c.MediaMaxBytes, c.SpeechMaxBytes, c.MediaFetchOff, err)
	}
	if c, err := load(map[string]string{"BOBR_MEDIA_FETCH": "on"}); err != nil || c.MediaFetchOff {
		t.Errorf("BOBR_MEDIA_FETCH=on: fetch off %v, %v", c.MediaFetchOff, err)
	}

	for _, tc := range []struct {
		env  map[string]string
		want string
	}{
		{map[string]string{"BOBR_BODY_BUDGET": "64MiB", "BOBR_MEDIA_MAX_BYTES": "128MiB"},
			"BOBR_MEDIA_MAX_BYTES must be a size of at least 1MiB and at most BOBR_BODY_BUDGET, in bytes or with a MiB or GiB suffix, like 100MiB"},
		{map[string]string{"BOBR_MEDIA_MAX_BYTES": "1000"}, "BOBR_MEDIA_MAX_BYTES must be"},
		{map[string]string{"BOBR_MEDIA_MAX_BYTES": "lots"}, "BOBR_MEDIA_MAX_BYTES must be"},
		{map[string]string{"BOBR_SPEECH_MAX_BYTES": "0"},
			"BOBR_SPEECH_MAX_BYTES must be a size from 1MiB to 1GiB, in bytes or with a MiB or GiB suffix, like 25MiB"},
		{map[string]string{"BOBR_SPEECH_MAX_BYTES": "2GiB"}, "BOBR_SPEECH_MAX_BYTES must be"},
		{map[string]string{"BOBR_MEDIA_FETCH": "maybe"}, "BOBR_MEDIA_FETCH must be on or off"},
	} {
		if _, err := load(tc.env); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%v: %v, want a problem %q", tc.env, err, tc.want)
		}
	}
}

func TestRealtimeMaxSockets(t *testing.T) {
	load := func(v string) (Config, error) {
		m := map[string]string{"BOBR_DATABASE_URL": "postgres://localhost/bobr", "BOBR_MASTER_KEY": key32}
		if v != "" {
			m["BOBR_REALTIME_MAX_SOCKETS"] = v
		}
		return Load(env(m))
	}
	if c, err := load(""); err != nil || c.RealtimeMaxSockets != 256 {
		t.Fatalf("default: %d %v", c.RealtimeMaxSockets, err)
	}
	if c, err := load("1000"); err != nil || c.RealtimeMaxSockets != 1000 {
		t.Fatalf("1000: %d %v", c.RealtimeMaxSockets, err)
	}
	for _, bad := range []string{"0", "100001", "many"} {
		if _, err := load(bad); err == nil || !strings.Contains(err.Error(), "BOBR_REALTIME_MAX_SOCKETS") {
			t.Fatalf("%q: %v", bad, err)
		}
	}
}
