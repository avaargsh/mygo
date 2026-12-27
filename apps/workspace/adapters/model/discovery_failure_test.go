package model

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestDiscoveryProviderFailureContract(t *testing.T) {
	for _, tc := range []struct {
		name      string
		status    int
		body      string
		truncated bool
		want      ProviderFailure
	}{
		{"redirect", 307, "private-body", false, ProviderFailure{FailureRedirect, 307}},
		{"bad request", 400, "private-body", false, ProviderFailure{FailureRequest, 400}},
		{"authentication", 401, "private-body", false, ProviderFailure{FailureAuth, 401}},
		{"permission", 403, "private-body", false, ProviderFailure{FailurePermission, 403}},
		{"not found", 404, "private-body", false, ProviderFailure{FailureNotFound, 404}},
		{"rate limit", 429, "private-body", false, ProviderFailure{FailureRateLimit, 429}},
		{"unavailable", 503, "private-body", false, ProviderFailure{FailureUnavailable, 503}},
		{"malformed catalog", 200, "private-body", false, ProviderFailure{Kind: FailureProtocol}},
		{"duplicate model", 200, `{"object":"list","data":[{"id":"qwen"},{"id":"qwen"}]}`, false, ProviderFailure{Kind: FailureProtocol}},
		{"truncated catalog", 200, "private-body", true, ProviderFailure{Kind: FailureTransport}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.Method != http.MethodGet || r.URL.Path != "/v1/models" {
					t.Error("unexpected catalog request")
				}
				if tc.truncated {
					w.Header().Set("Content-Length", fmt.Sprint(len(tc.body)+100))
				}
				w.Header().Set("Location", "/redirected")
				w.WriteHeader(tc.status)
				fmt.Fprint(w, tc.body)
			}))
			defer server.Close()
			c, err := NewClient(server.URL+"/v1/chat/completions", "qwen")
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			got, err := c.DiscoverModels(context.Background(), "fixture-key")
			if err == nil || ClassifyProviderFailure(err) != tc.want || strings.Contains(err.Error(), "private-body") || strings.Contains(err.Error(), "fixture-key") {
				t.Fatalf("unexpected failure: %v / %+v, want %+v", err, ClassifyProviderFailure(err), tc.want)
			}
			if got.IDs != nil || got.ConfiguredModelAvailable || calls.Load() != 1 {
				t.Fatal("invalid catalog published or request replayed")
			}
		})
	}
}
