package xerj

// This opt-in regression executes the real Workspace lexical adapter against
// two independently created, disposable nodes. No user corpus or live node
// is accepted, and neither version's data directory is reused by the other.
import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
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
	cases := []qualityCase{
		{"long-ranking", "qualitylong", "quartzneedle", "gold.md", "answerkey"},
		{"hans-quota", "qualityzh-docs", "显卡申请负责人审批", "quota.md", "资源负责人审批"},
		{"hant-quota", "qualityzh-docs", "顯卡申請負責人審批", "quota.md", "资源负责人审批"},
		{"hans-retention", "qualityzh-docs", "安全审计日志保存", "retention.md", "安全审计日志保存一年"},
		{"hant-network", "qualityzh-docs", "網絡故障丟包", "network.md", "检查交换机端口和网卡错误计数"},
		{"mixed-quota", "qualityzh-docs", "GPU 配额", "quota.md", "资源负责人审批"},
		{"no-answer", "qualityzh-docs", "ZXQ9NOTFOUND", "", ""},
	}
	for _, length := range []int{1689, 1690, 1691, 4000, 7000} {
		id := fmt.Sprintf("boundary-%d", length)
		cases = append(cases, qualityCase{id, "qualityboundary", "marker" + fmt.Sprint(length), id + ".md", "verifiedanswer"})
	}
	old := runQualityArm(t, "103", os.Getenv("MYGO_XERJ_RC103"), "925eb8ea41c37e26a69b60e862c1cb20476de730015a1defef0795e2da9b80e2", cases)
	candidate := runQualityArm(t, "105", os.Getenv("MYGO_XERJ_RC105"), "78175bbee92c44be38634b3ec86da6fcb4efb532cdf00d96a5f8fcdd3c9f0921", cases)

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
	if !filepath.IsAbs(binary) {
		t.Fatalf("rc.%s requires an absolute binary path", version)
	}
	f, err := os.Open(binary)
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.New()
	_, err = io.Copy(hash, f)
	f.Close()
	if err != nil || fmt.Sprintf("%x", hash.Sum(nil)) != digest {
		t.Fatalf("rc.%s binary digest mismatch", version)
	}
	root := t.TempDir()
	env := []string{
		"HOME=" + root, "XDG_CONFIG_HOME=" + root + "/config",
		"XDG_DATA_HOME=" + root + "/share", "XDG_STATE_HOME=" + root + "/state",
		"XERJ_DISABLE_FEEDBACK=true", "XERJ_DISABLE_QUERY_CACHE=1",
		"PATH=/usr/bin:/bin", "LANG=C.UTF-8",
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	v := exec.CommandContext(ctx, binary, "--version")
	v.Dir, v.Env = root, env
	if out, err := v.Output(); err != nil || strings.TrimSpace(string(out)) != "xerj v1.0.0-rc."+version {
		t.Fatalf("unexpected binary version rc.%s: %q (%v)", version, out, err)
	}
	port := qualityPort(t)
	endpoint := fmt.Sprintf("http://127.0.0.1:%d", port)
	log, err := os.Create(filepath.Join(root, "server.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	cmd := exec.CommandContext(ctx, binary, "--insecure", "--bind", "127.0.0.1", "--port", fmt.Sprint(port), "--data-dir", filepath.Join(root, "data"))
	cmd.Dir, cmd.Env, cmd.Stdout, cmd.Stderr = root, env, log, log
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	defer func() {
		_ = cmd.Process.Kill()
		<-done
		if t.Failed() {
			// The service only received synthetic fixtures; do not print
			// its raw logs, which may contain local service credentials.
			t.Logf("rc.%s disposable node stopped after a failed check", version)
		}
	}()
	httpClient := &http.Client{
		Transport:     &http.Transport{},
		Timeout:       5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	defer httpClient.CloseIdleConnections()
	ready := false
	for i := 0; i < 60; i++ {
		select {
		case <-done:
			t.Fatalf("rc.%s exited before readiness", version)
		default:
		}
		if resp, err := httpClient.Get(endpoint + "/"); err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				ready = true
				break
			}
		}
		time.Sleep(time.Second)
	}
	if !ready {
		t.Fatalf("rc.%s not ready", version)
	}
	request := func(method, path string, body any, result any) {
		t.Helper()
		qualityRequest(t, ctx, httpClient, endpoint, method, path, body, result)
	}
	// Refuse to write to an existing node/index catalog.
	var catalog []struct {
		Index string `json:"index"`
	}
	request("GET", "/_cat/indices?format=json&h=index", nil, &catalog)
	if len(catalog) != 0 {
		t.Fatal("quality fixture requires a fresh empty node")
	}
	mapping := map[string]any{"mappings": map[string]any{"properties": map[string]any{
		"body": map[string]string{"type": "text", "analyzer": "standard"},
		"path": map[string]string{"type": "keyword"},
	}}}
	for _, index := range []string{"qualitylong", "qualityboundary"} {
		request("PUT", "/"+index, mapping, nil)
	}
	put := func(index, id, body string) {
		request("PUT", "/"+index+"/_doc/"+id, map[string]string{"path": id + ".md", "body": body}, nil)
	}
	// Each padding word is a single standard-analyzer term. With one versus
	// two query-term occurrences, real length normalization distinguishes
	// a 1,690-token answer from a 7,000-token distractor.
	put("qualitylong", "gold", "quartzneedle answerkey "+strings.Repeat("padding ", 1688))
	put("qualitylong", "long", "quartzneedle quartzneedle decoykey "+strings.Repeat("padding ", 6997))
	for _, length := range []int{1689, 1690, 1691, 4000, 7000} {
		put("qualityboundary", fmt.Sprintf("boundary-%d", length), fmt.Sprintf("marker%d verifiedanswer ", length)+strings.Repeat("padding ", length-2))
	}
	for _, index := range []string{"qualitylong", "qualityboundary"} {
		request("POST", "/"+index+"/_refresh", nil, nil)
	}
	// Chinese data goes through the release's actual autoindex election,
	// rather than forcing an analyzer whose presence is under test.
	corpus := filepath.Join(root, "corpus")
	if err := os.Mkdir(corpus, 0700); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"quota.md":     "# GPU 配额管理\n\n工作空间的显卡申请需要资源负责人审批，确认配额后由管理员发放计算资源。普通用户不能修改节点调度策略。生产系统需要记录操作流水和权限变更。",
		"network.md":   "# 网络故障处理\n\n集群网络出现丢包时应检查交换机端口和网卡错误计数。发现链路异常后应隔离故障节点，然后检查网络拓扑、路由策略以及防火墙配置。",
		"retention.md": "# 日志归档制度\n\n业务日志保存三十天，安全审计日志保存一年。日志管理员需要定期检查归档任务是否成功，不能未经授权删除审计记录。",
	} {
		if err := os.WriteFile(filepath.Join(corpus, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	build := exec.CommandContext(ctx, binary, "autoindex", corpus, "--url", endpoint, "--prefix", "qualityzh", "--state-dir", filepath.Join(root, "autoindex"), "--workers", "1", "--no-semantic", "--progress", "none", "--disable-feedback")
	build.Dir, build.Env = root, env
	if err := build.Run(); err != nil {
		t.Fatalf("rc.%s autoindex: %v", version, err)
	}
	request("GET", "/_cat/indices?format=json&h=index", nil, &catalog)
	found := 0
	for _, row := range catalog {
		if strings.HasPrefix(row.Index, "qualityzh") {
			if row.Index != "qualityzh-docs" {
				t.Fatalf("unexpected fixture index %q", row.Index)
			}
			found++
		}
	}
	if found != 1 {
		t.Fatal("missing exact Chinese fixture index")
	}
	var analysis struct {
		Tokens []struct {
			Token string `json:"token"`
		} `json:"tokens"`
	}
	request("POST", "/qualityzh-docs/_analyze", map[string]string{"field": "body", "text": "报销流程需要主管审批"}, &analysis)
	hasBigram := false
	for _, token := range analysis.Tokens {
		hasBigram = hasBigram || token.Token == "报销"
	}
	if hasBigram != (version == "105") {
		t.Fatalf("rc.%s unexpected fresh-index analyzer: %+v", version, analysis.Tokens)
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
