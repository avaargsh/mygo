package model

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDiscoverModelsRejectsErrorEnvelope(t *testing.T) {
	for _, tc := range []struct {
		name, extra string
		valid       bool
	}{
		{"omitted", "", true},
		{"null", `,"error":null`, true},
		{"error object", `,"error":{"message":"private-detail"}`, false},
		{"error string", `,"error":"private-detail"`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"qwen"}]` + tc.extra + `}`))
			}))
			defer server.Close()
			c, err := NewClient(server.URL+"/v1/chat/completions", "qwen")
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			got, err := c.DiscoverModels(context.Background(), "")
			if tc.valid {
				if err != nil || len(got.IDs) != 1 || got.IDs[0] != "qwen" || !got.ConfiguredModelAvailable {
					t.Fatalf("valid catalog rejected: %+v, %v", got, err)
				}
				return
			}
			if err == nil || got.IDs != nil || got.ConfiguredModelAvailable {
				t.Fatalf("invalid catalog accepted: %+v, %v", got, err)
			}
			if strings.Contains(err.Error(), "private-detail") {
				t.Fatal("remote detail leaked")
			}
		})
	}
}
