// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package fakevendor

import (
	"errors"
	"flag"
	"slices"
	"testing"
)

// Test-only flags, added the way a feature file adds its own.
func init() {
	addFlags(func(fs *flag.FlagSet) func(v *Vendor) error {
		greeting := fs.String("test-greeting", "", "the default answer's text")
		return func(v *Vendor) error {
			if *greeting != "" {
				v.SetDefault(Reply{Text: *greeting})
			}
			return nil
		}
	})
	addFlags(func(fs *flag.FlagSet) func(v *Vendor) error {
		fs.Bool("test-nothing", false, "a flag with nothing to apply")
		return nil
	})
	addFlags(func(fs *flag.FlagSet) func(v *Vendor) error {
		fail := fs.Bool("test-fail", false, "makes applying the flags fail")
		return func(*Vendor) error {
			if *fail {
				return errors.New("test-fail is set")
			}
			return nil
		}
	})
	addFlags(func(fs *flag.FlagSet) func(v *Vendor) error {
		key := fs.String("test-key", "", "a key to add, applied after -test-fail")
		return func(v *Vendor) error {
			if *key != "" {
				v.Keys = append(v.Keys, *key)
			}
			return nil
		}
	})
}

// defineAndParse defines every feature's flags on a new flag set, parses args and returns the apply func.
func defineAndParse(t *testing.T, args ...string) func(v *Vendor) error {
	t.Helper()
	fs := flag.NewFlagSet("fakevendor", flag.ContinueOnError)
	apply := DefineFlags(fs)
	if err := fs.Parse(args); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"keys", "rules", "seed", "test-nothing"} {
		if fs.Lookup(name) == nil {
			t.Fatalf("-%s is not defined", name)
		}
	}
	return apply
}

func TestDefineFlagsParsesAndApplies(t *testing.T) {
	apply := defineAndParse(t, "-test-greeting", "hello there", "-keys", "tk-1, tk-2", "-seed", "7", "-test-key", "tk-3")
	v := Start(t)
	v.Key = "sk-a"
	if err := apply(v); err != nil {
		t.Fatal(err)
	}
	if v.Seed != 7 || !slices.Equal(v.Keys, []string{"tk-1", "tk-2", "tk-3"}) {
		t.Fatalf("seed %d, keys %q", v.Seed, v.Keys)
	}
	status, _, body := fakeCall(t, v, "POST", "/v1/chat/completions", chatFor("m-1", "hi"), "Authorization", "Bearer tk-2")
	if status != 200 || chatText(t, body) != "hello there" {
		t.Fatalf("%d %s", status, body)
	}

	// With no flags given, applying changes nothing but the seed's default.
	v = Start(t)
	if err := defineAndParse(t)(v); err != nil || v.Seed != 1 || v.Keys != nil {
		t.Fatalf("err %v, seed %d, keys %q", err, v.Seed, v.Keys)
	}
}

func TestDefineFlagsStopsAtTheFirstError(t *testing.T) {
	apply := defineAndParse(t, "-test-fail", "-test-key", "tk-9")
	v := Start(t)
	if err := apply(v); err == nil || err.Error() != "test-fail is set" {
		t.Fatalf("err %v", err)
	}
	if v.Keys != nil {
		t.Fatalf("a flag added after the failing one was applied: keys %q", v.Keys)
	}
}
