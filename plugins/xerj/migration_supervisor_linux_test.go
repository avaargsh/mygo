package xerj

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Reserve actual contiguous loopback ports; the test controls only which
// base listener the OS's ephemeral allocation returns.
func migrationPortFixture(t *testing.T) (int, [3]net.Listener) {
	t.Helper()
	for base := 23000; base < 26000; base += 3 {
		var block [3]net.Listener
		for delta := range block {
			l, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", base+delta))
			if err != nil {
				break
			}
			block[delta] = l
		}
		if block[2] != nil {
			t.Cleanup(func() {
				for _, l := range block {
					l.Close()
				}
			})
			return base, block
		}
		for _, l := range block {
			if l != nil {
				l.Close()
			}
		}
	}
	t.Fatal("no isolated fixture port block")
	return 0, [3]net.Listener{}
}

func TestMigrationLoopbackPortRejectsCompanionCollision(t *testing.T) {
	for _, delta := range []int{1, 2} {
		t.Run(fmt.Sprintf("occupied-plus-%d", delta), func(t *testing.T) {
			blockedPort, blocked := migrationPortFixture(t)
			freePort, free := migrationPortFixture(t)
			for i := 1; i < 3; i++ {
				if i != delta {
					blocked[i].Close()
				}
				free[i].Close()
			}
			var lc net.ListenConfig
			bases := []net.Listener{blocked[0], free[0]}
			calls := 0
			listen := func(ctx context.Context, network, address string) (net.Listener, error) {
				if address == "127.0.0.1:0" {
					if calls == len(bases) {
						t.Fatal("unexpected further base allocation")
					}
					l := bases[calls]
					calls++
					return l, nil
				}
				return lc.Listen(ctx, network, address)
			}
			got, err := migrationLoopbackPort(context.Background(), listen)
			if err != nil || got != freePort || calls != 2 {
				t.Fatalf("block selection = %d (%d attempts), %v; want %d", got, calls, err, freePort)
			}
			for _, port := range []int{blockedPort, freePort, freePort + 1, freePort + 2} {
				l, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", port))
				if err != nil {
					t.Fatalf("probe listener leaked at %d: %v", port, err)
				}
				l.Close()
			}
			if l, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", blockedPort+delta)); err == nil {
				l.Close()
				t.Fatal("foreign listener was released")
			}
		})
	}
}

func TestMigrationLoopbackPortExhausted(t *testing.T) {
	base, block := migrationPortFixture(t)
	block[0].Close()
	block[2].Close()
	var lc net.ListenConfig
	calls := 0
	listen := func(ctx context.Context, network, address string) (net.Listener, error) {
		if address == "127.0.0.1:0" {
			calls++
			address = fmt.Sprintf("127.0.0.1:%d", base)
		}
		return lc.Listen(ctx, network, address)
	}
	got, err := migrationLoopbackPort(context.Background(), listen)
	if got != 0 || err == nil || !strings.Contains(err.Error(), "no free migration loopback port block") || calls != 40 {
		t.Fatalf("exhausted port block = %d (%d attempts), %v", got, calls, err)
	}
	l, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", base))
	if err != nil {
		t.Fatalf("exhausted port probe leaked base listener: %v", err)
	}
	l.Close()
}

func TestMigrationLoopbackPortCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	got, err := migrationLoopbackPort(ctx, func(context.Context, string, string) (net.Listener, error) {
		t.Fatal("canceled port probe attempted allocation")
		return nil, nil
	})
	if got != 0 || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled port probe = %d, %v", got, err)
	}
}

func TestMigrationSupervisorRejectsBeforeLaunch(t *testing.T) {
	if runtime.GOARCH != "amd64" {
		t.Skip("pinned amd64 runtime")
	}
	for _, name := range []string{"wrong-binary", "canceled", "nil-context", "tree-drift", "journal-drift", "root-lock", "baseline-lock"} {
		t.Run(name, func(t *testing.T) {
			f := newMigrationSearchFixture(t)
			a := f.prepare(t)
			copyA := *a
			ctx := context.Background()
			binary, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			want := "binary SHA-256 mismatch"
			switch name {
			case "canceled":
				c, cancel := context.WithCancel(ctx)
				cancel()
				ctx = c
				want = "context canceled"
			case "nil-context":
				ctx = nil
				want = "lifetime context"
			case "tree-drift":
				if err := os.WriteFile(filepath.Join(f.p.CandidateData, "drift"), []byte("drift"), 0600); err != nil {
					t.Fatal(err)
				}
				want = "runtime target tree identity mismatch"
			case "journal-drift":
				if err := os.Remove(f.j.path); err != nil {
					t.Fatal(err)
				}
				want = "journal"
			case "root-lock", "baseline-lock":
				path := f.p.CandidateData
				if name == "baseline-lock" {
					path = f.p.BaselineData
				}
				lock, err := lockMigrationRoot(path)
				if err != nil {
					t.Fatal(err)
				}
				defer lock.Close()
				want = "migration root lock"
			}
			if r, err := StartMigrationSearchRuntime(ctx, a, binary); r != nil || err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("want %q got %v", want, err)
			}
			if r, err := StartMigrationSearchRuntime(context.Background(), &copyA, binary); r != nil || err == nil || !strings.Contains(err.Error(), "already consumed") {
				t.Fatalf("copied replay: %v", err)
			}
			path, err := migrationFencePath(f.p, f.j.path)
			if err != nil {
				t.Fatal(err)
			}
			if err = migrationFenceAbsent(path); err != nil {
				t.Fatal(err)
			}
			// A failure must release all locks except the one held by this test.
			for _, root := range []string{f.p.BaselineData, f.p.CandidateData} {
				if name == "root-lock" && root == f.p.CandidateData || name == "baseline-lock" && root == f.p.BaselineData {
					continue
				}
				lock, err := lockMigrationRoot(root)
				if err != nil {
					t.Fatal(err)
				}
				lock.Close()
			}
		})
	}
}

