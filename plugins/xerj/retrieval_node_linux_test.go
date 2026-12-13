package xerj

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

const (
	qualityRC103SHA = "925eb8ea41c37e26a69b60e862c1cb20476de730015a1defef0795e2da9b80e2"
	qualityRC105SHA = "78175bbee92c44be38634b3ec86da6fcb4efb532cdf00d96a5f8fcdd3c9f0921"
)

// Only the tests create this process, in a private test directory. Never
// accept a caller-supplied endpoint or data directory from the environment.
type qualityNode struct {
	t                               *testing.T
	root, binary, endpoint, version string
	env                             []string
	ctx                             context.Context
	cancel                          context.CancelFunc
	client                          *http.Client
	cmd                             *exec.Cmd
	done                            chan struct{}
	waitErr                         error // read only after done closes
	log                             *os.File
	stopped                         bool
}

func startQualityNode(t *testing.T, version, binary, digest, root string) *qualityNode {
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
	env := []string{
		"HOME=" + root, "XDG_CONFIG_HOME=" + root + "/config",
		"XDG_DATA_HOME=" + root + "/share", "XDG_STATE_HOME=" + root + "/state",
		"XERJ_DISABLE_FEEDBACK=true", "XERJ_DISABLE_QUERY_CACHE=1",
		"PATH=/usr/bin:/bin", "LANG=C.UTF-8",
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	t.Cleanup(cancel)
	v := exec.CommandContext(ctx, binary, "--version")
	v.Dir, v.Env = root, env
	if out, err := v.Output(); err != nil || strings.TrimSpace(string(out)) != "xerj v1.0.0-rc."+version {
		t.Fatalf("unexpected binary version rc.%s: %q (%v)", version, out, err)
	}
	port := qualityPort(t)
	endpoint := fmt.Sprintf("http://127.0.0.1:%d", port)
	log, err := os.CreateTemp(root, "server-*.log")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { log.Close() })
	cmd := exec.CommandContext(ctx, binary, "--insecure", "--bind", "127.0.0.1", "--port", fmt.Sprint(port), "--data-dir", filepath.Join(root, "data"))
	cmd.Dir, cmd.Env, cmd.Stdout, cmd.Stderr = root, env, log, log
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	n := &qualityNode{
		t: t, root: root, binary: binary, endpoint: endpoint, version: version,
		ctx: ctx, cancel: cancel, env: env, cmd: cmd, done: make(chan struct{}), log: log,
		client: &http.Client{
			Transport: &http.Transport{}, Timeout: 5 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
	go func() { n.waitErr = cmd.Wait(); close(n.done) }()
	t.Cleanup(n.forceClose)
	for i := 0; i < 60; i++ {
		select {
		case <-n.done:
			t.Fatalf("rc.%s exited before readiness: %v", version, n.waitErr)
		case <-ctx.Done():
			t.Fatalf("rc.%s startup deadline: %v", version, ctx.Err())
		default:
		}
		if resp, err := n.client.Get(endpoint + "/"); err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				if err := verifyQualityProcessIdentity(cmd.Process.Pid, digest, cmd.Args, port); err != nil {
					t.Fatalf("rc.%s readiness process identity: %v", version, err)
				}
				select {
				case <-n.done:
					t.Fatalf("rc.%s exited during readiness verification: %v", version, n.waitErr)
				case <-ctx.Done():
					t.Fatalf("rc.%s startup deadline: %v", version, ctx.Err())
				default:
				}
				t.Logf("rc.%s running executable sha256=%s; argv and loopback listener matched", version, digest)
				return n
			}
		}
		time.Sleep(time.Second)
	}
	t.Fatalf("rc.%s not ready", version)
	return nil
}

// stop is a successful, graceful shutdown barrier. A timeout or abnormal
// exit is not a snapshot point. forceClose is only the failure cleanup.
func (n *qualityNode) stop() {
	n.t.Helper()
	if n.stopped {
		return
	}
	select {
	case <-n.done:
		n.t.Fatalf("rc.%s exited before requested shutdown: %v", n.version, n.waitErr)
	default:
	}
	if err := n.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		n.t.Fatal(err)
	}
	select {
	case <-n.done:
		if n.waitErr != nil {
			n.t.Fatalf("rc.%s graceful shutdown failed: %v", n.version, n.waitErr)
		}
	case <-time.After(30 * time.Second):
		n.forceClose()
		n.t.Fatalf("rc.%s graceful shutdown timed out", n.version)
	}
	n.forceClose()
}

func (n *qualityNode) forceClose() {
	if n.stopped {
		return
	}
	n.stopped = true
	select {
	case <-n.done:
	default:
		_ = n.cmd.Process.Kill()
		<-n.done
	}
	n.client.CloseIdleConnections()
	n.log.Close()
	n.cancel()
}

func (n *qualityNode) request(method, path string, body, result any) {
	n.t.Helper()
	qualityRequest(n.t, n.ctx, n.client, n.endpoint, method, path, body, result)
}

