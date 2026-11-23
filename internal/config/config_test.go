// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package config

import (
	"bytes"
	"reflect"
	"strings"
	"testing"
)

// key32 is the base64 of 32 bytes of 0x01.
const key32 = "AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE="

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestLoadEmptyNamesEveryMissingVariable(t *testing.T) {
	_, err := Load(env(nil))
	if err == nil {
		t.Fatal("Load with an empty environment succeeded")
	}
	for _, name := range []string{"BOBR_DATABASE_URL", "BOBR_MASTER_KEY"} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("error %q does not name %s", err, name)
		}
	}
}

func TestLoadDefaults(t *testing.T) {
	c, err := Load(env(map[string]string{
		"BOBR_DATABASE_URL": "postgres://u:p@localhost:5432/bobr",
		"BOBR_MASTER_KEY":   key32,
	}))
	if err != nil {
		t.Fatal(err)
	}
	if c.Listen != ":8080" || c.LogLevel != "info" {
		t.Errorf("defaults: Listen=%q LogLevel=%q", c.Listen, c.LogLevel)
	}
	if !bytes.Equal(c.MasterKey, bytes.Repeat([]byte{1}, 32)) {
		t.Errorf("MasterKey = %x", c.MasterKey)
	}
	if c.BootstrapToken != "" || c.PublicURL != "" {
		t.Errorf("optional values set: %+v", c)
	}
}

func TestLoadAll(t *testing.T) {
	c, err := Load(env(map[string]string{
		"BOBR_DATABASE_URL":    "postgres://u:p@db:5432/bobr",
		"BOBR_LISTEN":          "127.0.0.1:9090",
		"BOBR_MASTER_KEY":      key32,
		"BOBR_BOOTSTRAP_TOKEN": "boot",
		"BOBR_LOG_LEVEL":       "debug",
		"BOBR_PUBLIC_URL":      "https://bobr.example.com",
	}))
	if err != nil {
		t.Fatal(err)
	}
	want := Config{
		DatabaseURL:    "postgres://u:p@db:5432/bobr",
		Listen:         "127.0.0.1:9090",
		MasterKey:      bytes.Repeat([]byte{1}, 32),
		BootstrapToken: "boot",
		LogLevel:       "debug",
		PublicURL:      "https://bobr.example.com",
	}
	if !reflect.DeepEqual(c, want) {
		t.Errorf("got %+v, want %+v", c, want)
	}
}

func TestLoadMalformed(t *testing.T) {
	_, err := Load(env(map[string]string{
		"BOBR_DATABASE_URL": "postgres://localhost/bobr",
		"BOBR_MASTER_KEY":   "c2hvcnQ=", // base64 of "short"
		"BOBR_LOG_LEVEL":    "loud",
		"BOBR_PUBLIC_URL":   "bobr.example.com",
	}))
	if err == nil {
		t.Fatal("Load succeeded")
	}
	for _, name := range []string{"BOBR_MASTER_KEY", "BOBR_LOG_LEVEL", "BOBR_PUBLIC_URL"} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("error %q does not name %s", err, name)
		}
	}
	if strings.Contains(err.Error(), "BOBR_DATABASE_URL") {
		t.Errorf("error %q names BOBR_DATABASE_URL, which is set", err)
	}
}

func TestLoadMasterKeyNotBase64(t *testing.T) {
	_, err := Load(env(map[string]string{
		"BOBR_DATABASE_URL": "postgres://localhost/bobr",
		"BOBR_MASTER_KEY":   "not base64!",
	}))
	if err == nil || !strings.Contains(err.Error(), "BOBR_MASTER_KEY") {
		t.Fatalf("error %v should name BOBR_MASTER_KEY", err)
	}
}
