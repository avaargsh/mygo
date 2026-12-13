package xerj

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestOfflineMigrationFingerprintFormat(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "empty"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "z"), []byte("payload"), 0600); err != nil {
		t.Fatal(err)
	}
	fileHash := sha256.Sum256([]byte("payload"))
	want := fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("dir %q\ndir %q\nfile %q %x\n", ".", "empty", "z", fileHash))))
	got, err := FingerprintOfflineMigrationTree(context.Background(), root)
	if err != nil || got != want {
		t.Fatalf("got %q want %q err %v", got, want, err)
	}
	if err := os.Rename(filepath.Join(root, "z"), filepath.Join(root, "a")); err != nil {
		t.Fatal(err)
	}
	changed, err := FingerprintOfflineMigrationTree(context.Background(), root)
	if err != nil || changed == got {
		t.Fatalf("rename not detected: %q %v", changed, err)
	}
}

func TestOfflineMigrationTreeRejectsInvalidScope(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "file")
	if err := os.WriteFile(file, []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, tc := range []struct {
		name string
		ctx  context.Context
		path string
	}{
		{"nil-context", nil, root}, {"canceled", ctx, root}, {"relative", context.Background(), "relative"}, {"file-root", context.Background(), file}, {"missing-root", context.Background(), filepath.Join(root, "missing")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := FingerprintOfflineMigrationTree(tc.ctx, tc.path)
			if err == nil || got != "" {
				t.Fatalf("invalid scope accepted %q %v", got, err)
			}
		})
	}
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(root, alias); err != nil {
		t.Fatal(err)
	}
	if got, err := FingerprintOfflineMigrationTree(context.Background(), alias); err == nil || got != "" {
		t.Fatalf("root symlink accepted %q %v", got, err)
	}
	if err := os.Symlink(file, filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	if got, err := FingerprintOfflineMigrationTree(context.Background(), root); err == nil || got != "" {
		t.Fatalf("nested symlink accepted %q %v", got, err)
	}
}

func TestOfflineMigrationExpectedTrees(t *testing.T) {
	p := migrationPlanFixture(t)
	ctx := context.Background()
	baseline, err := FingerprintOfflineMigrationTree(ctx, p.BaselineData)
	if err != nil {
		t.Fatal(err)
	}
	corpus, err := FingerprintOfflineMigrationTree(ctx, p.Corpus)
	if err != nil {
		t.Fatal(err)
	}
	if err := verifyMigrationTrees(ctx, p, baseline, corpus); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name         string
		base, corpus string
	}{
		{"invalid-digest", "bad", corpus}, {"wrong-baseline", fmt.Sprintf("%064x", 1), corpus}, {"wrong-corpus", baseline, fmt.Sprintf("%064x", 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := verifyMigrationTrees(ctx, p, tc.base, tc.corpus); err == nil {
				t.Fatal("mismatched evidence accepted")
			}
		})
	}
	if err := os.WriteFile(filepath.Join(p.BaselineData, "fixture"), []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := verifyMigrationTrees(ctx, p, baseline, corpus); err == nil {
		t.Fatal("baseline drift accepted")
	}
	if err := os.WriteFile(filepath.Join(p.BaselineData, "fixture"), []byte("unchanged"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(p.Corpus, "new-empty-dir"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := verifyMigrationTrees(ctx, p, baseline, corpus); err == nil {
		t.Fatal("corpus drift accepted")
	}
}

func TestOfflineMigrationRejectsUnpinnedBinary(t *testing.T) {
	p := migrationPlanFixture(t)
	ctx := context.Background()
	baseline, err := FingerprintOfflineMigrationTree(ctx, p.BaselineData)
	if err != nil {
		t.Fatal(err)
	}
	corpus, err := FingerprintOfflineMigrationTree(ctx, p.Corpus)
	if err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(t.TempDir(), "xerj")
	data := []byte("fixture, not a real XERJ binary")
	if err := os.WriteFile(binary, data, 0700); err != nil {
		t.Fatal(err)
	}
	if got, err := VerifyOfflineMigrationInputs(ctx, p, binary, binary, baseline, corpus); err == nil || got != (OfflineMigrationEvidence{}) {
		t.Fatalf("unpinned binary accepted %+v %v", got, err)
	}
	if got, err := verifyExecutable(binary, fmt.Sprintf("%x", sha256.Sum256(data))); err != nil || got != binary {
		t.Fatalf("shared executable verifier failed: %q %v", got, err)
	}
	if err := os.WriteFile(binary, []byte("modified"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := verifyExecutable(binary, fmt.Sprintf("%x", sha256.Sum256(data))); err == nil {
		t.Fatal("binary drift accepted")
	}
}
