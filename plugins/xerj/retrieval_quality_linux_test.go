package xerj

// This opt-in regression executes the real Workspace lexical adapter against
// two independently created, disposable nodes. No user corpus or live node
// is accepted, and neither version's data directory is reused by the other.
import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

type qualityCase struct {
	id, index, query, source, evidence string
}

// Relevance requires the expected source AND answer-bearing passage, not
// just a filename match. Rank retains the actual position in the hit list.
func qualityRank(hits []Hit, source, evidence string) int {
	for i, hit := range hits {
		if hit.Path == source && strings.Contains(hit.Text, evidence) {
			return i + 1
		}
	}
	return 0
}

func TestQualityRank(t *testing.T) {
	hits := []Hit{
		{Path: "gold.md", Text: "irrelevant section"},
		{Path: "other/gold.md", Text: "answer marker"},
		{Path: "gold.md", Text: "contains answer marker"},
	}
	if got := qualityRank(hits, "gold.md", "answer marker"); got != 3 {
		t.Fatalf("rank = %d, want 3", got)
	}
	if got := qualityRank(hits[:2], "gold.md", "answer marker"); got != 0 {
		t.Fatalf("wrong source or passage must not count: %d", got)
	}
}

type qualityObservation struct {
	ID        string `json:"id"`
	Rank      int    `json:"rank"`
	Hits      int    `json:"hits"`
	ElapsedUS int64  `json:"elapsed_us"`
}

// Each labelled query has exactly one relevant source/passage, so hit@k is
// also recall@k here. No-answer queries have a separate denominator.
type qualityMetrics struct {
	Answerable int     `json:"answerable"`
	Hit1       int     `json:"hit_at_1_count"`
	Hit3       int     `json:"hit_at_3_count"`
	Hit10      int     `json:"hit_at_10_count"`
	MRR10      float64 `json:"mrr_at_10"`
	NoAnswer   int     `json:"no_answer"`
	Empty      int     `json:"no_answer_empty_count"`
}

func qualitySummary(cases []qualityCase, observations map[string]qualityObservation) qualityMetrics {
	var m qualityMetrics
	for _, q := range cases {
		o := observations[q.id]
		if q.source == "" {
			m.NoAnswer++
			if o.Hits == 0 {
				m.Empty++
			}
			continue
		}
		m.Answerable++
		if o.Rank > 0 && o.Rank <= 10 {
			m.Hit10++
			m.MRR10 += 1 / float64(o.Rank)
			if o.Rank <= 3 {
				m.Hit3++
			}
			if o.Rank == 1 {
				m.Hit1++
			}
		}
	}
	if m.Answerable > 0 {
		m.MRR10 /= float64(m.Answerable)
	}
	return m
}

func TestQualitySummary(t *testing.T) {
	cases := []qualityCase{
		{id: "first", source: "a"}, {id: "second", source: "b"}, {id: "miss", source: "c"},
		{id: "empty"}, {id: "false-hit"},
	}
	observations := map[string]qualityObservation{
		"first": {Rank: 1, Hits: 1}, "second": {Rank: 2, Hits: 2},
		"miss": {Hits: 2}, "empty": {}, "false-hit": {Hits: 1},
	}
	want := qualityMetrics{Answerable: 3, Hit1: 1, Hit3: 2, Hit10: 2, MRR10: 0.5, NoAnswer: 2, Empty: 1}
	if got := qualitySummary(cases, observations); got != want {
		t.Fatalf("metrics = %+v, want %+v", got, want)
	}
}

