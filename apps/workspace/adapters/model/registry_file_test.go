package model

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestProviderRegistryRejectsLinkedWorkspaceFile(t *testing.T) {
	p, q := fixtureProfiles()[0], fixtureProfiles()[1]
	for _, tc := range []struct {
		name string
		run  func(WorkspaceProviderStore, string, *ProviderRegistry) error
	}{
		{"direct load", func(_ WorkspaceProviderStore, dst string, _ *ProviderRegistry) error {
			_, err := LoadProviderRegistry(dst)
			return err
		}},
		{"workspace load", func(s WorkspaceProviderStore, _ string, _ *ProviderRegistry) error { _, err := s.Load(); return err }},
		{"put", func(s WorkspaceProviderStore, _ string, _ *ProviderRegistry) error {
			_, err := s.Put(q, true)
			return err
		}},
		{"set default", func(s WorkspaceProviderStore, _ string, _ *ProviderRegistry) error {
			_, err := s.SetDefault(p.ID)
			return err
		}},
		{"remove", func(s WorkspaceProviderStore, _ string, _ *ProviderRegistry) error {
			_, err := s.Remove(p.ID)
			return err
		}},
		{"direct save", func(_ WorkspaceProviderStore, dst string, r *ProviderRegistry) error {
			return SaveProviderRegistry(dst, r)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, b := t.TempDir(), t.TempDir()
			storeA := WorkspaceProviderStore{Directory: a}
			storeB := WorkspaceProviderStore{Directory: b}
			r, err := storeB.Put(p, true)
			if err != nil {
				t.Fatal(err)
			}
			src, dst := filepath.Join(b, "providers.json"), filepath.Join(a, "providers.json")
			before, err := os.ReadFile(src)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(src, dst); err != nil {
				if runtime.GOOS == "windows" {
					t.Skipf("symlinks unavailable: %v", err)
				}
				t.Fatal(err)
			}
			if err := tc.run(storeA, dst, r); err == nil {
				t.Error("accepted a registry linked to another workspace")
			}
			if got, err := os.Readlink(dst); err != nil || got != src {
				t.Error("rejected operation replaced registry link")
			}
			if after, err := os.ReadFile(src); err != nil || !bytes.Equal(after, before) {
				t.Error("linked workspace registry changed")
			}
		})
	}
}

func TestProviderRegistryRejectsDirectoryFile(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "providers.json")
	if err := os.Mkdir(p, 0700); err != nil {
		t.Fatal(err)
	}
	if r, err := (WorkspaceProviderStore{Directory: dir}).Load(); err == nil || r != nil {
		t.Fatal("non-regular provider registry accepted")
	}
}
