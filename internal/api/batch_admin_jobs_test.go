// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// adminJobsServer is a server with the acceptance slice and one draft job of support.reply with one row,
// created by the call key app-a. It answers the server, the creator's Authorization value and the job id.
func adminJobsServer(t *testing.T) (*servertest.Server, string, string) {
	t.Helper()
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	creator := "Bearer " + tenancyKey(t, srv, "app-a", core.RoleCall)
	body := `{"spec":{"operation":"support.reply"},"rows":[` +
		`{"custom_id":"r1","request":{"messages":[{"role":"user","content":[{"type":"text","text":"hello"}]}]}}]}`
	resp, b := srv.Do(t, http.MethodPost, "/v1/batch/jobs", body, "Authorization", creator)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create job: %d %s", resp.StatusCode, b)
	}
	var job core.BatchJob
	if err := json.Unmarshal(b, &job); err != nil || job.ID == "" {
		t.Fatalf("create job: %v: %s", err, b)
	}
	return srv, creator, job.ID
}

// A read key lists and reads another key's job on the admin routes, which the web app reads with its session,
// and both answer the same JSON the /v1 routes answer the job's creator.
func TestAdminJobReadsForReadKeys(t *testing.T) {
	srv, creator, id := adminJobsServer(t)
	reader := "Bearer " + tenancyKey(t, srv, "reader", core.RoleRead)
	for _, path := range []string{"/batch/jobs", "/batch/jobs/" + id} {
		resp, own := srv.Do(t, http.MethodGet, "/v1"+path, "", "Authorization", creator)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /v1%s as the creator: %d %s", path, resp.StatusCode, own)
		}
		resp, admin := srv.Do(t, http.MethodGet, "/admin/v1"+path, "", "Authorization", reader)
		if resp.StatusCode != http.StatusOK || !bytes.Equal(own, admin) {
			t.Errorf("GET /admin/v1%s as a read key: %d %s\nwant 200 and what /v1%s answers the creator: %s",
				path, resp.StatusCode, admin, path, own)
		}
		if !bytes.Contains(admin, []byte(`"id":"`+id+`"`)) || !bytes.Contains(admin, []byte(`"created_by":"app-a"`)) {
			t.Errorf("GET /admin/v1%s as a read key does not hold the job: %s", path, admin)
		}
	}
}

// A call key gets 403 on both admin job reads: role read is the floor, so a call key never lists every job
// of the project through the admin path, even one it created itself.
func TestAdminJobReadsRefuseCallKeys(t *testing.T) {
	srv, creator, id := adminJobsServer(t)
	for _, path := range []string{"/admin/v1/batch/jobs", "/admin/v1/batch/jobs/" + id} {
		resp, body := srv.Do(t, http.MethodGet, path, "", "Authorization", creator)
		wantError(t, resp, body, http.StatusForbidden, "forbidden", "")
	}
}
