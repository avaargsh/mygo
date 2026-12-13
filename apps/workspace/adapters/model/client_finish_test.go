package model

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCompleteRequiresSupportedFinishReason(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
		valid        bool
	}{
		{"stop", `,"finish_reason":"stop"`, true},
		{"length", `,"finish_reason":"length"`, true},
		{"content filter", `,"finish_reason":"content_filter"`, true},
		{"missing", ``, false},
		{"null", `,"finish_reason":null`, false},
		{"empty", `,"finish_reason":""`, false},
		{"unknown", `,"finish_reason":"pending"`, false},
		{"tool calls", `,"finish_reason":"tool_calls"`, false},
		{"function call", `,"finish_reason":"function_call"`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"reply"}`+tc.reason+`}]}`)
			}))
			defer server.Close()
			c, err := NewClient(server.URL+"/v1/chat/completions", "model")
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			got, err := c.Complete(context.Background(), "", []Message{{Role: "user", Content: "hello"}})
			if !tc.valid {
				if err == nil || got != (Completion{}) {
					t.Fatalf("unsettled or unsupported response accepted: %+v, %v", got, err)
				}
				return
			}
			if err != nil || got.Text != "reply" || got.FinishReason == "" {
				t.Fatalf("supported completion rejected: %+v, %v", got, err)
			}
		})
	}
}
