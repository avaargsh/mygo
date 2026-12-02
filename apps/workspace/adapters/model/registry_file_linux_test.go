//go:build linux

package model

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestProviderRegistryRejectsNamedPipe(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "providers.json")
	if err := syscall.Mkfifo(path, 0600); err != nil {
		t.Fatal(err)
	}
	store := WorkspaceProviderStore{Directory: dir}
	if r, err := store.Load(); err == nil || r != nil {
		t.Fatal("named pipe accepted as a provider registry")
	}
	if _, err := store.Put(fixtureProfiles()[0], true); err == nil {
		t.Fatal("named pipe overwritten")
	}
	r, err := NewProviderRegistry(fixtureProfiles()[:1], fixtureProfiles()[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := SaveProviderRegistry(path, r); err == nil {
		t.Fatal("direct save replaced named pipe")
	}
	info, err := os.Lstat(path)
	if err != nil || info.Mode()&os.ModeNamedPipe == 0 {
		t.Fatal("rejected operation did not preserve named pipe")
	}
}
