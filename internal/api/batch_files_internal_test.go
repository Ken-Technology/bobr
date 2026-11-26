// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// stubFiles is a Files part for the handler tests: FileContent runs content, and UploadFile reads its body to the
// end. No other method is called.
type stubFiles struct {
	core.BatchFiles
	content func(w io.Writer) error
}

func (s stubFiles) FileContent(_ context.Context, _ core.Principal, _ string, w io.Writer) error {
	return s.content(w)
}

func (stubFiles) UploadFile(_ context.Context, _ core.Principal, in core.FileUpload) (*core.BatchFile, error) {
	if _, err := io.Copy(io.Discard, in.Body); err != nil {
		return nil, err
	}
	return &core.BatchFile{ID: "file-1", Object: "file", Filename: in.Filename, Purpose: "batch"}, nil
}

// stubFilesServer serves the upload and content routes through wrap, with no key check, on files.
func stubFilesServer(t *testing.T, files core.BatchFiles) *httptest.Server {
	t.Helper()
	a := New(Parts{Log: slog.New(slog.DiscardHandler), Clock: fixedClock{}, Ledger: &rows{}, Batch: BatchParts{Files: files}})
	mux := http.NewServeMux()
	for _, rt := range []Route{
		{Pattern: "POST /v1/files", Role: RoleNone, Format: FormatOpenAI, Handler: a.uploadFile},
		{Pattern: "GET /v1/files/{id}/content", Role: RoleNone, Format: FormatOpenAI, Handler: a.getFileContent},
	} {
		mux.Handle(rt.Pattern, a.wrap(rt))
	}
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

// A file's content that fails after its first bytes went out cuts the connection: the client sees a broken transfer,
// never a short file that looks whole.
func TestFileContentFailingMidwayBreaksTheTransfer(t *testing.T) {
	line := strings.Repeat("x", 99) + "\n"
	srv := stubFilesServer(t, stubFiles{content: func(w io.Writer) error {
		for range 1000 { // 100 KB: past net/http's buffers, so the 200 and the first lines are on the wire
			if _, err := io.WriteString(w, line); err != nil {
				return err
			}
		}
		return errors.New("a row's sealed result does not open")
	}})
	resp, err := http.Get(srv.URL + "/v1/files/file-out-1/content")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	got, err := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || err == nil {
		t.Fatalf("content that fails midway: %d, %d bytes, read error %v; want 200 and a broken transfer", resp.StatusCode, len(got), err)
	}
}

// An upload that stops sending is cut off with 400 once the read deadline passes; one that keeps sending is not,
// however long it takes in all.
func TestUploadIdleDeadline(t *testing.T) {
	old := bodyTimeout
	t.Cleanup(func() { bodyTimeout = old }) // a cleanup, so it runs after the server has stopped
	bodyTimeout = 600 * time.Millisecond
	srv := stubFilesServer(t, stubFiles{})
	head := "--b\r\nContent-Disposition: form-data; name=\"purpose\"\r\n\r\nbatch\r\n" +
		"--b\r\nContent-Disposition: form-data; name=\"file\"; filename=\"rows.jsonl\"\r\n\r\n"
	tail := "\r\n--b--\r\n"
	// post opens a connection, sends an upload's headers for a body of length bytes, then the pieces gap apart.
	post := func(length int, gap time.Duration, pieces ...string) (int, string) {
		t.Helper()
		conn, err := net.Dial("tcp", srv.Listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		_, err = fmt.Fprintf(conn, "POST /v1/files HTTP/1.1\r\nHost: bobr\r\n%s: support.reply\r\n"+
			"Content-Type: multipart/form-data; boundary=b\r\nContent-Length: %d\r\n\r\n", core.HeaderOperation, length)
		for i, p := range pieces {
			if i > 0 {
				time.Sleep(gap)
			}
			if err == nil {
				_, err = io.WriteString(conn, p)
			}
		}
		if err != nil {
			t.Fatal(err)
		}
		_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
		resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
		if err != nil {
			t.Fatalf("no answer: %v", err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(body)
	}

	start := head + `{"custom_id":"req-1"`
	status, body := post(len(start)+1000, 0, start)
	if status != http.StatusBadRequest || !strings.Contains(body, "the upload stalled: no bytes arrived for 60 seconds") {
		t.Fatalf("an upload that stops sending: %d %s", status, body)
	}

	pieces := []string{head}
	for i := range 8 {
		pieces = append(pieces, fmt.Sprintf("line %d\n", i))
	}
	pieces = append(pieces, tail)
	length := 0
	for _, p := range pieces {
		length += len(p)
	}
	// 9 gaps of 150 ms: twice the deadline in all, a quarter of it each.
	if status, body := post(length, 150*time.Millisecond, pieces...); status != http.StatusOK {
		t.Fatalf("an upload that keeps sending past the deadline: %d %s", status, body)
	}
}
