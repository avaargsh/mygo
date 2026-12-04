package model

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestWorkspaceProviderStoreIsolationAndDefaults(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	p, q := fixtureProfiles()[0], fixtureProfiles()[1]
	storeA, storeB := WorkspaceProviderStore{Directory: a}, WorkspaceProviderStore{Directory: b}
	r, err := storeA.Load()
	if err != nil || len(r.Profiles()) != 0 {
		t.Fatalf("fresh store: %v", err)
	}
	if _, err := storeA.Put(p, false); err == nil {
		t.Fatal("first profile silently became default")
	}
	if _, err := os.Stat(filepath.Join(a, "providers.json")); !os.IsNotExist(err) {
		t.Fatal("rejected first save wrote a file")
	}
	if _, err := storeA.Put(p, true); err != nil {
		t.Fatal(err)
	}
	if _, err := storeA.Put(q, false); err != nil {
		t.Fatal(err)
	}
	r, err = storeA.Load()
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := r.Default(); !ok || got != p {
		t.Fatal("adding profile changed default")
	}
	q.Name = "Updated remote"
	if _, err := storeA.Put(q, true); err != nil {
		t.Fatal(err)
	}
	r, err = storeA.Load()
	if err != nil || !reflect.DeepEqual(r.Profiles(), []ProviderProfile{p, q}) {
		t.Fatalf("update lost order or profile: %v", err)
	}
	if got, ok := r.Default(); !ok || got != q {
		t.Fatal("explicit default not saved")
	}
	if _, err := storeA.Remove(q.ID); err == nil {
		t.Fatal("default deleted while another profile exists")
	}
	if _, err := storeA.SetDefault(p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := storeA.Remove(q.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := storeA.Remove(p.ID); err != nil {
		t.Fatal(err)
	}
	r, err = storeA.Load()
	if err != nil || len(r.Profiles()) != 0 {
		t.Fatal("last removal did not create empty store")
	}
	if _, err := storeB.Put(q, true); err != nil {
		t.Fatal(err)
	}
	r, err = storeB.Load()
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := r.Default(); !ok || got != q {
		t.Fatal("workspace B default incorrect")
	}
	r, err = storeA.Load()
	if err != nil || len(r.Profiles()) != 0 {
		t.Fatal("workspace B modified workspace A")
	}
}

func TestWorkspaceProviderStorePreservesMalformedAndMissingDirectory(t *testing.T) {
	dir := t.TempDir()
	s := WorkspaceProviderStore{Directory: dir}
	p := fixtureProfiles()[0]
	path := filepath.Join(dir, "providers.json")
	bad := []byte(`{"version":99}`)
	if err := os.WriteFile(path, bad, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Load(); err == nil {
		t.Fatal("malformed store treated as empty")
	}
	if _, err := s.Put(p, true); err == nil {
		t.Fatal("malformed store overwritten")
	}
	if _, err := s.SetDefault(p.ID); err == nil {
		t.Fatal("malformed store updated")
	}
	if _, err := s.Remove(p.ID); err == nil {
		t.Fatal("malformed store removed")
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, bad) {
		t.Fatal("malformed file changed")
	}
	if _, err := (WorkspaceProviderStore{Directory: filepath.Join(dir, "missing")}).Load(); err == nil {
		t.Fatal("missing workspace treated as empty")
	}
	if _, err := (WorkspaceProviderStore{}).Load(); err == nil {
		t.Fatal("empty path accepted")
	}
}

func TestWorkspaceProviderStoreRejectedMutationIsAtomic(t *testing.T) {
	dir := t.TempDir()
	s := WorkspaceProviderStore{Directory: dir}
	p := fixtureProfiles()[0]
	if _, err := s.Put(p, true); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "providers.json")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	p.Endpoint = "http://127.0.0.1:0/v1/chat/completions"
	if _, err := s.Put(p, true); err == nil {
		t.Fatal("invalid endpoint saved")
	}
	if _, err := s.SetDefault("missing"); err == nil {
		t.Fatal("unknown default accepted")
	}
	if _, err := s.Remove("missing"); err == nil {
		t.Fatal("unknown removal accepted")
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("rejected mutation changed data")
	}
}
