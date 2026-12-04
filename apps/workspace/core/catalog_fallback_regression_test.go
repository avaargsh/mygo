package core

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWorkspaceCatalogFallbackSurvivesFailedSelection(t *testing.T) {
	root := t.TempDir()
	catalog, err := OpenWorkspaceCatalog(root)
	if err != nil {
		t.Fatal(err)
	}
	profile, err := catalog.Create("Research")
	if err != nil {
		t.Fatal(err)
	}
	if err := catalog.Select(profile.ID); err != nil {
		t.Fatal(err)
	}
	dir, err := catalog.Directory(profile.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(dir, dir+".backup"); err != nil {
		t.Fatal(err)
	}
	selection := filepath.Join(root, "active-workspace.json")
	original, err := os.ReadFile(selection)
	if err != nil {
		t.Fatal(err)
	}
	fallback, err := OpenWorkspaceCatalog(root)
	if err != nil {
		t.Fatal(err)
	}
	if fallback.Active().ID != DefaultWorkspaceID || !fallback.MissingSavedWorkspace() {
		t.Fatal("missing workspace did not fall back to Default")
	}
	if got, err := os.ReadFile(selection); err != nil || string(got) != string(original) {
		t.Fatalf("fallback changed the saved selection: %q, %v", got, err)
	}

	// Replace the selection file with a directory to force an actual write
	// failure even when the test is running with elevated privileges.
	if err := os.Rename(selection, selection+".backup"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(selection, 0700); err != nil {
		t.Fatal(err)
	}
	if err := fallback.Select(DefaultWorkspaceID); err == nil {
		t.Fatal("explicit Default selection succeeded despite failed write")
	}
	if fallback.Active().ID != DefaultWorkspaceID || !fallback.MissingSavedWorkspace() {
		t.Fatal("failed write cleared the fallback state")
	}
	if err := os.Remove(selection); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(selection+".backup", selection); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(dir+".backup", dir); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenWorkspaceCatalog(root)
	if err != nil {
		t.Fatal(err)
	}
	if reopened.Active() != profile || reopened.MissingSavedWorkspace() {
		t.Fatal("original workspace did not reopen after restoration")
	}
}
