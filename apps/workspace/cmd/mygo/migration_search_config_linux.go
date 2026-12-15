package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"syscall"

	"github.com/egoist/mygo/plugins/xerj"
)

// Explicit process-local input from a trusted operator. It is not an approval
// token and never gets persisted to the Workspace layout or Chat state.
type migrationSearchConfig struct {
	Version         int                               `json:"version"`
	Workspace       string                            `json:"workspace"`
	Journal         string                            `json:"journal"`
	Identity        xerj.MigrationIdentity            `json:"identity"`
	Plan            xerj.OfflineMigrationPlan         `json:"plan"`
	SelectionSHA256 string                            `json:"selection_sha256"`
	Choice          xerj.MigrationRuntimeChoice       `json:"choice"`
	Binary          string                            `json:"binary"`
	Expected        map[string]xerj.TextIndexVerifier `json:"expected"`
}

func readMigrationSearchConfig(path string) (migrationSearchConfig, error) {
	var cfg migrationSearchConfig
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		return cfg, errors.New("managed migration search requires Linux amd64")
	}
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return cfg, errors.New("canonical absolute migration config path required")
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return cfg, err
	}
	if resolved != path {
		return cfg, errors.New("migration config must not be a symlink")
	}
	info, err := os.Lstat(path)
	if err != nil {
		return cfg, err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || !ok || stat.Uid != uint32(os.Geteuid()) {
		return cfg, errors.New("migration config must be a private, owned regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		return cfg, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return cfg, errors.New("migration config identity changed")
	}
	raw, err := io.ReadAll(io.LimitReader(f, (64<<10)+1))
	if err != nil {
		return cfg, err
	}
	if len(raw) > 64<<10 {
		return cfg, errors.New("migration config too large")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err = d.Decode(&cfg); err != nil {
		return cfg, err
	}
	if err = d.Decode(new(any)); err != io.EOF {
		return cfg, errors.New("trailing migration config data")
	}
	if cfg.Version != 1 || cfg.Workspace == "" || !filepath.IsAbs(cfg.Journal) || !filepath.IsAbs(cfg.Binary) || (cfg.Choice != xerj.MigrationRuntimeCandidate && cfg.Choice != xerj.MigrationRuntimeRollback) || len(cfg.Expected) == 0 {
		return cfg, errors.New("invalid explicit migration config")
	}
	return cfg, nil
}

func configureMigrationSearch(h *workspaceHost, path string) error {
	cfg, err := readMigrationSearchConfig(path)
	if err != nil {
		return err
	}
	if cfg.Workspace != h.current.profile.ID {
		return errors.New("migration config workspace must match the active workspace")
	}
	if h.current.searchSession() != nil && h.current.searchSession().managed != nil {
		return errors.New("migration search already configured")
	}
	session, err := h.current.content.Open("search")
	if err != nil {
		return err
	}
	f := session.Value.(*searchSession)
	version, root := cfg.Plan.ToVersion, cfg.Plan.CandidateData
	if cfg.Choice == xerj.MigrationRuntimeRollback {
		version, root = cfg.Plan.FromVersion, cfg.Plan.RollbackData
	}
	f.stop()
	f.managed = &managedSearch{phase: managedAvailable, choice: cfg.Choice, version: version, root: root, launch: func(ctx context.Context) (managedSearchRun, error) {
		j, err := xerj.OpenSelectedMigrationJournal(cfg.Journal, cfg.Identity, cfg.SelectionSHA256)
		if err != nil {
			return managedSearchRun{}, err
		}
		if err := j.CheckMigrationRuntimeFence(cfg.Identity, cfg.Plan, cfg.SelectionSHA256); err != nil {
			return managedSearchRun{}, err
		}
		a, err := j.PrepareMigrationSearchActivation(ctx, cfg.Identity, cfg.Plan, cfg.SelectionSHA256, cfg.Choice, cfg.Workspace, cfg.Expected)
		if err != nil {
			return managedSearchRun{}, err
		}
		r, err := xerj.StartMigrationSearchRuntime(ctx, a, cfg.Binary)
		if err != nil {
			return managedSearchRun{}, err
		}
		return managedSearchRun{search: r.Service().Search, done: r.Done(), close: r.Close}, nil
	}}
	return nil
}

// Explicit cold reconciliation only. The operator independently proves
// shutdown and restores exact bytes; this never launches an engine.
func recoverMigrationSearchConfig(h *workspaceHost, path string) error {
	cfg, err := readMigrationSearchConfig(path)
	if err != nil {
		return err
	}
	if cfg.Workspace != h.current.profile.ID {
		return errors.New("migration config workspace must match the active workspace")
	}
	j, err := xerj.OpenSelectedMigrationJournal(cfg.Journal, cfg.Identity, cfg.SelectionSHA256)
	if err != nil {
		return err
	}
	return j.RecoverMigrationRuntimeFence(context.Background(), cfg.Identity, cfg.Plan, cfg.SelectionSHA256, cfg.Choice)
}
