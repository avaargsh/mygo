package xerj

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"time"
)

const migrationStartupTimeout = 30 * time.Second
const migrationStopTimeout = 10 * time.Second

// MigrationSearchRuntime owns one explicitly launched Linux/amd64 child and
// its private guarded search session. Done closes after revocation, child
// reaping and cleanup. Close is idempotent and waits for cleanup; never call
// it on the application's UI thread. A failed Close is not a snapshot point.
// The caller still authorizes the launch and exclusively controls the roots,
// executable and journal. Advisory locks coordinate only cooperating owners.
// This is not an OS sandbox, authenticated HTTP or process-tree supervision.
type MigrationSearchRuntime struct {
	target                 MigrationRuntimeTarget
	baselinePath           string
	endpoint               string
	port                   int
	cmd                    *exec.Cmd
	rootInfo, baselineInfo os.FileInfo
	crashFence             *migrationCrashFence
	startTime              string
	lifetime               context.Context
	stop, childDone, done  chan struct{}
	stopOnce               sync.Once
	mu                     sync.Mutex
	session                *MigrationSearchSession
	waitErr, closeErr      error // published by childDone and done respectively
}

// StartMigrationSearchRuntime consumes one stopped-tree activation, rechecks
// it under advisory locks, verifies the pinned executable and starts only that
// version with fixed loopback arguments and isolated config. Lifetime must
// remain live until the owner wants the process stopped; cancellation fences
// the session and reaps the child. No external endpoint, retry or fallback.
func StartMigrationSearchRuntime(lifetime context.Context, a *MigrationSearchActivation, binary string) (_ *MigrationSearchRuntime, resultErr error) {
	if err := a.consume(); err != nil {
		return nil, err
	}
	if lifetime == nil || runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		return nil, errors.New("migration runtime requires Linux amd64 and lifetime context")
	}
	ctx, cancel := context.WithTimeout(lifetime, migrationStartupTimeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	// Lock the retained baseline (both choices share this) and the selected
	// data root without writing anything into the fingerprinted directories.
	baseline, err := lockMigrationRoot(a.plan.BaselineData)
	if err != nil {
		return nil, err
	}
	root, err := lockMigrationRoot(a.target.DataRoot)
	if err != nil {
		return nil, errors.Join(err, baseline.Close())
	}
	var fence *migrationCrashFence
	owned := false
	cleanup := func(clean bool) error {
		var err error
		if fence != nil && clean {
			bi, be := baseline.Stat()
			ri, re := root.Stat()
			if be == nil {
				be = sameMigrationRoot(a.plan.BaselineData, bi)
			}
			if re == nil {
				re = sameMigrationRoot(a.target.DataRoot, ri)
			}
			if be != nil || re != nil {
				err = errors.Join(ErrMigrationRuntimeRecoveryRequired, be, re)
			} else {
				err = fence.clear()
			}
		}
		return errors.Join(err, root.Close(), baseline.Close())
	}
	defer func() {
		if !owned {
			resultErr = errors.Join(resultErr, cleanup(true))
		}
	}()
	fencePath, err := migrationFencePath(a.plan, a.journal.path)
	if err != nil {
		return nil, err
	}
	if err = migrationFenceAbsent(fencePath); err != nil {
		return nil, err
	}
	got, err := a.journal.PrepareMigrationRuntimeTarget(ctx, a.target.Identity, a.plan, a.target.SelectionSHA256, a.target.Choice)
	if err != nil {
		return nil, err
	}
	if got != a.target {
		return nil, errors.New("prepared migration target changed")
	}
	info, err := root.Stat()
	if err != nil {
		return nil, err
	}
	if err = sameMigrationRoot(a.target.DataRoot, info); err != nil {
		return nil, err
	}
	path, err := verifyExecutable(binary, a.target.BinarySHA256)
	if err != nil {
		return nil, err
	}
	baselineInfo, err := baseline.Stat()
	if err != nil {
		return nil, err
	}
	if err = sameMigrationRoot(a.plan.BaselineData, baselineInfo); err != nil {
		return nil, err
	}
	fence, err = createMigrationCrashFence(fencePath, a.target, baselineInfo, info)
	if err != nil {
		return nil, err
	}
	work := filepath.Join(fence.dir, "work")
	// Both pinned engines bind BASE, BASE+1 (native REST), and BASE+2
	// (gRPC). Check the entire block before starting the child.
	var listen net.ListenConfig
	port, err := migrationLoopbackPort(ctx, listen.Listen)
	if err != nil {
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	cmd := exec.Command(path, "--insecure", "--bind", "127.0.0.1", "--port", fmt.Sprint(port), "--data-dir", a.target.DataRoot)
	cmd.Dir = work
	// Duplicate the same locked open-file descriptions into the pinned child.
	cmd.ExtraFiles = []*os.File{baseline, root}
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	cmd.Env = []string{"HOME=" + work, "XDG_CONFIG_HOME=" + work + "/config", "XDG_DATA_HOME=" + work + "/share", "XDG_STATE_HOME=" + work + "/state", "PATH=/usr/bin:/bin", "LANG=C.UTF-8", "XERJ_DISABLE_FEEDBACK=true", "XERJ_DISABLE_QUERY_CACHE=1"}
	// No inherited stdin, output pipes, proxy configuration or user config.
	r := &MigrationSearchRuntime{target: a.target, baselinePath: a.plan.BaselineData, endpoint: fmt.Sprintf("http://127.0.0.1:%d", port), port: port, cmd: cmd, rootInfo: info, baselineInfo: baselineInfo, crashFence: fence, lifetime: lifetime, stop: make(chan struct{}), childDone: make(chan struct{}), done: make(chan struct{})}
	wait, err := startMigrationChild(cmd)
	if err != nil {
		return nil, err
	}
	owned = true
	r.startTime, err = migrationProcessStart(cmd.Process.Pid)
	go func() { r.waitErr = <-wait; close(r.childDone) }()
	go r.supervise(cleanup)
	success := false
	defer func() {
		if !success {
			resultErr = errors.Join(resultErr, r.Close())
		}
	}()
	if err != nil {
		return nil, err
	}
	if err = r.awaitReady(ctx); err != nil {
		return nil, fmt.Errorf("migration runtime on loopback port %d: %w", port, err)
	}
	session, err := a.activateConsumed(ctx, r.endpoint, r.guard, r.signalStop)
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	// Shutdown may have happened during activation; never expose that session.
	if err = r.alive(); err == nil && ctx.Err() == nil {
		r.session = session
	} else if err == nil {
		err = ctx.Err()
	}
	r.mu.Unlock()
	if err != nil {
		session.Close()
		return nil, err
	}
	success = true
	return r, nil
}

// migrationLoopbackPort probes an entire contiguous block while holding
// the listeners simultaneously. XERJ cannot inherit these listening sockets,
// so release them before launch; a bind/start race remains. The live guard
// must still prove actual child ownership; never auto-port or retry a child
// that may have already modified its approved data directory.
func migrationLoopbackPort(ctx context.Context, listen func(context.Context, string, string) (net.Listener, error)) (int, error) {
	var lastErr error
	for attempt := 0; attempt < 40; attempt++ {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		first, err := listen(ctx, "tcp4", "127.0.0.1:0")
		if err != nil {
			return 0, fmt.Errorf("migration loopback port: %w", err)
		}
		port := first.Addr().(*net.TCPAddr).Port
		held := []net.Listener{first}
		lastErr = nil
		if port > 65533 {
			lastErr = errors.New("base port exceeds contiguous port range")
		}
		for delta := 1; delta <= 2 && lastErr == nil; delta++ {
			l, err := listen(ctx, "tcp4", fmt.Sprintf("127.0.0.1:%d", port+delta))
			if err != nil {
				lastErr = err
			} else {
				held = append(held, l)
			}
		}
		var closeErr error
		for _, l := range held {
			closeErr = errors.Join(closeErr, l.Close())
		}
		if closeErr != nil {
			return 0, fmt.Errorf("migration loopback port release: %w", closeErr)
		}
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		if lastErr == nil {
			return port, nil
		}
	}
	return 0, fmt.Errorf("no free migration loopback port block: %w", lastErr)
}

// Linux parent-death signals are tied to the creating OS thread, not
// merely the process. Keep that exact thread alive until Wait returns.
func startMigrationChild(cmd *exec.Cmd) (<-chan error, error) {
	started := make(chan error, 1)
	waited := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		defer close(waited)
		err := cmd.Start()
		started <- err
		if err == nil {
			waited <- cmd.Wait()
		}
	}()
	return waited, <-started
}

