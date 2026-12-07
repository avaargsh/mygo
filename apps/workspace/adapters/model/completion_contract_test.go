package model

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCompleteResponseContract(t *testing.T) {
	const message = `"message":{"role":"assistant","content":"answer"}`
	for _, tc := range []struct {
		name, response, reason string
	}{
		{"stop", `{"choices":[{` + message + `,"index":0,"finish_reason":"stop"}]}`, "stop"},
		{"filtered", `{"choices":[{` + message + `,"finish_reason":"content_filter"}],"error":null}`, "content_filter"},
		{"nonzero index", `{"choices":[{` + message + `,"index":1,"finish_reason":"stop"}]}`, ""},
		{"error envelope", `{"choices":[{` + message + `,"finish_reason":"stop"}],"error":{"message":"private-detail"}}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tc.response))
			}))
			defer server.Close()
			c, err := NewClient(server.URL+"/v1/chat/completions", "model")
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			got, err := c.Complete(context.Background(), "", []Message{{Role: "user", Content: "hello"}})
			if tc.reason != "" {
				if err != nil || got.Text != "answer" || got.FinishReason != tc.reason {
					t.Fatalf("valid completion rejected: %+v, %v", got, err)
				}
				return
			}
			if err == nil || got != (Completion{}) {
				t.Fatalf("invalid completion accepted: %+v, %v", got, err)
			}
			if strings.Contains(err.Error(), "private-detail") {
				t.Fatal("remote error detail leaked")
			}
		})
	}
}