func TestMigrationProcessStartIdentity(t *testing.T) {
	start, err := migrationProcessStart(os.Getpid())
	if err != nil || start == "" {
		t.Fatalf("self starttime: %v", err)
	}
	// Synthetic stat with ')' and spaces in comm; starttime is field 22.
	valid := "123 (name with ) bracket) S" + strings.Repeat(" 0", 18) + " 101 0"
	if got, err := parseMigrationProcessStart([]byte(valid)); err != nil || got != "101" {
		t.Fatalf("parse %q: %v", got, err)
	}
	for _, bad := range []string{"", "1 (x) S 0", strings.Replace(valid, " S", " Z", 1), strings.Replace(valid, " 101", " 0", 1), strings.Replace(valid, " 101", " nope", 1)} {
		if got, err := parseMigrationProcessStart([]byte(bad)); err == nil || got != "" {
			t.Fatalf("invalid stat accepted: %q %v", got, err)
		}
	}
}

func TestMigrationCrashFenceRecovery(t *testing.T) {
	if runtime.GOARCH != "amd64" {
		t.Skip("pinned amd64 runtime")
	}
	for _, name := range []string{"exact", "wrong-choice", "wrong-receipt", "busy", "tree-drift", "record-drift", "root-replaced", "work-alias", "partial-fence"} {
		t.Run(name, func(t *testing.T) {
			f := newMigrationSearchFixture(t)
			a := f.prepare(t)
			ctx := context.Background()
			path, err := migrationFencePath(f.p, f.j.path)
			if err != nil {
				t.Fatal(err)
			}
			baseline, err := os.Stat(f.p.BaselineData)
			if err != nil {
				t.Fatal(err)
			}
			root, err := os.Stat(f.p.CandidateData)
			if err != nil {
				t.Fatal(err)
			}
			raw, err := os.ReadFile(f.j.path)
			if err != nil {
				t.Fatal(err)
			}
			if name == "partial-fence" {
				if err = os.Mkdir(path, 0700); err != nil {
					t.Fatal(err)
				}
			} else if _, err = createMigrationCrashFence(path, a.target, baseline, root); err != nil {
				t.Fatal(err)
			}
			if err = f.j.CheckMigrationRuntimeFence(f.id, f.p, f.receipt); !errors.Is(err, ErrMigrationRuntimeRecoveryRequired) {
				t.Fatalf("check: %v", err)
			}
			binary, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			if r, err := StartMigrationSearchRuntime(ctx, a, binary); r != nil || !errors.Is(err, ErrMigrationRuntimeRecoveryRequired) {
				t.Fatalf("fence bypass: %v", err)
			}
			choice, receipt := MigrationRuntimeCandidate, f.receipt
			switch name {
			case "wrong-choice":
				choice = MigrationRuntimeRollback
			case "wrong-receipt":
				receipt = strings.Repeat("0", 64)
			case "busy":
				lock, e := lockMigrationRoot(f.p.CandidateData)
				if e != nil {
					t.Fatal(e)
				}
				defer lock.Close()
			case "tree-drift":
				if err = os.WriteFile(filepath.Join(f.p.CandidateData, "drift"), []byte("drift"), 0600); err != nil {
					t.Fatal(err)
				}
			case "record-drift":
				if err = os.WriteFile(filepath.Join(path, "record.json"), []byte("{}"), 0600); err != nil {
					t.Fatal(err)
				}
			case "root-replaced":
				old := f.p.CandidateData + ".old"
				if err = os.Rename(f.p.CandidateData, old); err != nil {
					t.Fatal(err)
				}
				if err = os.Mkdir(f.p.CandidateData, 0700); err != nil {
					t.Fatal(err)
				}
				if err = copyMigrationTree(ctx, old, f.p.CandidateData); err != nil {
					t.Fatal(err)
				}
			case "work-alias":
				if err = os.Remove(filepath.Join(path, "work")); err != nil {
					t.Fatal(err)
				}
				if err = os.Symlink(f.p.CandidateData, filepath.Join(path, "work")); err != nil {
					t.Fatal(err)
				}
			}
			err = f.j.RecoverMigrationRuntimeFence(ctx, f.id, f.p, receipt, choice)
			if name == "exact" {
				if err != nil {
					t.Fatal(err)
				}
				if err = migrationFenceAbsent(path); err != nil {
					t.Fatal(err)
				}
				if err = f.j.CheckMigrationRuntimeFence(f.id, f.p, f.receipt); err != nil {
					t.Fatal(err)
				}
			} else {
				if err == nil {
					t.Fatal("unsafe recovery accepted")
				}
				if _, err = os.Lstat(path); err != nil {
					t.Fatalf("rejected recovery removed fence: %v", err)
				}
				if _, err = os.Stat(f.p.CandidateData); err != nil {
					t.Fatal("rejected recovery removed data")
				}
			}
			after, err := os.ReadFile(f.j.path)
			if err != nil || string(after) != string(raw) {
				t.Fatal("recovery mutated historical journal")
			}
		})
	}
}
