// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// keyBatchAnswer is the answer of POST /admin/v1/keys/revoke and /admin/v1/keys/update.
type keyBatchAnswer struct {
	ChangeSet *core.ChangeSet    `json:"change_set"`
	Keys      []core.APIKey      `json:"keys"`
	Changes   []core.Change      `json:"changes"`
	Warnings  []core.CheckResult `json:"warnings"`
}

func decodeKeyBatch(t *testing.T, body []byte) keyBatchAnswer {
	t.Helper()
	var v keyBatchAnswer
	if err := json.Unmarshal(body, &v); err != nil {
		t.Fatalf("not a key batch answer: %v: %s", err, body)
	}
	return v
}

func TestKeysRevokeMany(t *testing.T) {
	srv := servertest.Start(t)
	key1, row1 := rolesNewKey(t, srv, "bot-1", core.RoleChange)
	_, row2 := rolesNewKey(t, srv, "bot-2", core.RoleCall)
	body := `{"ids":["` + row1.ID + `","` + row2.ID + `"]}`

	resp, raw := srv.Do(t, "POST", "/admin/v1/keys/revoke?dry_run=true", body, core.HeaderReason, "rotate the bots")
	v := decodeKeyBatch(t, raw)
	// A dry run answers what the write would: the keys as they would be after it.
	if resp.StatusCode != http.StatusOK || v.ChangeSet == nil || v.ChangeSet.ID != 0 || v.ChangeSet.Title != "Revoke 2 keys" ||
		len(v.Changes) != 2 || v.Changes[0].ID != 0 || v.Keys[0].RevokedAt == nil {
		t.Fatalf("dry run: %d %s", resp.StatusCode, raw)
	}
	if resp, raw := srv.Do(t, "GET", "/admin/v1/status", "", rolesAs(key1)...); resp.StatusCode != http.StatusOK {
		t.Fatalf("bot-1 after the dry run: %d %s", resp.StatusCode, raw)
	}
	if n := len(rolesKeyChanges(t, srv, "bot-1")); n != 1 {
		t.Fatalf("the dry run wrote a change: bot-1 has %d", n)
	}

	resp, raw = srv.Do(t, "POST", "/admin/v1/keys/revoke", body, core.HeaderReason, "rotate the bots", core.HeaderOnBehalf, "OPS-2")
	v = decodeKeyBatch(t, raw)
	if resp.StatusCode != http.StatusOK || v.ChangeSet == nil || v.ChangeSet.ID == 0 || v.ChangeSet.Title != "Revoke 2 keys" ||
		v.ChangeSet.Note != "rotate the bots" || len(v.Keys) != 2 || v.Keys[0].ID != row1.ID || v.Keys[0].RevokedAt == nil ||
		v.Keys[1].RevokedAt == nil || len(v.Changes) != 2 || strings.Contains(string(raw), `"warnings"`) {
		t.Fatalf("revoke: %d %s", resp.StatusCode, raw)
	}
	chs := rolesKeyChanges(t, srv, "bot-1")
	var before any
	if len(chs) > 0 {
		_ = json.Unmarshal(chs[0].Before, &before)
	}
	if len(chs) != 2 || len(chs[0].After) != 0 || !sameJSON(t, before, `{"name":"bot-1","role":"change"}`) ||
		chs[0].ChangeSet == nil || *chs[0].ChangeSet != v.ChangeSet.ID || chs[0].OnBehalfOf != "OPS-2" || chs[0].Reason != "rotate the bots" {
		t.Fatalf("bot-1's change rows: %+v", chs)
	}
	resp, raw = srv.Do(t, "GET", "/admin/v1/status", "", rolesAs(key1)...)
	wantError(t, resp, raw, http.StatusUnauthorized, "unauthorized", "invalid API key")

	// Again: both keys are answered as they are, with no change and no set.
	resp, raw = srv.Do(t, "POST", "/admin/v1/keys/revoke", body, core.HeaderReason, "again")
	v = decodeKeyBatch(t, raw)
	if resp.StatusCode != http.StatusOK || v.ChangeSet != nil || len(v.Changes) != 0 || v.Keys[1].RevokedAt == nil ||
		!strings.Contains(string(raw), `"change_set":null`) {
		t.Fatalf("revoke again: %d %s", resp.StatusCode, raw)
	}

	// One key: one change, no set.
	_, row3 := rolesNewKey(t, srv, "bot-3", core.RoleRead)
	resp, raw = srv.Do(t, "POST", "/admin/v1/keys/revoke", `{"ids":["`+row3.ID+`","`+row1.ID+`"]}`, core.HeaderReason, "one more")
	v = decodeKeyBatch(t, raw)
	if resp.StatusCode != http.StatusOK || v.ChangeSet != nil || len(v.Changes) != 1 || v.Changes[0].Name != "bot-3" ||
		v.Changes[0].ChangeSet != nil || v.Keys[0].Name != "bot-3" || v.Keys[1].Name != "bot-1" {
		t.Fatalf("revoke one: %d %s", resp.StatusCode, raw)
	}

	resp, raw = srv.Do(t, "POST", "/admin/v1/keys/revoke", `{"ids":["`+rolesKeyID(t, srv, "admin")+`"]}`, core.HeaderReason, "x")
	wantError(t, resp, raw, http.StatusConflict, "conflict", "this would leave the project with no admin key")
	resp, raw = srv.Do(t, "POST", "/admin/v1/keys/revoke", `{"ids":["nope"]}`, core.HeaderReason, "x")
	wantError(t, resp, raw, http.StatusNotFound, "not_found", "key nope does not exist")
	resp, raw = srv.Do(t, "POST", "/admin/v1/keys/revoke", `{"ids":[]}`, core.HeaderReason, "x")
	wantError(t, resp, raw, http.StatusBadRequest, "invalid", "ids must name 1 to 1000 keys")
	resp, raw = srv.Do(t, "POST", "/admin/v1/keys/revoke", `{"ids":["`+row1.ID+`","`+row1.ID+`"]}`, core.HeaderReason, "x")
	wantError(t, resp, raw, http.StatusBadRequest, "invalid", "key "+row1.ID+" is named twice")
	resp, raw = srv.Do(t, "POST", "/admin/v1/keys/revoke", `{"ids":["`+row1.ID+`"],"role":"read"}`, core.HeaderReason, "x")
	wantError(t, resp, raw, http.StatusBadRequest, "invalid", "")
	resp, raw = srv.Do(t, "POST", "/admin/v1/keys/revoke", body, core.HeaderReason, longNote)
	wantError(t, resp, raw, http.StatusBadRequest, "invalid", tooLongNote)
}

