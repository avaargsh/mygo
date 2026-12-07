package model

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
)

func TestDiscoverModelsExplicitGET(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != http.MethodGet || r.URL.EscapedPath() != "/tenant%20a/v1/models" || r.Header.Get("Authorization") != "Bearer fixture-key" || r.Header.Get("Accept") != "application/json" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.EscapedPath())
		}
		fmt.Fprint(w, `{"object":"list","data":[{"id":"qwen","object":"model"},{"id":"other"}]}`)
	}))
	defer server.Close()
	c, err := NewClient(server.URL+"/tenant%20a/v1/chat/completions", "qwen")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if calls.Load() != 0 {
		t.Fatal("client construction sent a request")
	}
	got, err := c.DiscoverModels(context.Background(), "fixture-key")
	if err != nil || !got.ConfiguredModelAvailable || !reflect.DeepEqual(got.IDs, []string{"qwen", "other"}) || calls.Load() != 1 {
		t.Fatalf("unexpected discovery result: %+v, %v, calls=%d", got, err, calls.Load())
	}
}

func TestDiscoverModelsCatalogValidation(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		valid      bool
	}{
		{"empty", `{"object":"list","data":[]}`, true},
		{"configured model absent", `{"object":"list","data":[{"id":"other"}]}`, true},
		{"missing data", `{"object":"list"}`, false},
		{"null data", `{"object":"list","data":null}`, false},
		{"wrong object", `{"object":"error","data":[]}`, false},
		{"blank ID", `{"object":"list","data":[{"id":" "}]}`, false},
		{"duplicate", `{"object":"list","data":[{"id":"qwen"},{"id":"qwen"}]}`, false},
		{"trailing", `{"object":"list","data":[]} {}`, false},
		{"oversized", strings.Repeat(" ", maxResponseBytes+1), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, tc.body) }))
			defer server.Close()
			c, err := NewClient(server.URL+"/v1/chat/completions", "qwen")
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			got, err := c.DiscoverModels(context.Background(), "")
			if (err == nil) != tc.valid || got.ConfiguredModelAvailable {
				t.Fatalf("unexpected result: %+v, %v", got, err)
			}
			if !tc.valid && len(got.IDs) != 0 {
				t.Fatal("partial invalid catalog published")
			}
		})
	}
}

func TestDiscoverModelsErrorsDoNotRetryOrFollowRedirects(t *testing.T) {
	var calls, redirected atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { redirected.Add(1) }))
	defer target.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.Header().Set("Location", target.URL)
		w.WriteHeader(http.StatusTemporaryRedirect)
		fmt.Fprint(w, "fixture-secret")
	}))
	defer server.Close()
	c, err := NewClient(server.URL+"/v1/chat/completions", "qwen")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.DiscoverModels(ctx, ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation lost: %v", err)
	}
	if _, err := c.DiscoverModels(context.Background(), "bad key"); err == nil {
		t.Fatal("invalid credential accepted")
	}
	if _, err := c.DiscoverModels(context.Background(), "fixture-secret"); err == nil || strings.Contains(err.Error(), "fixture-secret") {
		t.Fatalf("unsafe error: %v", err)
	}
	if calls.Load() != 1 || redirected.Load() != 0 {
		t.Fatalf("unexpected requests: %d/%d", calls.Load(), redirected.Load())
	}
}
