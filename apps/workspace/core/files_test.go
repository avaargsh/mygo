package core

import (
	"fmt"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"
)

func TestFilesBrowseAndParent(t *testing.T) {
	root := fstest.MapFS{"docs/a.md": {Data: []byte("a")}, "readme.txt": {Data: []byte("hello")}}
	b, err := newFileBrowser(root, root.Open)
	if err != nil {
		t.Fatal(err)
	}
	if b.Path() != "." || len(b.Entries()) != 2 || b.Entries()[0].Name != "docs" {
		t.Fatal(b.Entries())
	}
	if err := b.Enter("docs"); err != nil {
		t.Fatal(err)
	}
	if b.Path() != "docs" || len(b.Entries()) != 1 || b.Entries()[0].Name != "a.md" {
		t.Fatal(b.Entries())
	}
	if err := b.Up(); err != nil || b.Path() != "." {
		t.Fatal(err)
	}
	if err := b.Up(); err != nil || b.Path() != "." {
		t.Fatal(err)
	}
}

func TestFilesRejectInvalidNavigation(t *testing.T) {
	root := fstest.MapFS{"docs/a": {}, "link": {Mode: fs.ModeSymlink}, "file": {}}
	b, err := newFileBrowser(root, root.Open)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"..", "/", "docs/a", "docs\\a", "file", "link", "missing", "."} {
		if err := b.Enter(name); err == nil || b.Path() != "." {
			t.Fatalf("accepted %q", name)
		}
	}
	copy := b.Entries()
	copy[0].Name = "modified"
	if b.Entries()[0].Name == "modified" {
		t.Fatal("entry alias")
	}
}

func TestFilesRefreshFailurePreservesSnapshot(t *testing.T) {
	root := fstest.MapFS{"docs/a": {}}
	b, err := newFileBrowser(root, root.Open)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Enter("docs"); err != nil {
		t.Fatal(err)
	}
	delete(root, "docs/a")
	if err := b.Refresh(); err == nil || b.Path() != "docs" || len(b.Entries()) != 1 {
		t.Fatal("failed refresh lost snapshot")
	}
}

func TestFilesReadBoundedRegularText(t *testing.T) {
	root := fstest.MapFS{
		"docs/readme.md": {Data: []byte("# MyGo")},
		"docs/large.txt": {Data: []byte("123456")},
	}
	b, err := newFileBrowser(root, root.Open)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Enter("docs"); err != nil {
		t.Fatal(err)
	}
	got, err := b.ReadFile("readme.md", 16)
	if err != nil || string(got) != "# MyGo" {
		t.Fatalf("read = %q, err = %v", got, err)
	}
	if _, err := b.ReadFile("large.txt", 5); err == nil {
		t.Fatal("oversized file was read")
	}
	if _, err := b.ReadFile("readme.md", 0); err == nil {
		t.Fatal("zero byte limit was accepted")
	}
	if _, err := b.ReadFile("readme.md", MaxFileReadBytes+1); err == nil {
		t.Fatal("caller exceeded the global preview limit")
	}
}

func TestFilesReadRejectsUnlistedPathsDirectoriesAndSymlinks(t *testing.T) {
	root := fstest.MapFS{
		"docs/readme.md": {Data: []byte("safe")},
		"docs/link":      {Mode: fs.ModeSymlink},
	}
	b, err := newFileBrowser(root, root.Open)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Enter("docs"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"..", "/", "docs/readme.md", "link", "missing"} {
		if _, err := b.ReadFile(name, 64); err == nil {
			t.Fatalf("read accepted %q", name)
		}
	}
	if err := b.Up(); err != nil {
		t.Fatal(err)
	}
	if _, err := b.ReadFile("docs", 64); err == nil {
		t.Fatal("directory was read as a file")
	}
}

func TestFilesReadRejectsChangedNonRegularEntry(t *testing.T) {
	root := fstest.MapFS{"file.txt": {Data: []byte("before")}}
	b, err := newFileBrowser(root, root.Open)
	if err != nil {
		t.Fatal(err)
	}
	root["file.txt"] = &fstest.MapFile{Mode: fs.ModeDir}
	if _, err := b.ReadFile("file.txt", 64); err == nil {
		t.Fatal("entry changed to directory but was still read")
	}
}

func TestFilesListingLimitPreservesSnapshot(t *testing.T) {
	root := fstest.MapFS{}
	for i := 4999; i >= 0; i-- {
		root[fmt.Sprintf("file-%04d", i)] = &fstest.MapFile{}
	}
	b, err := newFileBrowser(root, root.Open)
	if err != nil {
		t.Fatal(err)
	}
	entries := b.Entries()
	if len(entries) != 5000 || entries[0].Name != "file-0000" || entries[4999].Name != "file-4999" {
		t.Fatal("exact-limit listing was incomplete or unsorted")
	}
	root["file-5000"] = &fstest.MapFile{}
	if err := b.Refresh(); err == nil || !strings.Contains(err.Error(), "5000-entry") {
		t.Fatalf("over-limit listing: %v", err)
	}
	if got := b.Entries(); len(got) != 5000 || got[4999].Name != "file-4999" || b.Path() != "." {
		t.Fatal("failed refresh lost previous listing")
	}
}
