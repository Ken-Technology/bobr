// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The catalog's store methods are all on *PG, so the set stays complete as tasks fill them.
var _ core.CatalogStore = (*PG)(nil)

// catalogBuilt names the core.CatalogStore methods a task has built. They need a database, so
// TestCatalogStubsAnswerNotBuilt leaves them out; their own tests are in catalog_<part>_test.go.
var catalogBuilt = map[string]bool{
	// task 02, catalog in (catalog.go):
	"GetSourceState": true, "PutSourceState": true, "StartRun": true, "FinishRun": true, "ListRuns": true, "GetRun": true,
	"OldestProject": true, "ApplyBatch": true, "GetCatalogModel": true, "ListCatalogModels": true, "FamilyMembers": true,
	"OffersFor": true, "PutListings": true, "ListListings": true, "AddReview": true,
	"UsageSums": true, "ListNotices": true, "GetNotice": true, // catalog task 04: catalog_message.go
	"AddMove": true, "ListMoves": true, "UpdateMove": true, "AddNotice": true, "HasNotice": true, // catalog task 03: catalog_moves.go
	"ListReview": true, "ResolveReview": true, "CountOpenReview": true, // catalog task 07: catalog_review.go
	"UnavailableStreaks": true, "MarkGone": true, "ClearLedgerGone": true, // catalog task 21: catalog_gone.go
	"DriftSums":  true,                  // catalog task 23: catalog_drift.go
	"AddHistory": true, "History": true, // catalog task 14: catalog_history.go
	"CatalogCounts": true,                     // catalog task 13: catalog_status.go
	"InputTokenP99": true,                     // catalog task 16: catalog_capability.go
	"NextNotices":   true, "MarkNotice": true, // catalog task 19: catalog_notices.go
	"DueMeasures":   true, // catalog task 20: catalog_measure.go
	"SetOfferPrice": true, // price guard per price: catalog_price.go
}

// TestCatalogStubsAnswerNotBuilt calls each method of core.CatalogStore on a PG with no pool: every stub answers
// ErrNotBuilt, which is a not-found error, and touches no database.
func TestCatalogStubsAnswerNotBuilt(t *testing.T) {
	iface := reflect.TypeFor[core.CatalogStore]()
	if n := iface.NumMethod(); n != 38 {
		t.Fatalf("core.CatalogStore has %d methods, want 38", n)
	}
	st := reflect.ValueOf(&PG{})
	ctx := reflect.ValueOf(context.Background())
	for i := 0; i < iface.NumMethod(); i++ {
		m := iface.Method(i)
		if catalogBuilt[m.Name] {
			continue
		}
		t.Run(m.Name, func(t *testing.T) {
			fn := st.MethodByName(m.Name)
			args := make([]reflect.Value, fn.Type().NumIn())
			for j := range args {
				args[j] = reflect.Zero(fn.Type().In(j))
			}
			args[0] = ctx
			out := fn.Call(args)
			err, _ := out[len(out)-1].Interface().(error)
			if !errors.Is(err, ErrNotBuilt) || !errors.Is(err, core.ErrNotFound) {
				t.Fatalf("%s answered %v, want ErrNotBuilt", m.Name, err)
			}
			for j, v := range out[:len(out)-1] {
				if !v.IsZero() {
					t.Errorf("%s result %d is %v, want the zero value", m.Name, j, v)
				}
			}
		})
	}
}

