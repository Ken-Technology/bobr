// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
	"github.com/Ken-Technology/bobr/internal/skillset"
)

// skillsServer starts bobr with version v-skills and returns it with a read key.
func skillsServer(t *testing.T) (*servertest.Server, string) {
	t.Helper()
	srv := servertest.Start(t, func(p *api.Parts) { p.Version = "v-skills" })
	return srv, rolesKeys(t, srv)[core.RoleRead]
}

func TestListSkills(t *testing.T) {
	srv, read := skillsServer(t)
	resp, body := srv.Do(t, "GET", "/admin/v1/skills", "", "Authorization", "Bearer "+read)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /admin/v1/skills: %d %s", resp.StatusCode, body)
	}
	var list struct {
		Skills []skillset.Summary `json:"skills"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	for _, s := range list.Skills {
		if s.Name == "bobr" {
			if s.Version != "v-skills" || s.Description == "" || len(s.SHA256) != 64 {
				t.Fatalf("bobr = %+v, want version v-skills, a description and a sha256", s)
			}
			return
		}
	}
	t.Fatalf("no bobr skill in %s", body)
}

func TestGetSkill(t *testing.T) {
	srv, read := skillsServer(t)
	get := func(path string) (*http.Response, []byte) {
		return srv.Do(t, "GET", path, "", "Authorization", "Bearer "+read)
	}
	resp, body := get("/admin/v1/skills/bobr")
	var s skillset.Skill
	if resp.StatusCode != http.StatusOK || json.Unmarshal(body, &s) != nil {
		t.Fatalf("GET bobr: %d %s", resp.StatusCode, body)
	}
	if s.Name != "bobr" || s.Version != "v-skills" || len(s.Files) == 0 || s.Files[0].Path != "SKILL.md" || s.Files[0].Content == "" {
		t.Fatalf("GET bobr: %+v", s.Summary)
	}
	sha := s.SHA256

	resp, body = get("/admin/v1/skills/bobr?file=SKILL.md")
	s = skillset.Skill{}
	if resp.StatusCode != http.StatusOK || json.Unmarshal(body, &s) != nil || len(s.Files) != 1 || s.Files[0].Path != "SKILL.md" || s.SHA256 != sha {
		t.Fatalf("GET bobr?file=SKILL.md: %d %s", resp.StatusCode, body)
	}

	resp, body = get("/admin/v1/skills/bobr-nope")
	wantError(t, resp, body, http.StatusNotFound, "not_found", `no skill "bobr-nope"`)
	resp, body = get("/admin/v1/skills/bobr?file=nope.md")
	wantError(t, resp, body, http.StatusNotFound, "not_found", `skill "bobr" has no file "nope.md"`)
}
