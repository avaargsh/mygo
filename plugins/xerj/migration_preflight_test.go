package xerj

import (
	"os"
	"path/filepath"
	"testing"
)

func migrationPlanFixture(t *testing.T) OfflineMigrationPlan {
	t.Helper()
	root := t.TempDir()
	p := OfflineMigrationPlan{
		FromVersion: "v1.0.0-rc.103", FromSHA256: "925eb8ea41c37e26a69b60e862c1cb20476de730015a1defef0795e2da9b80e2",
		ToVersion: "v1.0.0-rc.105", ToSHA256: "78175bbee92c44be38634b3ec86da6fcb4efb532cdf00d96a5f8fcdd3c9f0921",
		BaselineData: filepath.Join(root, "baseline"), CandidateData: filepath.Join(root, "candidate"),
		RollbackData: filepath.Join(root, "rollback"), Corpus: filepath.Join(root, "corpus"),
		LegacyPrefix: "oldindex", FreshPrefix: "newindex",
	}
	for _, dir := range []string{p.BaselineData, p.CandidateData, p.RollbackData, p.Corpus} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, dir := range []string{p.BaselineData, p.Corpus} {
		if err := os.WriteFile(filepath.Join(dir, "fixture"), []byte("unchanged"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return p
}

func TestOfflineMigrationPlanAcceptsIsolatedRoots(t *testing.T) {
	p := migrationPlanFixture(t)
	got, err := CheckOfflineMigrationPlan(p)
	if err != nil || got != p {
		t.Fatalf("plan=%+v err=%v", got, err)
	}
	for _, dir := range []string{p.BaselineData, p.Corpus} {
		b, err := os.ReadFile(filepath.Join(dir, "fixture"))
		if err != nil || string(b) != "unchanged" {
			t.Fatalf("source changed: %q %v", b, err)
		}
	}
	for _, dir := range []string{p.CandidateData, p.RollbackData} {
		entries, err := os.ReadDir(dir)
		if err != nil || len(entries) != 0 {
			t.Fatalf("target changed: %v %v", entries, err)
		}
	}
}

func TestOfflineMigrationPlanRejectsUnsafeInputs(t *testing.T) {
	cases := []struct {
		name   string
		change func(*testing.T, *OfflineMigrationPlan)
	}{
		{"same-prefix", func(t *testing.T, p *OfflineMigrationPlan) { p.FreshPrefix = p.LegacyPrefix }},
		{"invalid-prefix", func(t *testing.T, p *OfflineMigrationPlan) { p.FreshPrefix = "new-index" }},
		{"reverse-version", func(t *testing.T, p *OfflineMigrationPlan) { p.FromVersion, p.ToVersion = p.ToVersion, p.FromVersion }},
		{"wrong-binary-pin", func(t *testing.T, p *OfflineMigrationPlan) { p.ToSHA256 = p.FromSHA256 }},
		{"candidate-is-baseline", func(t *testing.T, p *OfflineMigrationPlan) { p.CandidateData = p.BaselineData }},
		{"rollback-is-candidate", func(t *testing.T, p *OfflineMigrationPlan) { p.RollbackData = p.CandidateData }},
		{"corpus-is-baseline", func(t *testing.T, p *OfflineMigrationPlan) { p.Corpus = p.BaselineData }},
		{"nested-target", func(t *testing.T, p *OfflineMigrationPlan) {
			p.CandidateData = filepath.Join(p.BaselineData, "nested")
			if err := os.Mkdir(p.CandidateData, 0700); err != nil {
				t.Fatal(err)
			}
		}},
		{"relative-target", func(t *testing.T, p *OfflineMigrationPlan) { p.CandidateData = "candidate" }},
		{"missing-target", func(t *testing.T, p *OfflineMigrationPlan) {
			p.CandidateData = filepath.Join(p.CandidateData, "missing")
		}},
		{"file-target", func(t *testing.T, p *OfflineMigrationPlan) {
			p.CandidateData = filepath.Join(p.BaselineData, "fixture")
		}},
		{"nonempty-candidate", func(t *testing.T, p *OfflineMigrationPlan) {
			if err := os.WriteFile(filepath.Join(p.CandidateData, "old"), []byte("data"), 0600); err != nil {
				t.Fatal(err)
			}
		}},
		{"nonempty-rollback", func(t *testing.T, p *OfflineMigrationPlan) {
			if err := os.WriteFile(filepath.Join(p.RollbackData, "old"), []byte("data"), 0600); err != nil {
				t.Fatal(err)
			}
		}},
		{"empty-baseline", func(t *testing.T, p *OfflineMigrationPlan) {
			if err := os.Remove(filepath.Join(p.BaselineData, "fixture")); err != nil {
				t.Fatal(err)
			}
		}},
		{"empty-corpus", func(t *testing.T, p *OfflineMigrationPlan) {
			if err := os.Remove(filepath.Join(p.Corpus, "fixture")); err != nil {
				t.Fatal(err)
			}
		}},
		{"symlink-alias", func(t *testing.T, p *OfflineMigrationPlan) {
			link := filepath.Join(filepath.Dir(p.CandidateData), "alias")
			if err := os.Symlink(p.RollbackData, link); err != nil {
				t.Fatal(err)
			}
			p.CandidateData = link
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := migrationPlanFixture(t)
			tc.change(t, &p)
			got, err := CheckOfflineMigrationPlan(p)
			if err == nil || got != (OfflineMigrationPlan{}) {
				t.Fatalf("unsafe plan accepted: %+v %v", got, err)
			}
		})
	}
}