func TestFamilyCurrentRule(t *testing.T) {
	fam := objKey{core.KindFamily, "swift"}
	objs := map[objKey]json.RawMessage{
		fam:                         json.RawMessage(`{"catalog_family":"acme/swift","current":"swift-9"}`),
		{core.KindModel, "swift-2"}: json.RawMessage(`{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x"}]}]}`),
	}
	got := familyCurrentRule(objs)
	want := []refProblem{{From: fam, To: objKey{core.KindModel, "swift-9"}, Text: "family swift names model swift-9, which does not exist"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("problems %+v, want %+v", got, want)
	}

	objs[objKey{core.KindModel, "swift-9"}] = json.RawMessage(`{}`) // exists, even though it does not decode
	if got := familyCurrentRule(objs); len(got) != 0 {
		t.Errorf("with model swift-9: problems %+v, want none", got)
	}

	bad := map[objKey]json.RawMessage{fam: json.RawMessage(`{"current":"swift-9","alias":"x"}`)}
	if got := familyCurrentRule(bad); len(got) != 0 {
		t.Errorf("a family that does not decode: problems %+v, want none", got)
	}
}

// catalogTestStore opens a store on a fresh migrated database with project demo, and closes it when the test ends.
func catalogTestStore(t *testing.T) *PG {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	conn := freshDatabase(ctx, t)
	raw := os.Getenv("BOBR_TEST_DATABASE_URL")
	if raw == "" {
		raw = defaultTestDatabaseURL
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + conn.Config().Database
	st, err := Open(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	admin := core.APIKey{ID: core.NewID(), Project: "demo", Name: "admin", Role: core.RoleAdmin, Prefix: "bobr_demo"}
	if _, err := st.CreateProject(ctx, "demo", admin, "hash-demo", false); err != nil {
		t.Fatal(err)
	}
	return st
}

// catalogPut writes one object of project demo.
func catalogPut(t *testing.T, st *PG, kind core.Kind, name, spec string) error {
	t.Helper()
	_, _, err := st.Put(context.Background(), core.PutObject{Project: "demo", Kind: kind, Name: name, Spec: json.RawMessage(spec),
		Reason: "test", Actor: "admin", ActorKind: "key"})
	return err
}

const (
	catalogVendor = `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`
	catalogModel  = `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"m-1"}]}]}`
)

func TestLoadSnapshotFamiliesAndSources(t *testing.T) {
	st := catalogTestStore(t)
	for _, o := range []struct {
		kind       core.Kind
		name, spec string
	}{
		{core.KindVendor, "v1", catalogVendor},
		{core.KindModel, "m1", catalogModel},
		{core.KindFamily, "fam", `{"catalog_family":"acme/swift","current":"m1"}`},
		{core.KindFamily, "fam", `{"catalog_family":"acme/swift","current":"m1","follow":"latest"}`},
		{core.KindCatalogSource, "demo", `{"kind":"file","location":"demo.yaml"}`},
	} {
		if err := catalogPut(t, st, o.kind, o.name, o.spec); err != nil {
			t.Fatalf("put %s %s: %v", o.kind, o.name, err)
		}
	}
	snap, err := st.LoadSnapshot(context.Background(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	if f := snap.Families["fam"]; f.Current != "m1" || f.Follow != "latest" {
		t.Errorf("Families[fam] = %+v", f)
	}
	if v := snap.FamilyVersion["fam"]; v != 2 {
		t.Errorf("FamilyVersion[fam] = %d, want 2", v)
	}
	if s := snap.CatalogSources["demo"]; s.Kind != "file" || s.Location != "demo.yaml" {
		t.Errorf("CatalogSources[demo] = %+v", s)
	}
	if len(snap.Skipped) != 0 {
		t.Errorf("Skipped = %v", snap.Skipped)
	}
}

func TestFamilyRefsOnWrite(t *testing.T) {
	st := catalogTestStore(t)
	for _, o := range []struct {
		kind       core.Kind
		name, spec string
	}{{core.KindVendor, "v1", catalogVendor}, {core.KindModel, "m1", catalogModel}} {
		if err := catalogPut(t, st, o.kind, o.name, o.spec); err != nil {
			t.Fatal(err)
		}
	}

	err := catalogPut(t, st, core.KindFamily, "fam", `{"catalog_family":"acme/swift","current":"m9"}`)
	if !errors.Is(err, core.ErrInvalid) || !strings.Contains(err.Error(), "family fam names model m9, which does not exist") {
		t.Fatalf("a family naming a missing model: %v, want ErrInvalid naming it", err)
	}

	if err := catalogPut(t, st, core.KindFamily, "fam", `{"catalog_family":"acme/swift","current":"m1"}`); err != nil {
		t.Fatal(err)
	}
	_, _, err = st.Put(context.Background(), core.PutObject{Project: "demo", Kind: core.KindModel, Name: "m1", Delete: true,
		Reason: "test", Actor: "admin", ActorKind: "key"})
	if !errors.Is(err, core.ErrConflict) || !strings.Contains(err.Error(), "model m1 is still used by family fam") {
		t.Fatalf("deleting the model a family runs: %v, want ErrConflict naming the family", err)
	}
}
