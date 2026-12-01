package core

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// Observe the number of entries requested from a real directory, while
// deliberately returning short batches to exercise the incremental reader.
type listingFS struct {
	fs.FS
	read      int
	unbounded bool
}

type listingDir struct {
	fs.ReadDirFile
	owner *listingFS
}

func (f *listingFS) Open(name string) (fs.File, error) {
	file, err := f.FS.Open(name)
	if err != nil {
		return nil, err
	}
	if dir, ok := file.(fs.ReadDirFile); ok {
		return &listingDir{ReadDirFile: dir, owner: f}, nil
	}
	return file, nil
}

func (d *listingDir) ReadDir(n int) ([]fs.DirEntry, error) {
	if n <= 0 {
		d.owner.unbounded = true
	} else if n > 73 {
		n = 73
	}
	entries, err := d.ReadDirFile.ReadDir(n)
	d.owner.read += len(entries)
	return entries, err
}

func TestFilesListingLimitBoundsReadsAndPreservesSnapshot(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "docs"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "empty"), 0700); err != nil {
		t.Fatal(err)
	}
	for i := 4999; i >= 0; i-- {
		if err := os.WriteFile(filepath.Join(root, "docs", fmt.Sprintf("%05d", i)), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	observed := &listingFS{FS: os.DirFS(root)}
	b, err := NewFileBrowser(observed)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Enter("empty"); err != nil || len(b.Entries()) != 0 {
		t.Fatalf("empty: %v", err)
	}
	if err := b.Up(); err != nil {
		t.Fatal(err)
	}
	observed.read = 0
	if err := b.Enter("docs"); err != nil {
		t.Fatal(err)
	}
	entries := b.Entries()
	if observed.unbounded || observed.read != 5000 || len(entries) != 5000 || entries[0].Name != "00000" || entries[4999].Name != "04999" {
		t.Fatalf("exact-limit listing: unbounded=%v read=%d len=%d", observed.unbounded, observed.read, len(entries))
	}
	for i := 5000; i < 5100; i++ {
		if err := os.WriteFile(filepath.Join(root, "docs", fmt.Sprintf("%05d", i)), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	observed.read = 0
	if err := b.Refresh(); err == nil {
		t.Fatal("oversized listing accepted")
	}
	if observed.unbounded || observed.read != 5001 {
		t.Fatalf("read exceeded cap: unbounded=%v read=%d", observed.unbounded, observed.read)
	}
	if b.Path() != "docs" || len(b.Entries()) != 5000 || b.Entries()[4999] != entries[4999] {
		t.Fatal("failed refresh changed snapshot")
	}
}
