// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/alerts"
	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/cli"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// alertsNoJob drops the alerts job, so a test that runs alerts.Pass itself is the only pass.
func alertsNoJob(p *api.Parts) {
	p.Jobs = slices.DeleteFunc(p.Jobs, func(j api.Job) bool { return j.Name == "observability.alerts" })
}

// alertsHook puts the webhook channel hook in the project's settings, which an alert that notifies it needs.
func alertsHook(t *testing.T, srv *servertest.Server) {
	t.Helper()
	srv.MustCLI(t, "set", "settings", "project", "--patch",
		`{"observability":{"channels":{"hook":{"type":"webhook","url":"http://127.0.0.1:9/hook"}}}}`, "--reason", "test")
}

// alertsPut writes one alert object through the store, for tests that need many quickly.
func alertsPut(t *testing.T, srv *servertest.Server, name, spec string) {
	t.Helper()
	if _, _, err := srv.Store.Put(context.Background(), core.PutObject{Project: srv.Project, Kind: core.KindAlert, Name: name,
		Spec: json.RawMessage(spec), Reason: "test", Actor: "admin", ActorKind: "key"}); err != nil {
		t.Fatalf("put alert %s: %v", name, err)
	}
}

type alertsListed struct {
	Alerts []struct {
		Name       string            `json:"name"`
		Version    int64             `json:"version"`
		Spec       core.AlertSpec    `json:"spec"`
		States     []core.AlertState `json:"states"`
		OverLimit  bool              `json:"over_limit"`
		WhereError *string           `json:"where_error"`
	} `json:"alerts"`
}

func alertsList(t *testing.T, srv *servertest.Server, query string) alertsListed {
	t.Helper()
	resp, body := srv.Do(t, "GET", "/admin/v1/alerts"+query, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /admin/v1/alerts%s: %d %s", query, resp.StatusCode, body)
	}
	var out alertsListed
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("GET /admin/v1/alerts%s: %v: %s", query, err, body)
	}
	for _, a := range out.Alerts {
		if a.States == nil || a.WhereError == nil {
			t.Fatalf("GET /admin/v1/alerts%s: %s has a null states or no where_error: %s", query, a.Name, body)
		}
	}
	return out
}

func alertsEvents(t *testing.T, srv *servertest.Server, name, query string) []core.AlertEvent {
	t.Helper()
	resp, body := srv.Do(t, "GET", "/admin/v1/alerts/"+name+"/events"+query, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("events of %s%s: %d %s", name, query, resp.StatusCode, body)
	}
	var out struct {
		Events []core.AlertEvent `json:"events"`
	}
	if err := json.Unmarshal(body, &out); err != nil || out.Events == nil {
		t.Fatalf("events of %s%s: %v: %s", name, query, err, body)
	}
	return out.Events
}

// recordingNotifier records each notification and answers ok.
type recordingNotifier struct {
	mu   sync.Mutex
	sent []core.Notification
}

func (n *recordingNotifier) Notify(_ context.Context, _, _ string, msg core.Notification) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.sent = append(n.sent, msg)
	return nil
}

