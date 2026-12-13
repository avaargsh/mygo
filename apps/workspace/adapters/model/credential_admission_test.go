package model

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/internal/wait"
)

func TestInvalidCredentialRejectedBeforeAdmission(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Header.Get("Authorization") != "Bearer corrected-key" {
			t.Error("unexpected authorization")
		}
		if r.URL.Path == "/v1/models" {
			fmt.Fprint(w, `{"object":"list","data":[{"id":"local"}]}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"OK\"}}]}\n\ndata: {\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer server.Close()
	endpoint := server.URL + "/v1/chat/completions"
	ctx := t.Context()
	var budget RequestBudget
	var probe ConnectionTestSession
	var discovery DiscoverySession
	var chat ChatSession
	client, err := NewClient(endpoint, "local")
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err := probe.StartWithBudget(&budget, ctx, endpoint, "local", "corrected-key"); err != nil {
		t.Fatal(err)
	}
	wait.Until(t, "successful probe", func() bool { probe.Poll(endpoint, "local"); return !probe.Active() })
	beforeProbe := probe.Snapshot()
	if beforeProbe.State != ConnectionTestSucceeded {
		t.Fatal("fixture probe did not succeed")
	}
	if err := discovery.Start(ctx, endpoint, "corrected-key"); err != nil {
		t.Fatal(err)
	}
	wait.Until(t, "successful catalog", func() bool { discovery.Poll(); return !discovery.Active() })
	beforeCatalog := discovery.Models(endpoint)
	if !reflect.DeepEqual(beforeCatalog, []string{"local"}) {
		t.Fatal("fixture catalog did not succeed")
	}

	for _, tc := range []struct{ name, key string }{
		{"space", "private fixture"},
		{"newline", "private\nfixture"},
		{"nonASCII", "private-密钥"},
		{"oversized", strings.Repeat("x", 8193)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertRejected := func(err error) {
				t.Helper()
				if got := ClassifyProviderFailure(err); got != (ProviderFailure{Kind: FailureRequest}) || strings.Contains(err.Error(), tc.key) {
					t.Fatal("expected a sanitized local credential rejection")
				}
			}
			run, err := chat.StartRunWithBudget(&budget, ctx, client.Stream, tc.key, "unsent prompt", "unsent excerpt", nil)
			assertRejected(err)
			if run != nil || chat.Snapshot().Active || len(chat.Snapshot().Turns) != 0 {
				t.Fatal("rejected credential changed Chat history")
			}
			assertRejected(probe.StartWithBudget(&budget, ctx, endpoint, "local", tc.key))
			if probe.Active() || probe.Snapshot() != beforeProbe {
				t.Fatal("rejected credential destroyed prior probe evidence")
			}
			assertRejected(discovery.Start(ctx, endpoint, tc.key))
			if discovery.Active() || discovery.Err() != nil || !reflect.DeepEqual(discovery.Models(endpoint), beforeCatalog) {
				t.Fatal("rejected credential destroyed prior catalog")
			}
			if budget.InUse() != 0 || requests.Load() != 2 {
				t.Fatal("rejected credential consumed admission or contacted provider")
			}
		})
	}
	run, err := chat.StartRunWithBudget(&budget, ctx, client.Stream, "corrected-key", "unsent prompt", "unsent excerpt", nil)
	if err != nil {
		t.Fatal(err)
	}
	wait.For(t, "corrected request", run.done)
	if run.State() != ChatCompleted || requests.Load() != 3 || budget.InUse() != 0 {
		t.Fatal("corrected credential did not complete exactly one request")
	}
}
