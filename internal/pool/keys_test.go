// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package pool

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/secretbox"
)

func TestFingerprint(t *testing.T) {
	fp := Fingerprint("http://alpha.test/v1", "sk-alpha")
	if !regexp.MustCompile(`^[0-9a-f]{16}$`).MatchString(fp) {
		t.Fatalf("Fingerprint = %q, want 16 lowercase hex characters", fp)
	}
	sum := sha256.Sum256([]byte("http://alpha.test/v1\nsk-alpha"))
	if want := hex.EncodeToString(sum[:])[:16]; fp != want {
		t.Errorf("Fingerprint = %q, want %q", fp, want)
	}
	if again := Fingerprint("http://alpha.test/v1", "sk-alpha"); again != fp {
		t.Errorf("Fingerprint changed between calls: %q, %q", fp, again)
	}
	if other := Fingerprint("http://alpha.test/v1", "sk-other"); other == fp {
		t.Errorf("another key has the same fingerprint %q", fp)
	}
	if other := Fingerprint("http://beta.test/v1", "sk-alpha"); other == fp {
		t.Errorf("another base URL has the same fingerprint %q", fp)
	}

	box := &countingBox{}
	c := &keyCache{box: box}
	snap := testSnap()

	// The operator's key, opened with the project's and key ref's associated data.
	if got := c.credential(snap, alpha()); got != fp {
		t.Errorf("alpha's credential = %q, want Fingerprint(base URL, key) %q", got, fp)
	}
	if !slices.Contains(box.aads, string(secretbox.SecretAAD("demo", "alpha-key"))) {
		t.Errorf("Open got associated data %q, want SecretAAD(demo, alpha-key) among them", box.aads)
	}
	// Two projects on one vendor account share the credential.
	other := testSnap()
	other.Project = "other"
	if got := c.credential(other, alpha()); got != fp {
		t.Errorf("project other's alpha credential = %q, want the same %q", got, fp)
	}
	// A vendor with no key, and one whose key does not open, hash an empty key.
	if got, want := c.credential(snap, core.RouteVendor{Vendor: "gamma"}), Fingerprint("http://gamma.test/v1", ""); got != want {
		t.Errorf("gamma's credential = %q, want %q", got, want)
	}
	bad := testSnap()
	bad.Project, bad.Secrets["alpha-key"] = "bad", []byte("bad")
	if got, want := c.credential(bad, alpha()), Fingerprint("http://alpha.test/v1", ""); got != want {
		t.Errorf("a key that does not open: credential = %q, want %q", got, want)
	}

	// A tenant's entry uses its key id in place of the key, and opens nothing.
	opens := box.count()
	tenant := alpha()
	tenant.Credential = "tk_1"
	if payer, _ := core.PayerOf(tenant); payer != core.PayerTenant {
		t.Fatalf("PayerOf(entry with a credential) = %q, want tenant", payer)
	}
	if got, want := c.credential(snap, tenant), Fingerprint("http://alpha.test/v1", "tk_1"); got != want {
		t.Errorf("a tenant entry's credential = %q, want Fingerprint(base URL, key id) %q", got, want)
	}
	if box.count() != opens {
		t.Errorf("a tenant entry opened %d keys", box.count()-opens)
	}

	// The keys open once per vendor per change, not per call.
	box2 := &countingBox{}
	p := New(Options{Box: box2, Clock: newTestClock(), Node: "n-self"})
	res := poolRes(core.PoolSpec{}, alpha(), beta())
	for range 5 {
		if err := p.Wrap(&fakeInner{sends: []string{"alpha"}}).Do(context.Background(), snap, res, core.RouteHints{}, okSend, noAttempt); err != nil {
			t.Fatal(err)
		}
	}
	if n := box2.count(); n != 2 {
		t.Errorf("five calls opened %d keys, want 2: alpha's and beta's, once", n)
	}
	snap.LastChangeID++
	if err := p.Wrap(&fakeInner{}).Do(context.Background(), snap, res, core.RouteHints{}, okSend, noAttempt); err != nil {
		t.Fatal(err)
	}
	if n := box2.count(); n != 4 {
		t.Errorf("after a change, %d opens, want 4: each key once more", n)
	}

	// No plaintext key is kept anywhere in the pool's state.
	var state string
	p.locked(func() {
		state = fmt.Sprintf("%+v %+v", p.keys.projects, p.members)
		for _, m := range p.members {
			state += fmt.Sprintf("%+v", *m)
		}
	})
	for _, key := range []string{"sk-alpha", "sk-beta"} {
		if strings.Contains(state, key) {
			t.Errorf("the pool keeps the key %q: %s", key, state)
		}
	}
}
