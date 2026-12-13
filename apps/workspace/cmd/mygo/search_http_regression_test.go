package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func awaitSearchHTTPRegressionSignal(t *testing.T, ch <-chan struct{}, desc string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(3 * time.Second):
		t.Fatalf("timeout: %s", desc)
	}
}

func TestSearchHTTPDrainAndRestart(t *testing.T) {
	received, canceled := make(chan struct{}), make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Query struct{ Match map[string]string }
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode: %v", err)
			w.WriteHeader(400)
			return
		}
		if r.Method != "POST" || r.URL.Path != "/notes/_search" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(400)
			return
		}
		switch body.Query.Match["body"] {
		case "first":
			close(received)
			<-r.Context().Done()
			close(canceled)
		case "second":
			fmt.Fprint(w, `{"hits":{"hits":[{"_index":"notes","_source":{"path":"guide.md","line":7},"fields":{"_passage":[{"text":"replacement","start_offset":0}]}}]}}`)
		default:
			t.Error("unexpected query")
			w.WriteHeader(400)
		}
	}))
	defer srv.Close()
	f := &searchSession{endpoint: srv.URL, index: "notes", query: "first"}
	defer f.stop()
	wake := make(chan struct{}, 2)
	redraw := func() { wake <- struct{}{} }
	f.start(redraw)
	awaitSearchHTTPRegressionSignal(t, received, "first HTTP request")
	f.stop()
	if f.pending != nil || f.result != nil {
		t.Fatal("cancellation did not clear visible state")
	}
	awaitSearchHTTPRegressionSignal(t, canceled, "server request cancellation")
	awaitSearchHTTPRegressionSignal(t, wake, "worker cleanup redraw")
	f.collect()
	if f.pending != nil || f.result != nil {
		t.Fatal("stale result or drain remains")
	}
	f.query = "second"
	f.start(redraw)
	awaitSearchHTTPRegressionSignal(t, wake, "replacement completion")
	f.collect()
	if f.result == nil || f.result.err != nil || len(f.result.hits) != 1 || f.result.hits[0].Text != "replacement" || f.result.hits[0].Line != 7 {
		t.Fatalf("replacement result invalid: %+v", f.result)
	}
}