func lockMigrationRoot(path string) (*os.File, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err == nil {
		err = sameMigrationRoot(path, info)
	}
	if err == nil {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	}
	if err != nil {
		f.Close()
		return nil, fmt.Errorf("migration root lock: %w", err)
	}
	return f, nil
}

func sameMigrationRoot(path string, expected os.FileInfo) error {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if resolved != path || !info.IsDir() || !os.SameFile(info, expected) {
		return errors.New("migration data root identity changed")
	}
	return nil
}

func (r *MigrationSearchRuntime) alive() error {
	if err := r.lifetime.Err(); err != nil {
		return fmt.Errorf("migration lifetime ended: %w", err)
	}
	select {
	case <-r.stop:
		return errors.New("migration runtime closing")
	case <-r.childDone:
		return errors.New("migration child exited")
	default:
		return nil
	}
}

func (r *MigrationSearchRuntime) observe(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := r.alive(); err != nil {
		return err
	}
	if err := sameMigrationRoot(r.target.DataRoot, r.rootInfo); err != nil {
		return err
	}
	if err := sameMigrationRoot(r.baselinePath, r.baselineInfo); err != nil {
		return err
	}
	if err := r.crashFence.verify(); err != nil {
		return err
	}
	if err := verifyMigrationInheritedLocks(r.cmd.Process.Pid, r.baselineInfo, r.rootInfo); err != nil {
		return err
	}
	checkStart := func() error {
		start, err := migrationProcessStart(r.cmd.Process.Pid)
		if err != nil {
			return err
		}
		if start != r.startTime {
			return errors.New("migration process start identity changed")
		}
		return nil
	}
	if err := checkStart(); err != nil {
		return err
	}
	if err := verifyMigrationProcessIdentity(ctx, r.cmd.Process.Pid, r.target.BinarySHA256, r.cmd.Args, r.port); err != nil {
		return err
	}
	if err := checkStart(); err != nil {
		return err
	}
	if err := sameMigrationRoot(r.target.DataRoot, r.rootInfo); err != nil {
		return err
	}
	return r.alive()
}

