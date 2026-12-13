package xerj

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSearchErrorEnvelope(t *testing.T) {
	for _, tc := range []struct {
		name, extra string
		valid       bool
	}{
		{"omitted", "", true},
		{"null", `,"error":null`, true},
		{"object", `,"error":{"reason":"private-detail"}`, false},
		{"string", `,"error":"private-detail"`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(`{"hits":{"hits":[]}` + tc.extra + `}`))
			}))
			defer s.Close()
			c, err := New(s.URL, "docs")
			if err != nil {
				t.Fatal(err)
			}
			defer c.CloseIdleConnections()
			hits, err := c.Search(context.Background(), "needle", 1)
			if tc.valid {
				if err != nil || hits == nil || len(hits) != 0 {
					t.Fatalf("valid empty response rejected: %v, %v", hits, err)
				}
				return
			}
			if err == nil || hits != nil {
				t.Fatalf("error response reported as successful: %v, %v", hits, err)
			}
			if strings.Contains(err.Error(), "private-detail") {
				t.Fatal("remote error detail leaked")
			}
		})
	}
}
