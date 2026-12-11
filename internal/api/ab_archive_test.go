// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// abArchiveLines is, as NDJSON, an archived experiment with two arms, one readout and n assignments.
func abArchiveLines(name string, n int) string {
	var b strings.Builder
	fmt.Fprintf(&b, `{"type":"experiment","name":%q,"tenant":"acme","kind":"subject_line","title":"Short subjects",`+
		`"arms":[{"name":"control","control":true},{"name":"short"}],"status":"concluded","decision":{"winner":"short"},`+
		`"started_at":"2025-03-01T09:00:00Z","ended_at":"2025-03-20T09:00:00Z","origin_at":"2025-03-01T09:00:00Z",`+
		`"origin_by":"ana","external_id":"exp-%s"}`+"\n", name, name)
	fmt.Fprintf(&b, `{"type":"readout","experiment":%q,"at":"2025-03-10T00:00:00Z","payload":{"reply_rate":0.04},`+
		`"external_id":"ro-%s"}`+"\n", name, name)
	for i := range n {
		fmt.Fprintf(&b, `{"type":"assignment","experiment":%q,"unit_key":"u%05d","arm":"%s","at":"2025-03-02T00:00:00Z",`+
			`"external_id":"as-%s-%d"}`+"\n", name, i, []string{"control", "short"}[i%2], name, i)
	}
	return b.String()
}

// abArchivePost posts an archive import body and returns the status and decoded answer.
func abArchivePost(t *testing.T, srv *servertest.Server, query, body string, header ...string) (int, map[string]any) {
	t.Helper()
	resp, raw := srv.Do(t, "POST", "/admin/v1/ab/archive/import"+query, body,
		append([]string{"Content-Type", "application/x-ndjson"}, header...)...)
	return resp.StatusCode, decode(t, raw)
}

const abArchiveGhost = `{"type":"readout","experiment":"ghost","at":"2025-03-10T00:00:00Z","payload":{},"external_id":"ro-ghost"}` + "\n"

func TestABArchiveImportRoute(t *testing.T) {
	srv := servertest.Start(t)
	for _, c := range []struct{ body, prefix string }{
		{`{"type":"trial","name":"a"}`, `line 1: type must be experiment, readout or assignment, not "trial"`},
		{abArchiveLines("subject/short", 0) + `{"type":"assignment","experiment":"subject/short","unit_key":"u1","arm":"short",` +
			`"at":"2025-03-02T00:00:00Z","external_id":"x","extra":1}`, `line 3: json: unknown field "extra"`},
		{`{"type":"experiment","name":"Subject Short","arms":[{"name":"a"}],"origin_at":"2025-03-01T00:00:00Z","external_id":"e"}`,
			`line 1: name "Subject Short" must be`},
		{abArchiveLines("subject/short", 0) + abArchiveLines("subject/short", 0), "line 3: experiment subject/short is on line 1 too"},
		{"\n" + abArchiveGhost, "line 2: experiment ghost is not archived, and no experiment line of this body has that name"},
	} {
		status, v := abArchivePost(t, srv, "", c.body)
		wantPrefix(t, status, v, http.StatusBadRequest, "invalid", c.prefix)
	}
	reader, _ := rolesNewKey(t, srv, "reader", core.RoleRead)
	status, v := abArchivePost(t, srv, "", abArchiveLines("subject/short", 2), "Authorization", "Bearer "+reader)
	wantPrefix(t, status, v, http.StatusForbidden, "forbidden", "")

	status, v = abArchivePost(t, srv, "?dry_run=true", abArchiveLines("subject/short", 4)+abArchiveGhost)
	if status != http.StatusOK || at(v, "dry_run") != true || at(v, "experiments", "inserted") != 1.0 ||
		at(v, "readouts", "inserted") != 2.0 || at(v, "assignments", "inserted") != 4.0 || fmt.Sprint(at(v, "unknown_experiments")) != "[ghost]" {
		t.Fatalf("dry run: %d %v", status, v)
	}
	var n int
	if err := srv.Store.Pool().QueryRow(context.Background(), `SELECT count(*) FROM ab_archive_experiments`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("after the refusals and the dry run the archive holds %d experiments (%v)", n, err)
	}
}

// An archived experiment named like the live one, marked running, with an assignment for u0001, changes nothing a
// call sees: the snapshot, the experiment list, resolve and the call's ledger row stay as they were.
func TestABArchiveNeverDrivesTraffic(t *testing.T) {
	srv := startSlice(t)
	status, v := abArchivePost(t, srv, "", `{"type":"experiment","name":"draft-concise","status":"running",`+
		`"arms":[{"name":"default","control":true},{"name":"concise"}],"origin_at":"2025-03-01T00:00:00Z","external_id":"old-1"}`+"\n"+
		`{"type":"assignment","experiment":"draft-concise","unit_key":"u0001","arm":"concise","at":"2025-03-02T00:00:00Z","external_id":"old-a1"}`)
	if status != http.StatusOK || at(v, "experiments", "inserted") != 1.0 || at(v, "assignments", "inserted") != 1.0 {
		t.Fatalf("import: %d %v", status, v)
	}

	snap, err := srv.Parts.Store.LoadSnapshot(context.Background(), srv.Project)
	if err != nil {
		t.Fatal(err)
	}
	if spec, ok := snap.Experiments["draft-concise"]; !ok || len(snap.Experiments) != 1 || spec.WithDefaults().State != core.ExperimentDraft {
		t.Fatalf("snapshot experiments %+v, want only the registry's draft draft-concise", snap.Experiments)
	}
	resp, body := srv.Do(t, "GET", "/admin/v1/experiments", "")
	var list struct {
		Experiments []core.ExperimentSummary `json:"experiments"`
	}
	if err := json.Unmarshal(body, &list); err != nil || resp.StatusCode != http.StatusOK || len(list.Experiments) != 1 ||
		list.Experiments[0].Spec.WithDefaults().State != core.ExperimentDraft {
		t.Fatalf("experiment list: %d %s", resp.StatusCode, body)
	}
	resp, body = srv.Do(t, "GET", "/admin/v1/resolve?operation=support.draft&unit=u0001", "")
	if r := decode(t, body); resp.StatusCode != http.StatusOK || r["variant"] != "default" || r["experiment"] != nil {
		t.Fatalf("resolve u0001: %d %s, want variant default and no experiment", resp.StatusCode, body)
	}
	resp, body = chat(t, srv, sayHi, core.HeaderOperation, "support.draft", core.HeaderUnit, "u0001")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("call: %d %s", resp.StatusCode, body)
	}
	if row := oneRow(t, srv, resp); row.Experiment != "" || row.Variant != "default" {
		t.Fatalf("ledger row experiment %q variant %q, want no experiment and variant default", row.Experiment, row.Variant)
	}
}