func (r *MigrationSearchRuntime) guard(ctx context.Context, target MigrationRuntimeTarget, endpoint string) error {
	if target != r.target || endpoint != r.endpoint {
		return errors.New("migration runtime target mismatch")
	}
	return r.observe(ctx)
}

func (r *MigrationSearchRuntime) awaitReady(ctx context.Context) error {
	client := &http.Client{Transport: &http.Transport{}, Timeout: time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer client.CloseIdleConnections()
	timer := time.NewTicker(100 * time.Millisecond)
	defer timer.Stop()
	for {
		if err := r.alive(); err != nil {
			return err
		}
		// A port response alone is not readiness; do not contact a foreign
		// listener if the child's identity cannot yet be established.
		observation := r.observe(ctx)
		if observation == nil {
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.endpoint+"/", nil)
			if err != nil {
				return err
			}
			if resp, err := client.Do(req); err == nil {
				resp.Body.Close()
				if resp.StatusCode == http.StatusOK {
					return r.observe(ctx)
				}
			}
		}
		select {
		case <-r.childDone:
			return errors.New("migration child exited before readiness")
		case <-r.stop:
			return errors.New("migration runtime closed before readiness")
		case <-ctx.Done():
			return fmt.Errorf("migration readiness: %w", errors.Join(ctx.Err(), observation))
		case <-timer.C:
		}
	}
}

func (r *MigrationSearchRuntime) signalStop() { r.stopOnce.Do(func() { close(r.stop) }) }

func (r *MigrationSearchRuntime) fence() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.session != nil {
		r.session.Close()
	}
	r.signalStop()
}

func (r *MigrationSearchRuntime) supervise(cleanup func(bool) error) {
	var cause error
	select {
	case <-r.stop:
	case <-r.lifetime.Done():
	case <-r.childDone:
		cause = errors.New("migration child exited without requested shutdown")
	}
	r.fence()
	select {
	case <-r.childDone:
		cause = errors.Join(cause, errors.New("child already exited before shutdown signal"))
	default:
		if err := r.cmd.Process.Signal(syscall.SIGTERM); err != nil {
			cause = errors.Join(cause, err)
		}
		timer := time.NewTimer(migrationStopTimeout)
		select {
		case <-r.childDone:
		case <-timer.C:
			cause = errors.Join(cause, errors.New("migration graceful shutdown timed out"))
			if err := r.cmd.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
				cause = errors.Join(cause, err)
			}
			<-r.childDone
		}
		timer.Stop()
	}
	clean := cause == nil && r.waitErr == nil
	if !clean {
		cause = errors.Join(cause, ErrMigrationRuntimeRecoveryRequired)
	}
	r.closeErr = errors.Join(cause, r.waitErr, cleanup(clean))
	close(r.done)
}

// Service returns only the guarded read service; its retained references
// become not-ready on shutdown. No raw endpoint or Manager is exposed.
func (r *MigrationSearchRuntime) Service() *WorkspaceSearchService {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.session.Service()
}

// Done closes only after the owned child is reaped and locks released.
func (r *MigrationSearchRuntime) Done() <-chan struct{} { return r.done }

// Close fences before requesting shutdown and returns any cleanup failure.
func (r *MigrationSearchRuntime) Close() error {
	r.fence()
	<-r.done
	return r.closeErr
}