func TestAlertsRoute(t *testing.T) {
	srv := servertest.Start(t, alertsNoJob)
	alertsHook(t, srv)
	keys := rolesKeys(t, srv)
	asChange := []string{"Authorization", "Bearer " + keys[core.RoleChange], core.HeaderReason, "alerts test"}
	for name, spec := range map[string]string{
		"support-errors": `{"measure":"errors","by":"vendor","window":"5m","condition":{"op":">=","value":3},"min_calls":0,"notify":["hook"]}`,
		"spend":          `{"measure":"cost_usd","window":"1h","condition":{"op":">","value":100},"notify":["hook"]}`,
	} {
		resp, body := srv.Do(t, "PUT", "/admin/v1/objects/alert/"+name, `{"spec":`+spec+`}`, asChange...)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("put alert %s with a change key: %d %s", name, resp.StatusCode, body)
		}
	}

	all := alertsList(t, srv, "")
	if len(all.Alerts) != 2 || all.Alerts[0].Name != "spend" || all.Alerts[1].Name != "support-errors" {
		t.Fatalf("alerts %+v, want spend then support-errors", all.Alerts)
	}
	for _, a := range all.Alerts {
		if a.Version != 1 || len(a.States) != 0 || a.OverLimit || *a.WhereError != "" || a.Spec.Window == "" {
			t.Errorf("alert %+v", a)
		}
	}
	if all.Alerts[1].Spec.Measure != "errors" || all.Alerts[1].Spec.By != "vendor" || !slices.Equal(all.Alerts[1].Spec.Notify, []string{"hook"}) {
		t.Errorf("support-errors spec %+v", all.Alerts[1].Spec)
	}
	if one := alertsList(t, srv, "?name=spend"); len(one.Alerts) != 1 || one.Alerts[0].Name != "spend" {
		t.Fatalf("?name=spend: %+v", one.Alerts)
	}
	resp, body := srv.Do(t, "GET", "/admin/v1/alerts?name=nope", "")
	wantError(t, resp, body, http.StatusNotFound, "not_found", "alert nope does not exist")

	// Three failing calls and two good ones on fake-a alone: errors by vendor fires for fake-a.
	fa := fakevendor.Start(t)
	srv.RegisterSlice(t, fa, nil)
	resp, body = srv.Do(t, "PUT", "/admin/v1/objects/model/small-1", `{"spec":{"types":["chat"],"price":{"input":1,"output":2},`+
		`"capabilities":{"thinking_levels":["low","medium","high"]},"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1"}]}]}}`,
		core.HeaderReason, "one tier")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("route small-1 to fake-a alone: %d %s", resp.StatusCode, body)
	}
	fa.Script(fakevendor.Reply{Status: 500}, fakevendor.Reply{Status: 500}, fakevendor.Reply{Status: 500})
	for range 5 {
		srv.Do(t, "POST", "/v1/chat/completions", `{"model":"small-1","messages":[{"role":"user","content":"Say hi"}]}`,
			core.HeaderOperation, "support.reply")
	}
	srv.Settle(t)

	ctx := context.Background()
	notifier := &recordingNotifier{}
	now := time.Now().UTC()
	if err := alerts.Pass(ctx, srv.Store, notifier, now, "", slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	if len(notifier.sent) != 1 || notifier.sent[0].Title != "support-errors firing (vendor fake-a)" {
		t.Fatalf("sent %+v, want support-errors firing for fake-a", notifier.sent)
	}
	got := alertsList(t, srv, "?name=support-errors")
	if len(got.Alerts) != 1 || len(got.Alerts[0].States) != 1 {
		t.Fatalf("support-errors after the pass: %+v", got.Alerts)
	}
	if s := got.Alerts[0].States[0]; s.Project != srv.Project || s.Alert != "support-errors" || s.Series != "fake-a" || s.State != "firing" ||
		s.Value < 3 || s.Calls < 3 || s.LastNotifiedAt.IsZero() {
		t.Fatalf("support-errors state %+v", s)
	}
	if spend := alertsList(t, srv, "?name=spend"); len(spend.Alerts[0].States) != 0 {
		t.Fatalf("spend has fewer than 20 calls, so no state: %+v", spend.Alerts[0].States)
	}

	// Ten minutes on, the window is empty: with min_calls 0 the series resolves.
	if err := alerts.Pass(ctx, srv.Store, notifier, now.Add(10*time.Minute), "", slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	events := alertsEvents(t, srv, "support-errors", "")
	if len(events) != 2 || events[0].To != "resolved" || events[1].From != "ok" || events[1].To != "firing" ||
		events[0].ID <= events[1].ID || events[1].Series != "fake-a" || events[1].Channels["hook"] != "ok" || events[1].Threshold != 3 {
		t.Fatalf("events %+v, want resolved then firing", events)
	}
	if page := alertsEvents(t, srv, "support-errors", "?limit=1"); len(page) != 1 || page[0].ID != events[0].ID {
		t.Fatalf("limit=1: %+v", page)
	}
	if page := alertsEvents(t, srv, "support-errors", "?before="+strconv.FormatInt(events[0].ID, 10)); len(page) != 1 || page[0].ID != events[1].ID {
		t.Fatalf("before the newest: %+v", page)
	}
	if none := alertsEvents(t, srv, "deleted-long-ago", ""); len(none) != 0 {
		t.Fatalf("an unknown alert's events: %+v", none)
	}
	for _, q := range []string{"?limit=0", "?limit=501", "?limit=x"} {
		resp, body := srv.Do(t, "GET", "/admin/v1/alerts/support-errors/events"+q, "")
		wantError(t, resp, body, http.StatusBadRequest, "invalid", "limit must be a whole number from 1 to 500")
	}
	for _, q := range []string{"?before=x", "?before=0"} {
		resp, body := srv.Do(t, "GET", "/admin/v1/alerts/support-errors/events"+q, "")
		wantError(t, resp, body, http.StatusBadRequest, "invalid", "before must be an event id")
	}
	// A name no alert can have has no history either: an empty list, not a database error.
	for _, name := range []string{"%00bad", "%ff"} {
		if none := alertsEvents(t, srv, name, ""); len(none) != 0 {
			t.Fatalf("events of %s: %+v", name, none)
		}
	}

	// A series written while spend had by is not one of spend's now: the route leaves it out.
	stale := core.AlertState{Project: srv.Project, Alert: "spend", Series: "fake-z", State: "firing", Since: now}
	if err := srv.Store.PutAlertStates(ctx, []core.AlertState{stale}, nil); err != nil {
		t.Fatal(err)
	}
	if spend := alertsList(t, srv, "?name=spend"); len(spend.Alerts[0].States) != 0 {
		t.Fatalf("spend has no by, so series fake-z is not its: %+v", spend.Alerts[0].States)
	}
}

func TestAlertsOverLimit(t *testing.T) {
	srv := servertest.Start(t, alertsNoJob)
	for i := range 101 {
		alertsPut(t, srv, fmt.Sprintf("a%03d", i), `{"measure":"errors","window":"5m","condition":{"op":">","value":1}}`)
	}
	got := alertsList(t, srv, "")
	if len(got.Alerts) != 101 {
		t.Fatalf("%d alerts, want 101", len(got.Alerts))
	}
	for i, a := range got.Alerts {
		if want := fmt.Sprintf("a%03d", i); a.Name != want || a.OverLimit != (i == 100) {
			t.Errorf("alert %d: %s over_limit %v, want %s and over_limit only on the 101st", i, a.Name, a.OverLimit, want)
		}
	}
	if one := alertsList(t, srv, "?name=a100"); len(one.Alerts) != 1 || !one.Alerts[0].OverLimit {
		t.Fatalf("?name=a100: %+v", one.Alerts)
	}
}

func TestAlertsWhereError(t *testing.T) {
	srv := servertest.Start(t, alertsNoJob)
	alertsPut(t, srv, "bad-filter", `{"measure":"errors","where":"nope:1","window":"5m","condition":{"op":">","value":1}}`)
	alertsPut(t, srv, "no-filter", `{"measure":"errors","window":"5m","condition":{"op":">","value":1}}`)
	got := alertsList(t, srv, "")
	if len(got.Alerts) != 2 || got.Alerts[0].Name != "bad-filter" || got.Alerts[1].Name != "no-filter" {
		t.Fatalf("alerts %+v", got.Alerts)
	}
	if *got.Alerts[0].WhereError == "" || *got.Alerts[1].WhereError != "" {
		t.Fatalf("where_error %q and %q, want the parse error, then none", *got.Alerts[0].WhereError, *got.Alerts[1].WhereError)
	}
	// The status command shows it.
	out := srv.MustCLI(t, "alert", "status", "bad-filter")
	if !strings.Contains(out, "bad filter: "+*got.Alerts[0].WhereError) {
		t.Fatalf("alert status bad-filter:\n%s", out)
	}
}

// The where_error check reads the grain of the alert's measure: a span filter for a spans-grain measure, the trace
// filter for a traces-grain one.
func TestAlertsWhereErrorTraceMeasure(t *testing.T) {
	srv := servertest.Start(t, alertsNoJob)
	alertsPut(t, srv, "a-refund", `{"measure":"tool_error_rate","where":"tool:refund","window":"5m","condition":{"op":">","value":0.5}}`)
	alertsPut(t, srv, "b-colour", `{"measure":"tool_error_rate","where":"colour:red","window":"5m","condition":{"op":">","value":0.5}}`)
	alertsPut(t, srv, "c-trace", `{"measure":"trace_cost_usd","by":"user","where":"tag:vip env:default","window":"1h","condition":{"op":">","value":1}}`)
	got := alertsList(t, srv, "")
	if len(got.Alerts) != 3 {
		t.Fatalf("alerts %+v", got.Alerts)
	}
	const keys = "unknown key colour; the keys are agent, env, environment, level, model, operation, service, session, " +
		"span_name, span_type, status, tool, trace_id, user, via_gateway"
	if a, b, c := *got.Alerts[0].WhereError, *got.Alerts[1].WhereError, *got.Alerts[2].WhereError; a != "" || b != keys || c != "" {
		t.Fatalf("where_error %q, %q and %q; want none, the span keys, none", a, b, c)
	}
}

func TestAlertCLI(t *testing.T) {
	srv := servertest.Start(t, alertsNoJob)
	alertsHook(t, srv)
	srv.MustCLI(t, "set", "alert", "support-errors", "--spec",
		`{"measure":"errors","window":"5m","condition":{"op":">","value":2},"notify":["hook"]}`, "--reason", "create")
	changes := func() []core.Change {
		t.Helper()
		var out struct {
			Changes []core.Change `json:"changes"`
		}
		listed := srv.MustCLI(t, "audit", "list", "--kind", "alert", "--name", "support-errors", "--json")
		if err := json.Unmarshal([]byte(listed), &out); err != nil {
			t.Fatalf("audit list --json: %v: %s", err, listed)
		}
		return out.Changes
	}

	before := time.Now()
	srv.MustCLI(t, "alert", "mute", "support-errors", "--for", "1h", "--reason", "test")
	obj, err := srv.Store.GetObject(context.Background(), srv.Project, core.KindAlert, "support-errors")
	if err != nil {
		t.Fatal(err)
	}
	var spec core.AlertSpec
	if err := json.Unmarshal(obj.Spec, &spec); err != nil {
		t.Fatal(err)
	}
	if spec.MutedUntil == nil || spec.MutedUntil.Before(before.Add(time.Hour-time.Second)) || spec.MutedUntil.After(time.Now().Add(time.Hour)) ||
		spec.MuteReason != "test" || spec.Measure != "errors" {
		t.Fatalf("spec after mute %s", obj.Spec)
	}
	var muted []core.Change
	for _, c := range changes() {
		if c.Reason == "test" {
			muted = append(muted, c)
		}
	}
	if len(muted) != 1 || muted[0].Version != 2 {
		t.Fatalf("changes with reason test: %+v, want the mute's one row", muted)
	}

	n := len(changes())
	for _, d := range []string{"31d", "soon", "30s"} {
		out, errOut, code := srv.CLI(t, "alert", "mute", "support-errors", "--for", d, "--reason", "test")
		if code != cli.ExitUsage || !strings.Contains(out+errOut, "--for takes a duration from 1m to 30d, like 1h or 7d") {
			t.Errorf("--for %s: exit %d\nstdout: %s\nstderr: %s", d, code, out, errOut)
		}
	}
	srv.MustCLI(t, "alert", "mute", "support-errors", "--for", "30d", "--reason", "longest")
	if got := len(changes()); got != n+1 {
		t.Fatalf("%d changes after the refused mutes and one of 30d, want %d", got, n+1)
	}

	keys := rolesKeys(t, srv)
	admin := srv.Env["BOBR_KEY"]
	srv.Env["BOBR_KEY"] = keys[core.RoleRead]
	out, errOut, code := srv.CLI(t, "alert", "mute", "support-errors", "--for", "1h", "--reason", "test")
	if code != cli.ExitAPI {
		t.Errorf("mute with a read key: exit %d, want 5\nstdout: %s\nstderr: %s", code, out, errOut)
	}
	for _, args := range [][]string{{"alert", "status", "--json"}, {"alert", "events", "support-errors", "--json"}} {
		if out, errOut, code := srv.CLI(t, args...); code != cli.ExitOK || !json.Valid([]byte(out)) {
			t.Errorf("bobr %s with a read key: exit %d\nstdout: %s\nstderr: %s", strings.Join(args, " "), code, out, errOut)
		}
	}
	srv.Env["BOBR_KEY"] = admin

	status := srv.MustCLI(t, "alert", "status")
	if !strings.Contains(status, "ALERT") || !strings.Contains(status, "support-errors") || !strings.Contains(status, "no data (muted)") {
		t.Fatalf("alert status:\n%s", status)
	}
}
