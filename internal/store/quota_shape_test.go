// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// TestQuotaNamesKeepAQuotaShape: a budget named quota.* is written only in a quota's shape, so it never leaves the
// quota list while it still counts; one stored out of shape before the rule may still be written as it is.
func TestQuotaNamesKeepAQuotaShape(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	// The objects the refused specs name, so only the quota shape refuses them.
	for _, o := range []struct {
		kind       core.Kind
		name, spec string
	}{
		{core.KindVendor, "fake-a", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`},
		{core.KindModel, "small-1", `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1"}]}]}`},
		{core.KindGroup, "support", `{}`},
		{core.KindOperation, "support.reply", `{"group":"support","type":"chat","settings":{"model":"small-1"}}`},
	} {
		if _, _, err := st.Put(ctx, objPut(o.kind, o.name, o.spec)); err != nil {
			t.Fatalf("put %s %s: %v", o.kind, o.name, err)
		}
	}
	const quota = `{"match":{"caller":["ci-bot"]},"limit":5,"window":"month","hard":true}`
	if _, _, err := st.Put(ctx, objPut(core.KindBudget, "quota.caller.ci-bot", quota)); err != nil {
		t.Fatalf("a quota: %v", err)
	}
	for _, tc := range []struct{ what, name, spec string }{
		{"a week window", "quota.caller.ci-bot", `{"match":{"caller":["ci-bot"]},"limit":5,"window":"week","hard":true}`},
		{"two alert points", "quota.caller.ci-bot", `{"match":{"caller":["ci-bot"]},"limit":5,"alert_at":[0.5,0.8],"hard":true}`},
		{"block and a cheaper model", "quota.caller.ci-bot", `{"match":{"caller":["ci-bot"]},"limit":5,"hard":true,"switch_to":"small-1"}`},
		{"a name that is no quota's", "quota.team-x", `{"match":{"operation":["support.reply"]},"limit":5}`},
		{"a second caller", "quota.caller.nightly-job", `{"match":{"caller":["nightly-job","ci-bot"]},"limit":5}`},
	} {
		_, _, err := st.Put(ctx, objPut(core.KindBudget, tc.name, tc.spec))
		if !errors.Is(err, core.ErrInvalid) || !strings.Contains(err.Error(), "budget "+tc.name+" is named as a quota") {
			t.Errorf("%s: %v, want the quota shape refusal", tc.what, err)
		}
	}
	// A budget not in the project yet, such as one in a file applied to a new project, is told how to come in.
	_, _, err := st.Put(ctx, objPut(core.KindBudget, "quota.team-y", `{"match":{"operation":["support.reply"]},"limit":5}`))
	if err == nil || !strings.Contains(err.Error(), "budget quota.team-y is named as a quota") ||
		!strings.Contains(err.Error(), `To bring it in, rename it to a name that does not start with "quota."`) {
		t.Errorf("a new budget out of shape: %v", err)
	}
	// Written before the rule, out of shape: it may still be written as it is, and changed in ways that keep it so.
	if _, err := st.Pool().Exec(ctx, `INSERT INTO registry_objects (project, kind, name, version, spec, updated_by)
		VALUES ('demo', 'budget', 'quota.caller.nightly-job', 1, '{"match":{"caller":["nightly-job"]},"split_by":["model"],"limit":5,"hard":true}', 'admin')`); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.Put(ctx, objPut(core.KindBudget, "quota.caller.nightly-job",
		`{"match":{"caller":["nightly-job"]},"split_by":["model"],"limit":9,"hard":true}`)); err != nil {
		t.Fatalf("a legacy budget out of shape: %v", err)
	}
	// A key rename rewrites it in place, still out of shape.
	key := core.APIKey{ID: core.NewID(), Project: "demo", Name: "nightly-job", Role: core.RoleCall, Prefix: "bobr_nightly"}
	if _, err := st.CreateKey(ctx, key, fmt.Sprintf("%064x", 400), keyAudit); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := st.RenameKey(ctx, "demo", key.ID, "nightly-runner", keyAudit, false); err != nil {
		t.Fatalf("rename the key of a legacy budget: %v", err)
	}
	legacy, err := st.GetObject(ctx, "demo", core.KindBudget, "quota.caller.nightly-job")
	if err != nil || !strings.Contains(string(legacy.Spec), `"caller":["nightly-runner"]`) {
		t.Fatalf("the legacy budget after the rename: %+v %v", legacy, err)
	}
	// Deleting is always allowed.
	if _, _, err := st.Put(ctx, core.PutObject{Project: "demo", Kind: core.KindBudget, Name: "quota.caller.ci-bot", Delete: true,
		Reason: "test", Actor: "admin", ActorKind: "key"}); err != nil {
		t.Fatalf("delete: %v", err)
	}
}
