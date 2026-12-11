// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
)

func hiRequest() *core.Request {
	return &core.Request{Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: "hi"}}}}}
}

// A row's privacy is checked on add and kept in the header's form.
func TestRowPrivacyChecked(t *testing.T) {
	in := []core.BatchRowIn{{CustomID: "a", Privacy: &core.PrivacyNeed{NoTraining: true, ZDR: true}, Request: hiRequest()},
		{CustomID: "b", Request: hiRequest()}}
	if err := checkRows("op.reply", core.TypeChat, in); err != nil {
		t.Fatal(err)
	}
	rows, err := previewRows(in)
	if err != nil {
		t.Fatal(err)
	}
	if rows[0].Privacy != "zdr, no-training" || rows[1].Privacy != "" {
		t.Errorf("privacy %q and %q, want \"zdr, no-training\" and \"\"", rows[0].Privacy, rows[1].Privacy)
	}
	err = checkRows("op.reply", core.TypeChat, []core.BatchRowIn{{CustomID: "a", Privacy: &core.PrivacyNeed{Regions: []string{"EU"}}, Request: hiRequest()}})
	if !errors.Is(err, core.ErrInvalid) || !strings.Contains(err.Error(), "rows[0]: ") || !strings.Contains(err.Error(), "privacy.regions") {
		t.Errorf("a bad privacy: %v", err)
	}
}

// captureResolver answers model m and records each input.
type captureResolver struct{ got []core.ResolveInput }

func (c *captureResolver) Resolve(_ context.Context, _ *core.Snapshot, in core.ResolveInput) (*core.Resolved, error) {
	c.got = append(c.got, in)
	return &core.Resolved{ModelName: "m"}, nil
}

// Rows with different requirements never share a group, and a group resolves under its row's requirement. A
// security rule: a ZDR row must never be planned as a row with none.
func TestRowPrivacyGroupsAndResolves(t *testing.T) {
	private, plain := core.BatchRow{Tenant: "t1", Privacy: "zdr"}, core.BatchRow{Tenant: "t1"}
	if rowGroup(private) == rowGroup(plain) {
		t.Fatal("a row with privacy shares a group with one without")
	}
	cr := &captureResolver{}
	tk := &Tick{Parts: api.Parts{Resolver: cr}}
	job := &core.BatchJob{Project: "p", Operation: "op.reply"}
	snap := &core.Snapshot{Operations: map[string]core.OperationSpec{"op.reply": {Type: core.TypeChat}}}
	for _, r := range []core.BatchRow{private, plain} {
		if _, err := resolveGroup(context.Background(), tk, job, snap, rowGroup(r)); err != nil {
			t.Fatal(err)
		}
	}
	if n := cr.got[0].Privacy; n == nil || !n.ZDR {
		t.Errorf("the private group resolved with %+v, want zdr", n)
	}
	if !cr.got[1].Privacy.Empty() {
		t.Errorf("the plain group resolved with %+v, want none", cr.got[1].Privacy)
	}
	if in := rowCallInput(job, core.LaneSync, private); in.Privacy != "zdr" || in.Tenant != "t1" {
		t.Errorf("the row's call: privacy %q tenant %q", in.Privacy, in.Tenant)
	}
}

// An OpenAI-compatible line may carry privacy, the object a call's privacy is. Anything else is refused, null
// and a null field included: a line that fills privacy from a template and leaves it unset never loses the
// requirement quietly.
func TestDecodeLinePrivacy(t *testing.T) {
	chat := `{"custom_id":"req-1","method":"POST","url":"/v1/chat/completions","privacy":{"zdr":true},` +
		`"body":{"model":"gpt-x","messages":[{"role":"user","content":"Hi"}]}}`
	row, err := decodeLine(1, []byte(chat), "support.reply", core.TypeChat)
	if err != nil || row.Privacy == nil || !row.Privacy.ZDR {
		t.Fatalf("chat line: %+v, %v", row, err)
	}
	embed := `{"custom_id":"e-1","method":"POST","url":"/v1/embeddings","privacy":{"no_training":true},"body":{"model":"m","input":["a"]}}`
	if row, err = decodeLine(2, []byte(embed), "docs.embed", core.TypeEmbedding); err != nil || row.Privacy == nil || !row.Privacy.NoTraining {
		t.Fatalf("embeddings line: %+v, %v", row, err)
	}
	for _, bad := range []string{`"zdr"`, `{"zdr":true,"color":1}`, `null`, `true`, `[]`, `{"zdr":null}`, `{"zdr":true,"no_training":null}`,
		`{"regions":null}`} {
		_, err = decodeLine(3, []byte(strings.Replace(chat, `{"zdr":true}`, bad, 1)), "support.reply", core.TypeChat)
		if !errors.Is(err, core.ErrInvalid) || err.Error() != "line 3: privacy must be an object of zdr, no_training and regions, as a call's privacy" {
			t.Errorf("privacy %s: %v", bad, err)
		}
	}
	// A bad region label is refused with its line, as a call's privacy refuses it.
	_, err = decodeLine(4, []byte(strings.Replace(chat, `{"zdr":true}`, `{"regions":["EU"]}`, 1)), "support.reply", core.TypeChat)
	if !errors.Is(err, core.ErrInvalid) || !strings.HasPrefix(err.Error(), "line 4: privacy.regions") {
		t.Errorf("a bad region: %v", err)
	}
}

// releaseBefore reads the version a process heartbeats: a release before the minimum is old, and a version that
// names no release is not, since bobr cannot tell how old that build is.
func TestReleaseBefore(t *testing.T) {
	min := [3]int{0, 2, 6}
	for v, want := range map[string]bool{
		"0.2.5": true, "v0.2.5": true, "0.2.0": true, "0.1.9": true, "0.2.5-rc.1": true, "0.2.5+build.7": true,
		"0.2.6": false, "0.2.6-rc.1": false, "0.3.0": false, "1.0.0": false, "0.10.0": false, "v0.2.6": false,
		"dev": false, "devel": false, "": false, "0.2": false, "0.2.5.1": false, "x.2.5": false, "0.2.": false,
	} {
		if got := releaseBefore(v, min); got != want {
			t.Errorf("releaseBefore(%q) = %v, want %v", v, got, want)
		}
	}
}