func TestKeysUpdateRoles(t *testing.T) {
	srv := servertest.Start(t)
	key1, row1 := rolesNewKey(t, srv, "bot-1", core.RoleChange)
	_, row2 := rolesNewKey(t, srv, "bot-2", core.RoleChange)
	body := `{"ids":["` + row1.ID + `","` + row2.ID + `"],"role":"read"}`

	resp, raw := srv.Do(t, "POST", "/admin/v1/keys/update?dry_run=true", body, core.HeaderReason, "read only from now")
	v := decodeKeyBatch(t, raw)
	if resp.StatusCode != http.StatusOK || v.ChangeSet == nil || v.ChangeSet.ID != 0 || len(v.Changes) != 2 || v.Keys[0].Role != core.RoleRead {
		t.Fatalf("dry run: %d %s", resp.StatusCode, raw)
	}
	if n := len(rolesKeyChanges(t, srv, "bot-1")); n != 1 {
		t.Fatalf("the dry run wrote a change: bot-1 has %d", n)
	}

	resp, raw = srv.Do(t, "POST", "/admin/v1/keys/update", body, core.HeaderReason, "read only from now")
	v = decodeKeyBatch(t, raw)
	if resp.StatusCode != http.StatusOK || v.ChangeSet == nil || v.ChangeSet.Title != "Set the role of 2 keys to read" ||
		len(v.Keys) != 2 || v.Keys[1].Role != core.RoleRead || len(v.Changes) != 2 ||
		string(v.Changes[0].Before) != `{"name":"bot-1","role":"change"}` || string(v.Changes[0].After) != `{"name":"bot-1","role":"read"}` {
		t.Fatalf("set role: %d %s", resp.StatusCode, raw)
	}
	// bot-1 reads still, and no longer writes.
	if resp, raw := srv.Do(t, "GET", "/admin/v1/objects/operation", "", rolesAs(key1)...); resp.StatusCode != http.StatusOK {
		t.Fatalf("read as bot-1: %d %s", resp.StatusCode, raw)
	}
	resp, raw = srv.Do(t, "PUT", "/admin/v1/objects/group/support", `{"spec":{}}`, rolesAs(key1, core.HeaderReason, "x")...)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("write as a read key: %d %s", resp.StatusCode, raw)
	}
	// Already read: unchanged.
	resp, raw = srv.Do(t, "POST", "/admin/v1/keys/update", body, core.HeaderReason, "again")
	if v := decodeKeyBatch(t, raw); resp.StatusCode != http.StatusOK || v.ChangeSet != nil || len(v.Changes) != 0 {
		t.Fatalf("same role: %d %s", resp.StatusCode, raw)
	}

	// A change key may not call the route.
	keyC, _ := rolesNewKey(t, srv, "bot-3", core.RoleChange)
	resp, raw = srv.Do(t, "POST", "/admin/v1/keys/update", body, rolesAs(keyC, core.HeaderReason, "x")...)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("a change key: %d %s", resp.StatusCode, raw)
	}
	resp, raw = srv.Do(t, "POST", "/admin/v1/keys/revoke", `{"ids":["`+row1.ID+`"]}`, rolesAs(keyC, core.HeaderReason, "x")...)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("a change key revoking: %d %s", resp.StatusCode, raw)
	}

	resp, raw = srv.Do(t, "POST", "/admin/v1/keys/update", `{"ids":["`+row1.ID+`"],"role":"owner"}`, core.HeaderReason, "x")
	wantError(t, resp, raw, http.StatusBadRequest, "invalid", `role must be call, read, change or admin, not "owner"`)
	resp, raw = srv.Do(t, "POST", "/admin/v1/keys/update", `{"ids":["`+row1.ID+`"]}`, core.HeaderReason, "x")
	wantError(t, resp, raw, http.StatusBadRequest, "invalid", `role must be call, read, change or admin, not ""`)
	resp, raw = srv.Do(t, "POST", "/admin/v1/keys/update", `{"ids":["`+rolesKeyID(t, srv, "admin")+`"],"role":"change"}`, core.HeaderReason, "x")
	wantError(t, resp, raw, http.StatusConflict, "conflict", "this would leave the project with no admin key")

	// A key bound to a tenant takes only call or change.
	resp, raw = srv.Do(t, "POST", "/admin/v1/keys", `{"name":"ci-bot","role":"call","tenant":"t1"}`, core.HeaderReason, "test")
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create ci-bot: %d %s", resp.StatusCode, raw)
	}
	ciBot := rolesKeyID(t, srv, "ci-bot")
	resp, raw = srv.Do(t, "POST", "/admin/v1/keys/update", `{"ids":["`+ciBot+`"],"role":"admin"}`, core.HeaderReason, "x")
	wantError(t, resp, raw, http.StatusBadRequest, "invalid", "key ci-bot: tenant and grants are allowed only on call and change keys")

	// A revoked key keeps its role; the batch writes nothing.
	if resp, raw := srv.Do(t, "DELETE", "/admin/v1/keys/"+ciBot, "", core.HeaderReason, "x"); resp.StatusCode != http.StatusOK {
		t.Fatalf("revoke ci-bot: %d %s", resp.StatusCode, raw)
	}
	resp, raw = srv.Do(t, "POST", "/admin/v1/keys/update", `{"ids":["`+row1.ID+`","`+ciBot+`"],"role":"change"}`, core.HeaderReason, "x")
	wantError(t, resp, raw, http.StatusBadRequest, "invalid", "key ci-bot is revoked; a revoked key keeps its role")
	if chs := rolesKeyChanges(t, srv, "bot-1"); len(chs) != 2 {
		t.Fatalf("a refused batch wrote a change: bot-1 has %d", len(chs))
	}
}