func (n *qualityNode) autoindex(corpus, prefix, state string, fresh bool) {
	n.t.Helper()
	args := []string{"autoindex", corpus, "--url", n.endpoint, "--prefix", prefix, "--state-dir", filepath.Join(n.root, state), "--workers", "1", "--no-semantic", "--progress", "none", "--disable-feedback"}
	if fresh {
		args = append(args, "--fresh")
	}
	build := exec.CommandContext(n.ctx, n.binary, args...)
	build.Dir, build.Env = n.root, n.env
	if err := build.Run(); err != nil {
		n.t.Fatalf("rc.%s autoindex %s: %v", n.version, prefix, err)
	}
}

func (n *qualityNode) requireIndex(prefix, exact string) {
	n.t.Helper()
	var catalog []struct {
		Index string `json:"index"`
	}
	n.request("GET", "/_cat/indices?format=json&h=index", nil, &catalog)
	count := 0
	for _, row := range catalog {
		if strings.HasPrefix(row.Index, prefix) {
			if row.Index != exact {
				n.t.Fatalf("unexpected fixture index %q", row.Index)
			}
			count++
		}
	}
	if count != 1 {
		n.t.Fatalf("expected one exact index %q, got %d", exact, count)
	}
}

func (n *qualityNode) hasBigram(index string) bool {
	n.t.Helper()
	var analysis struct {
		Tokens []struct {
			Token string `json:"token"`
		} `json:"tokens"`
	}
	n.request("POST", "/"+index+"/_analyze", map[string]string{"field": "body", "text": "报销流程需要主管审批"}, &analysis)
	for _, token := range analysis.Tokens {
		if token.Token == "报销" {
			return true
		}
	}
	return false
}

func qualityChineseCases(index string) []qualityCase {
	return []qualityCase{
		{"hans-quota", index, "显卡申请负责人审批", "quota.md", "资源负责人审批"},
		{"hant-quota", index, "顯卡申請負責人審批", "quota.md", "资源负责人审批"},
		{"hans-retention", index, "安全审计日志保存", "retention.md", "安全审计日志保存一年"},
		{"hant-network", index, "網絡故障丟包", "network.md", "检查交换机端口和网卡错误计数"},
		{"mixed-quota", index, "GPU 配额", "quota.md", "资源负责人审批"},
		{"no-answer", index, "ZXQ9NOTFOUND", "", ""},
	}
}

func qualityCorpus() map[string]string {
	return map[string]string{
		"quota.md":     "# GPU 配额管理\n\n工作空间的显卡申请需要资源负责人审批，确认配额后由管理员发放计算资源。普通用户不能修改节点调度策略。生产系统需要记录操作流水和权限变更。",
		"network.md":   "# 网络故障处理\n\n集群网络出现丢包时应检查交换机端口和网卡错误计数。发现链路异常后应隔离故障节点，然后检查网络拓扑、路由策略以及防火墙配置。",
		"retention.md": "# 日志归档制度\n\n业务日志保存三十天，安全审计日志保存一年。日志管理员需要定期检查归档任务是否成功，不能未经授权删除审计记录。",
	}
}

func writeQualityCorpus(t *testing.T, root string) string {
	t.Helper()
	corpus := filepath.Join(root, "corpus")
	if err := os.Mkdir(corpus, 0700); err != nil {
		t.Fatal(err)
	}
	for name, body := range qualityCorpus() {
		if err := os.WriteFile(filepath.Join(corpus, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return corpus
}

func createQualityTextIndex(n *qualityNode, index string) {
	n.request("PUT", "/"+index, map[string]any{"mappings": map[string]any{"properties": map[string]any{
		"body": map[string]string{"type": "text", "analyzer": "standard"},
		"path": map[string]string{"type": "keyword"},
	}}}, nil)
}

func putQualityText(n *qualityNode, index, id, body string) {
	n.request("PUT", "/"+index+"/_doc/"+id, map[string]string{"path": id + ".md", "body": body}, nil)
}

func populateQualityLongIndex(t *testing.T, n *qualityNode, index string) {
	t.Helper()
	createQualityTextIndex(n, index)
	// 1,690-token answer versus 7,000-token distractor with higher TF.
	putQualityText(n, index, "gold", "quartzneedle answerkey "+strings.Repeat("padding ", 1688))
	putQualityText(n, index, "long", "quartzneedle quartzneedle decoykey "+strings.Repeat("padding ", 6997))
	n.request("POST", "/"+index+"/_refresh", nil, nil)
}

func populateQualityBoundaries(t *testing.T, n *qualityNode, index string) {
	t.Helper()
	createQualityTextIndex(n, index)
	for _, length := range []int{1689, 1690, 1691, 4000, 7000} {
		putQualityText(n, index, fmt.Sprintf("boundary-%d", length), fmt.Sprintf("marker%d verifiedanswer ", length)+strings.Repeat("padding ", length-2))
	}
	n.request("POST", "/"+index+"/_refresh", nil, nil)
}
