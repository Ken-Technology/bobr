// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// zdrChatRow is a native chat row that carries privacy zdr.
func zdrChatRow(id string) string {
	return `{"custom_id":"` + id + `","privacy":{"zdr":true},"request":{"messages":[{"role":"user","content":[{"type":"text","text":"hi"}]}]}}`
}

func plainChatRow(id string) string {
	return `{"custom_id":"` + id + `","request":{"messages":[{"role":"user","content":[{"type":"text","text":"hi"}]}]}}`
}

// zdrChatLine is an OpenAI batch line that carries privacy zdr.
func zdrChatLine(id string) string {
	return strings.Replace(chatLine(id), `"method"`, `"privacy":{"zdr":true},"method"`, 1)
}

func execSQL(t *testing.T, srv *servertest.Server, query string) {
	t.Helper()
	if _, err := srv.Store.Pool().Exec(context.Background(), query); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}

// errorOf answers the code and message of an error answer, failing unless status is want.
func errorOf(t *testing.T, what string, status int, body []byte, want int) (string, string) {
	t.Helper()
	var e struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if status != want || json.Unmarshal(body, &e) != nil {
		t.Fatalf("%s: %d %s, want %d", what, status, body, want)
	}
	return e.Error.Code, e.Error.Message
}

// A native row's privacy that is null or holds a null field is refused on a create, an add and a plan, as an OpenAI
// line's is: a row that fills privacy from a template and leaves it unset never runs as a row with no requirement.
func TestBatchRowPrivacyNullRefused(t *testing.T) {
	srv, _ := filesServer(t)
	const want = "the body is not the JSON this route takes: privacy must be an object of zdr, no_training and regions, as a call's privacy"
	resp, body := srv.Do(t, "POST", "/v1/batch/jobs", `{"spec":{"operation":"support.reply"},"rows":[`+plainChatRow("a")+"]}")
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create: %d %s", resp.StatusCode, body)
	}
	var job struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(body, &job); err != nil {
		t.Fatal(err)
	}
	for _, privacy := range []string{`null`, `{"zdr":null}`, `{"zdr":true,"regions":null}`} {
		row := strings.Replace(zdrChatRow("b"), `{"zdr":true}`, privacy, 1)
		for path, body := range map[string]string{
			"/v1/batch/jobs":                     `{"spec":{"operation":"support.reply"},"rows":[` + row + "]}",
			"/v1/batch/plan":                     `{"spec":{"operation":"support.reply"},"rows":[` + row + "]}",
			"/v1/batch/jobs/" + job.ID + "/rows": `{"rows":[` + row + "]}",
		} {
			resp, out := srv.Do(t, "POST", path, body)
			if code, msg := errorOf(t, path+" "+privacy, resp.StatusCode, out, http.StatusBadRequest); code != "invalid" || msg != want {
				t.Errorf("%s with privacy %s: %s %q", path, privacy, code, msg)
			}
		}
	}
	var stored int
	if err := srv.Store.Pool().QueryRow(context.Background(), `SELECT count(*) FROM batch_rows`).Scan(&stored); err != nil || stored != 1 {
		t.Fatalf("%d rows stored, want the create's one: %v", stored, err)
	}
}

// While a process of v0.2.5 or older heartbeats on the database, rows that carry privacy are refused on a create,
// an add and a file upload: that process plans and runs rows without reading their privacy, so on sync it could call
// a vendor that does not meet it. Rows without privacy still go in, and once the old process is gone, so do rows
// with it. A security rule: a rolling upgrade never runs a ZDR row as a row with no requirement.
func TestBatchRowPrivacyRefusedWhileAnOldProcessRuns(t *testing.T) {
	srv, _ := filesServer(t)
	execSQL(t, srv, `INSERT INTO budget_nodes (id, version) VALUES ('old-node', '0.2.5')`)
	const spec = `{"spec":{"operation":"support.reply"},"rows":[`
	wantRefused := func(what string, status int, body []byte) {
		t.Helper()
		code, msg := errorOf(t, what, status, body, http.StatusConflict)
		if code != "conflict" || !strings.Contains(msg, "bobr 0.2.5 process still runs") ||
			!strings.Contains(msg, "retry once every process is upgraded") {
			t.Errorf("%s: %s %q", what, code, msg)
		}
	}

	resp, body := srv.Do(t, "POST", "/v1/batch/jobs", spec+plainChatRow("a")+","+zdrChatRow("b")+"]}")
	wantRefused("create", resp.StatusCode, body)

	resp, body = srv.Do(t, "POST", "/v1/batch/jobs", spec+plainChatRow("a")+"]}")
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("a create with no privacy: %d %s", resp.StatusCode, body)
	}
	var job struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(body, &job); err != nil {
		t.Fatal(err)
	}
	resp, body = srv.Do(t, "POST", "/v1/batch/jobs/"+job.ID+"/rows", `{"rows":[`+zdrChatRow("b")+"]}")
	wantRefused("add", resp.StatusCode, body)

	resp, body = upload(t, srv, "", "support.reply", purposePart("batch"), filePart(jsonl(chatLine("a"), zdrChatLine("b"))))
	wantRefused("upload", resp.StatusCode, body)

	var stored int
	if err := srv.Store.Pool().QueryRow(context.Background(), `SELECT count(*) FROM batch_rows WHERE privacy <> ''`).Scan(&stored); err != nil || stored != 0 {
		t.Fatalf("%d rows with privacy stored, %v", stored, err)
	}

	// A process silent for longer than the heartbeat window is not live.
	execSQL(t, srv, `UPDATE budget_nodes SET last_seen = now() - interval '1 minute' WHERE id = 'old-node'`)
	if resp, body = srv.Do(t, "POST", "/v1/batch/jobs/"+job.ID+"/rows", `{"rows":[`+zdrChatRow("b")+"]}"); resp.StatusCode != http.StatusOK {
		t.Fatalf("an add once the old process is gone: %d %s", resp.StatusCode, body)
	}
	uploadOK(t, srv, "", "support.reply", jsonl(zdrChatLine("c")))

	// A version that names no release, as a build from a checkout reports, is not counted as old.
	execSQL(t, srv, `INSERT INTO budget_nodes (id, version) VALUES ('dev-node', 'dev')`)
	if resp, body = srv.Do(t, "POST", "/v1/batch/jobs", spec+zdrChatRow("a")+"]}"); resp.StatusCode != http.StatusCreated {
		t.Fatalf("a create beside a dev process: %d %s", resp.StatusCode, body)
	}
}
