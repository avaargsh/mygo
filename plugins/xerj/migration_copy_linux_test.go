package xerj

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func copyFixture(t *testing.T) (OfflineMigrationPlan, string) {
	t.Helper()
	p := migrationPlanFixture(t)
	if err := os.Mkdir(filepath.Join(p.BaselineData, "empty"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(p.BaselineData, "nested"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p.BaselineData, "nested", "data"), []byte("copy bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	h, err := FingerprintOfflineMigrationTree(context.Background(), p.BaselineData)
	if err != nil {
		t.Fatal(err)
	}
	return p, h
}

func assertEmptyCopyTarget(t *testing.T, target string) {
	t.Helper()
	entries, err := os.ReadDir(target)
	if err != nil || len(entries) != 0 {
		t.Fatalf("target not preserved empty: %v %v", entries, err)
	}
	stages, err := filepath.Glob(filepath.Join(filepath.Dir(target), ".xerj-copy-*"))
	if err != nil || len(stages) != 0 {
		t.Fatalf("staging residue: %v %v", stages, err)
	}
}

func TestOfflineCopyCandidateAndRollback(t *testing.T) {
	p, h := copyFixture(t)
	ctx := context.Background()
	for _, target := range []string{p.CandidateData, p.RollbackData} {
		got, err := CopyOfflineMigrationSnapshot(ctx, p.BaselineData, target, h)
		if err != nil || got != h {
			t.Fatalf("copy %q %v", got, err)
		}
		got, err = FingerprintOfflineMigrationTree(ctx, target)
		if err != nil || got != h {
			t.Fatalf("target identity %q %v", got, err)
		}
	}
	if err := os.WriteFile(filepath.Join(p.CandidateData, "fixture"), []byte("candidate changed"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, root := range []string{p.BaselineData, p.RollbackData} {
		got, err := FingerprintOfflineMigrationTree(ctx, root)
		if err != nil || got != h {
			t.Fatalf("independent tree changed %q %v", got, err)
		}
	}
}

func TestOfflineCopyRejectsUnsafeInputs(t *testing.T) {
	for _, name := range []string{"wrong-digest", "malformed-digest", "same-root", "nested-target", "source-within-target", "missing-target", "nonempty-target", "target-alias", "source-symlink-entry", "canceled", "nil-context"} {
		t.Run(name, func(t *testing.T) {
			p, h := copyFixture(t)
			ctx := context.Background()
			src, dst := p.BaselineData, p.CandidateData
			switch name {
			case "wrong-digest":
				h = strings.Repeat("0", 64)
			case "malformed-digest":
				h = "bad"
			case "same-root":
				dst = src
			case "nested-target":
				dst = filepath.Join(src, "empty")
			case "source-within-target":
				dst = filepath.Dir(src)
			case "missing-target":
				dst = filepath.Join(dst, "missing")
			case "nonempty-target":
				if err := os.WriteFile(filepath.Join(dst, "keep"), []byte("keep"), 0600); err != nil {
					t.Fatal(err)
				}
			case "target-alias":
				dst = filepath.Join(filepath.Dir(dst), "alias")
				if err := os.Symlink(p.CandidateData, dst); err != nil {
					t.Fatal(err)
				}
			case "source-symlink-entry":
				if err := os.Symlink(filepath.Join(src, "fixture"), filepath.Join(src, "link")); err != nil {
					t.Fatal(err)
				}
			case "canceled":
				c, cancel := context.WithCancel(ctx)
				cancel()
				ctx = c
			case "nil-context":
				ctx = nil
			}
			if got, err := CopyOfflineMigrationSnapshot(ctx, src, dst, h); err == nil || got != "" {
				t.Fatalf("unsafe copy accepted %q %v", got, err)
			}
			if name == "nonempty-target" {
				b, err := os.ReadFile(filepath.Join(p.CandidateData, "keep"))
				if err != nil || string(b) != "keep" {
					t.Fatal("existing bytes lost")
				}
			} else {
				assertEmptyCopyTarget(t, p.CandidateData)
			}
		})
	}
}

// Trigger cancellation only after a real destination file has been opened in
// the private stage. No sleeps or timing-dependent worker coordination.
type cancelDuringCopy struct {
	context.Context
	parent string
}

func (c cancelDuringCopy) Err() error {
	matches, _ := filepath.Glob(filepath.Join(c.parent, ".xerj-copy-*", "fixture"))
	if len(matches) > 0 {
		return context.Canceled
	}
	return c.Context.Err()
}
func TestOfflineCopyCleansPartialStage(t *testing.T) {
	p, h := copyFixture(t)
	ctx := cancelDuringCopy{Context: context.Background(), parent: filepath.Dir(p.CandidateData)}
	got, err := CopyOfflineMigrationSnapshot(ctx, p.BaselineData, p.CandidateData, h)
	if !errors.Is(err, context.Canceled) || got != "" {
		t.Fatalf("expected cancellation %q %v", got, err)
	}
	assertEmptyCopyTarget(t, p.CandidateData)
	actual, err := FingerprintOfflineMigrationTree(context.Background(), p.BaselineData)
	if err != nil || actual != h {
		t.Fatalf("source changed %q %v", actual, err)
	}
}