func TestRetrievalQualityLive(t *testing.T) {
	if os.Getenv("MYGO_XERJ_QUALITY") != "1" {
		t.Skip("requires the two explicitly supplied, pinned XERJ release binaries")
	}
	cases := append([]qualityCase{{"long-ranking", "qualitylong", "quartzneedle", "gold.md", "answerkey"}}, qualityChineseCases("qualityzh-docs")...)
	for _, length := range []int{1689, 1690, 1691, 4000, 7000} {
		id := fmt.Sprintf("boundary-%d", length)
		cases = append(cases, qualityCase{id, "qualityboundary", "marker" + fmt.Sprint(length), id + ".md", "verifiedanswer"})
	}
	old := runQualityArm(t, "103", os.Getenv("MYGO_XERJ_RC103"), qualityRC103SHA, cases)
	candidate := runQualityArm(t, "105", os.Getenv("MYGO_XERJ_RC105"), qualityRC105SHA, cases)

	for _, arm := range []struct {
		version      string
		observations map[string]qualityObservation
	}{{"103", old}, {"105", candidate}} {
		summary := qualitySummary(cases, arm.observations)
		record, _ := json.Marshal(summary)
		t.Logf("rc.%s quality_summary %s", arm.version, record)
	}

	// Explicit regression expectations for these exact pinned fixtures.
	// rc.103 must actually reproduce the long-field misranking, rather than
	// merely pass a test whose corpus never exercises field-length saturation.
	if old["long-ranking"].Rank != 2 || candidate["long-ranking"].Rank != 1 {
		t.Errorf("long-field regression not reproduced/fixed: rc103=%+v rc105=%+v", old["long-ranking"], candidate["long-ranking"])
	}
	for _, q := range cases {
		a, b := old[q.id], candidate[q.id]
		switch {
		case q.source == "":
			if a.Hits != 0 || b.Hits != 0 {
				t.Errorf("%s: expected no hits in either arm", q.id)
			}
		case strings.HasPrefix(q.id, "boundary-"):
			if a.Rank != 1 || b.Rank != 1 {
				t.Errorf("%s: expected unique evidence at rank 1 in both arms: %d → %d", q.id, a.Rank, b.Rank)
			}
		case q.index == "qualityzh-docs":
			if a.Rank != 0 || b.Rank != 1 {
				t.Errorf("%s: expected pinned baseline miss and candidate rank 1: %d → %d", q.id, a.Rank, b.Rank)
			}
		}
	}
}

func runQualityArm(t *testing.T, version, binary, digest string, cases []qualityCase) map[string]qualityObservation {
	t.Helper()
	root := t.TempDir()
	node := startQualityNode(t, version, binary, digest, root)
	defer node.stop()
	request := node.request
	endpoint, ctx := node.endpoint, node.ctx
	// Refuse to write to an existing node/index catalog.
	var catalog []struct {
		Index string `json:"index"`
	}
	request("GET", "/_cat/indices?format=json&h=index", nil, &catalog)
	if len(catalog) != 0 {
		t.Fatal("quality fixture requires a fresh empty node")
	}
	populateQualityLongIndex(t, node, "qualitylong")
	populateQualityBoundaries(t, node, "qualityboundary")
	// Chinese data goes through the release's actual autoindex election,
	// rather than forcing an analyzer whose presence is under test.
	corpus := writeQualityCorpus(t, root)
	node.autoindex(corpus, "qualityzh", "autoindex", false)
	node.requireIndex("qualityzh", "qualityzh-docs")
	hasBigram := node.hasBigram("qualityzh-docs")
	if hasBigram != (version == "105") {
		t.Fatalf("rc.%s unexpected fresh-index analyzer bigram=%t", version, hasBigram)
	}
	t.Logf("rc.%s binary_sha256=%s cjk_bigram=%t", version, digest, hasBigram)
	observations := make(map[string]qualityObservation, len(cases))
	for _, q := range cases {
		c, err := New(endpoint, q.index)
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		hits, err := c.Search(ctx, q.query, 10)
		c.CloseIdleConnections()
		if err != nil {
			t.Fatalf("rc.%s %s: %v", version, q.id, err)
		}
		o := qualityObservation{ID: q.id, Hits: len(hits), ElapsedUS: time.Since(start).Microseconds()}
		if q.source != "" {
			o.Rank = qualityRank(hits, q.source, q.evidence)
		}
		observations[q.id] = o
		record, _ := json.Marshal(o)
		t.Logf("rc.%s quality %s", version, record)
	}
	return observations
}

func qualityRequest(t *testing.T, ctx context.Context, client *http.Client, endpoint, method, path string, body, result any) {
	t.Helper()
	var payload io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		payload = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint+path, payload)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		t.Fatalf("%s %s: HTTP %d", method, path, resp.StatusCode)
	}
	if result != nil {
		if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(result); err != nil {
			t.Fatal(err)
		}
	} else {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	}
}

func qualityPort(t *testing.T) int {
	t.Helper()
	// XERJ can bind adjacent ports. Check all three loopback ports before
	// starting a private node. There remains an ordinary bind/start race,
	// which is why this suite is for isolated developer/CI environments only.
	for i := 0; i < 40; i++ {
		first, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		port := first.Addr().(*net.TCPAddr).Port
		ok := port <= 65533
		var held []net.Listener
		for delta := 1; delta <= 2 && ok; delta++ {
			l, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", port+delta))
			if err != nil {
				ok = false
			} else {
				held = append(held, l)
			}
		}
		for _, l := range held {
			l.Close()
		}
		first.Close()
		if ok {
			return port
		}
	}
	t.Fatal("no free fixture port")
	return 0
}
