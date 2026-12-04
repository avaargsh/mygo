package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestWorkspaceSearchErrorAndRecovery(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Query struct{ Match map[string]string }
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			w.WriteHeader(400)
			return
		}
		if r.URL.Path != "/notes/_search" || r.Method != "POST" {
			t.Error("wrong search scope")
			w.WriteHeader(400)
			return
		}
		switch body.Query.Match["body"] {
		case "failed":
			_, _ = w.Write([]byte(`{"error":{"reason":"private-detail"},"hits":{"hits":[{"_index":"notes","_source":{"path":"guide.md","line":7},"fields":{"_passage":{"start_offset":0,"text":"must-not-publish"}}}]}}`))
		case "empty":
			_, _ = w.Write([]byte(`{"error":null,"hits":{"hits":[]}}`))
		case "retry":
			_, _ = w.Write([]byte(`{"hits":{"hits":[{"_index":"notes","_source":{"path":"guide.md","line":7},"fields":{"_passage":{"start_offset":0,"text":"recovered"}}}]}}`))
		default:
			t.Error("wrong query")
			w.WriteHeader(400)
		}
	}))
	defer srv.Close()
	f := &searchSession{endpoint: srv.URL, index: "notes"}
	defer f.stop()
	wake := make(chan struct{}, 1)
	run := func(query string) *searchResult {
		t.Helper()
		f.query = query
		f.start(func() { wake <- struct{}{} })
		select {
		case <-wake:
		case <-time.After(3 * time.Second):
			t.Fatal("worker timeout")
		}
		f.collect()
		if f.result == nil || f.pending != nil || f.draining != nil || f.result.request.query != query {
			t.Fatal("worker did not settle current query")
		}
		return f.result
	}
	bad := run("failed")
	if bad.err == nil || bad.hits != nil {
		t.Fatalf("error response published as success: %+v", bad)
	}
	if strings.Contains(bad.err.Error(), "private-detail") {
		t.Fatal("remote detail leaked")
	}
	empty := run("empty")
	if empty.err != nil || empty.hits == nil || len(empty.hits) != 0 {
		t.Fatalf("valid empty query failed: %+v", empty)
	}
	ok := run("retry")
	if ok.err != nil || len(ok.hits) != 1 || ok.hits[0].Text != "recovered" || ok.hits[0].Line != 7 {
		t.Fatalf("retry failed: %+v", ok)
	}
}
